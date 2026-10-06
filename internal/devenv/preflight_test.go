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

type fakePlatform struct {
	name    string
	holders map[int]string
}

func (f fakePlatform) Name() string                            { return f.name }
func (fakePlatform) ComposeNetworking() platform.Networking    { return platform.HostNetwork }
func (fakePlatform) UpstreamHost() string                      { return "localhost" }
func (f fakePlatform) PortHolder(_ execx.Runner, p int) string { return f.holders[p] }
func (fakePlatform) InstallHint(tool string) string            { return "install " + tool }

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
	p := fakePlatform{name: "linux", holders: map[int]string{6379: "77 redis-server", 53: "1 systemd-resolve", 9999: "1 x"}}
	got := Preflight(p, f, testSel, testCat, false, nil)
	items := fmt.Sprint(got)
	if len(got) != 2 || !strings.Contains(items, "6379") || !strings.Contains(items, "53") || strings.Contains(items, "9999") {
		t.Fatalf("got %+v", got)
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
