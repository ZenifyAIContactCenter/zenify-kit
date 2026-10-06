package devenv

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/devenv/platform"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

type probe struct {
	host string
	port int
}

type fakePlatform struct {
	name    string
	holders map[int]string
	errs    map[int]error
	probes  *[]probe
}

func (f fakePlatform) Name() string                         { return f.name }
func (fakePlatform) ComposeNetworking() platform.Networking { return platform.HostNetwork }
func (fakePlatform) UpstreamHost() string                   { return "localhost" }
func (f fakePlatform) PortHolder(_ execx.Runner, host string, p int) (string, error) {
	if f.probes != nil {
		*f.probes = append(*f.probes, probe{host, p})
	}
	return f.holders[p], f.errs[p]
}
func (fakePlatform) InstallHint(tool string) string { return "install " + tool }

type env struct {
	noDocker, daemonDown, noCompose, ghFail bool
}

func (e env) runner() *execx.Fake {
	f := &execx.Fake{Paths: map[string]string{"gh": "/usr/bin/gh"}}
	if !e.noDocker {
		f.Paths["docker"] = "/usr/bin/docker"
	}
	f.Handler = func(c execx.Cmd) ([]byte, []byte, error) {
		key := c.Name + " " + strings.Join(c.Args, " ")
		switch {
		case strings.HasPrefix(key, "docker info") && e.daemonDown:
			return nil, []byte("Cannot connect"), errors.New("exit 1")
		case strings.HasPrefix(key, "docker compose version") && e.noCompose:
			return nil, nil, errors.New("exit 1")
		case strings.HasPrefix(key, "gh auth status") && e.ghFail:
			return nil, nil, errors.New("exit 1")
		}
		return []byte("ok"), nil, nil
	}
	return f
}

var testCat = infra.Catalog{Services: []infra.Service{
	{Name: "mongodb", Ports: []int{27017}},
	{Name: "redis", Ports: []int{6379}},
	{Name: "unselected", Ports: []int{9999}},
}}

var testSel = infra.Selection{Services: []string{"mongodb", "redis"}}

func noSudo(t *testing.T, f *execx.Fake) {
	t.Helper()
	for _, c := range f.Calls {
		if c.Name == "sudo" {
			t.Fatalf("sudo invoked: %v", c)
		}
	}
}

func TestPreflight_Clean(t *testing.T) {
	f := env{}.runner()
	got := Preflight(fakePlatform{name: "linux"}, f, testSel, testCat, true, nil)
	if len(got) != 0 {
		t.Fatalf("want none, got %+v", got)
	}
	noSudo(t, f)
}

func TestPreflight_ReportsAll(t *testing.T) {
	f := env{daemonDown: true}.runner()
	p := fakePlatform{name: "linux", holders: map[int]string{80: "812 nginx"}}
	got := Preflight(p, f, testSel, testCat, false, nil)
	if len(got) != 2 {
		t.Fatalf("want 2 problems, got %+v", got)
	}
	var port *Problem
	for i := range got {
		if got[i].Fix == "" {
			t.Errorf("empty Fix: %+v", got[i])
		}
		if strings.Contains(got[i].Item, "80") {
			port = &got[i]
		}
	}
	if port == nil || !strings.Contains(port.Detail, "nginx") {
		t.Fatalf("port problem missing nginx: %+v", got)
	}
	noSudo(t, f)
}

func TestPreflight_OwnedPortsOK(t *testing.T) {
	f := env{}.runner()
	p := fakePlatform{name: "linux", holders: map[int]string{80: "5 caddy", 443: "5 caddy", 27017: "9 mongod"}}
	got := Preflight(p, f, testSel, testCat, false, map[int]string{80: "caddy", 443: "caddy", 27017: "mongodb"})
	if len(got) != 0 {
		t.Fatalf("owned ports must pass: %+v", got)
	}
}

func TestPreflight_ServicePortAndDNS(t *testing.T) {
	f := env{}.runner()
	var probes []probe
	p := fakePlatform{name: "linux", probes: &probes, holders: map[int]string{6379: "77 redis-server", 53: "1 dnsmasq", 9999: "1 x"}}
	got := Preflight(p, f, testSel, testCat, false, nil)
	items := fmt.Sprint(got)
	if len(got) != 2 || !strings.Contains(items, "6379") || !strings.Contains(items, "53") || strings.Contains(items, "9999") {
		t.Fatalf("got %+v", got)
	}
	want := map[probe]bool{{"", 80}: true, {"", 443}: true, {"127.0.0.2", 53}: true, {"", 27017}: true, {"", 6379}: true}
	for _, pr := range probes {
		delete(want, pr)
	}
	if len(want) != 0 {
		t.Errorf("missing probes %v (got %v)", want, probes)
	}
}

func TestPreflight_DarwinDNSHost(t *testing.T) {
	var probes []probe
	p := fakePlatform{name: "darwin", probes: &probes}
	Preflight(p, env{}.runner(), testSel, testCat, false, nil)
	found := false
	for _, pr := range probes {
		if pr.port == 53 {
			found = pr.host == "127.0.0.1"
		}
	}
	if !found {
		t.Errorf("darwin DNS must probe 127.0.0.1:53: %v", probes)
	}
}

func TestPreflight_ProbeErrorIsAProblemNotFree(t *testing.T) {
	f := env{}.runner()
	p := fakePlatform{name: "linux", errs: map[int]error{80: errors.New("ss not available")}}
	got := Preflight(p, f, testSel, testCat, false, nil)
	if len(got) == 0 || !strings.Contains(got[0].Detail, "cannot probe port 80") || !strings.Contains(got[0].Detail, "ss not available") || got[0].Fix == "" {
		t.Fatalf("got %+v", got)
	}
}

func TestPreflight_FixKeepsFullProcessName(t *testing.T) {
	p := fakePlatform{name: "darwin", holders: map[int]string{80: "55 Google Chrome"}}
	got := Preflight(p, env{}.runner(), testSel, testCat, false, nil)
	if len(got) != 1 || !strings.Contains(got[0].Fix, "Google Chrome") || !strings.Contains(got[0].Fix, "pid 55") {
		t.Fatalf("got %+v", got)
	}
	if strings.Contains(got[0].Fix, "systemctl") {
		t.Errorf("must not assume a systemd unit: %q", got[0].Fix)
	}
}

func TestPreflight_ToolingProblems(t *testing.T) {
	f := env{noDocker: true, ghFail: true}.runner()
	got := Preflight(fakePlatform{name: "darwin"}, f, testSel, testCat, true, nil)
	if len(got) != 2 { // docker missing (daemon+compose skipped), gh auth
		t.Fatalf("got %+v", got)
	}
	f2 := env{noCompose: true}.runner()
	got = Preflight(fakePlatform{name: "linux"}, f2, testSel, testCat, false, nil)
	if len(got) != 1 || !strings.Contains(got[0].Item, "compose") {
		t.Fatalf("got %+v", got)
	}
	noSudo(t, f)
	noSudo(t, f2)
}

func TestPreflight_GHSkippedWhenNotNeeded(t *testing.T) {
	f := env{ghFail: true}.runner()
	if got := Preflight(fakePlatform{name: "linux"}, f, testSel, testCat, false, nil); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}
