package platform

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

func TestDetect(t *testing.T) {
	l, err := Detect("linux")
	if err != nil || l.Name() != "linux" || l.ComposeNetworking() != HostNetwork || l.UpstreamHost() != "localhost" {
		t.Fatalf("linux: %v %v", l, err)
	}
	d, err := Detect("darwin")
	if err != nil || d.Name() != "darwin" || d.ComposeNetworking() != PortMapping || d.UpstreamHost() != "host.docker.internal" {
		t.Fatalf("darwin: %v %v", d, err)
	}
}

func TestDetect_Windows(t *testing.T) {
	_, err := Detect("windows")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
	if !strings.Contains(err.Error(), "windows") {
		t.Errorf("message must name the OS: %v", err)
	}
	if exitcode.Code(err) != exitcode.Fail {
		t.Errorf("exit code = %d, want Fail", exitcode.Code(err))
	}
}

const resolvedSS = `udp UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=640,fd=13))
tcp LISTEN 0 4096 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=640,fd=14))
udp UNCONN 0 0 127.0.0.54:53 0.0.0.0:* users:(("systemd-resolve",pid=640,fd=11))
tcp LISTEN 0 4096 127.0.0.54:53 0.0.0.0:* users:(("systemd-resolve",pid=640,fd=12))
`

func fakeOut(out string, err error) *execx.Fake {
	return &execx.Fake{
		Paths:   map[string]string{"ss": "/usr/bin/ss", "lsof": "/usr/sbin/lsof"},
		Handler: func(c execx.Cmd) ([]byte, []byte, error) { return []byte(out), nil, err },
	}
}

func exit1(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit 1").Run()
	if err == nil {
		t.Fatal("expected exit error")
	}
	return err
}

func TestLinuxPortHolder(t *testing.T) {
	x := fakeOut("LISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:((\"nginx\",pid=812,fd=6),(\"nginx\",pid=813,fd=6))\n", nil)
	got, err := (linux{}).PortHolder(x, "", 80)
	if err != nil || got != "812 nginx" {
		t.Errorf("got %q %v", got, err)
	}
	if c := x.Calls[0]; c.Name != "ss" || strings.Join(c.Args, " ") != "-ltnpH sport = :80" {
		t.Errorf("cmd = %v", c)
	}
	if got, err := (linux{}).PortHolder(fakeOut("", nil), "", 80); got != "" || err != nil {
		t.Errorf("free port: %q %v", got, err)
	}
	if got, _ := (linux{}).PortHolder(fakeOut("LISTEN 0 511 0.0.0.0:80 0.0.0.0:*\n", nil), "", 80); got != "unknown" {
		t.Errorf("no process info: %q", got)
	}
}

// Real `ss -ltnpH` output has no Netid column: the local address is field 4.
func TestLinuxPortHolder_TCPOnlyHostSpecific(t *testing.T) {
	out := "LISTEN 0      4096   127.0.0.53%lo:8080 0.0.0.0:*    users:((\"systemd-resolve\",pid=640,fd=14))\n"
	if got, err := (linux{}).PortHolder(fakeOut(out, nil), "127.0.0.2", 8080); got != "" || err != nil {
		t.Errorf("listener on 127.0.0.53 must not conflict with 127.0.0.2: %q %v", got, err)
	}
	out += "LISTEN 0      4096       127.0.0.2:8080 0.0.0.0:*    users:((\"myapp\",pid=51,fd=3))\n"
	if got, _ := (linux{}).PortHolder(fakeOut(out, nil), "127.0.0.2", 8080); got != "51 myapp" {
		t.Errorf("listener on 127.0.0.2 must conflict: %q", got)
	}
}

func TestLinuxPortHolder_TwoLines(t *testing.T) {
	out := "LISTEN 0 511 [::]:80 [::]:* users:((\"apache2\",pid=9,fd=4))\nLISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:((\"nginx\",pid=812,fd=6))\n"
	if got, _ := (linux{}).PortHolder(fakeOut(out, nil), "", 80); got != "9 apache2" {
		t.Errorf("got %q", got)
	}
}

func TestLinuxPortHolder_IPv6Wildcard(t *testing.T) {
	out := "LISTEN 0 511 [::]:80 [::]:* users:((\"nginx\",pid=812,fd=6))\n"
	if got, _ := (linux{}).PortHolder(fakeOut(out, nil), "", 80); got != "812 nginx" {
		t.Errorf("host \"\": %q", got)
	}
	if got, _ := (linux{}).PortHolder(fakeOut(out, nil), "127.0.0.2", 80); got != "812 nginx" {
		t.Errorf("wildcard conflicts with a specific host: %q", got)
	}
}

func TestLinuxPortHolder_SystemdResolvedDoesNotConflictWithDNSHost(t *testing.T) {
	x := fakeOut(resolvedSS, nil)
	got, err := (linux{}).PortHolder(x, "127.0.0.2", 53)
	if err != nil || got != "" {
		t.Fatalf("127.0.0.53/54 must not conflict with 127.0.0.2: %q %v", got, err)
	}
	if c := x.Calls[0]; strings.Join(c.Args, " ") != "-ltnupH sport = :53" {
		t.Errorf("DNS must probe tcp and udp: %v", c)
	}
	if got, _ := (linux{}).PortHolder(fakeOut(resolvedSS, nil), "", 53); got == "" {
		t.Errorf("host \"\" (any) must see systemd-resolved")
	}
}

func TestLinuxPortHolder_WildcardAndExactDNS(t *testing.T) {
	for _, local := range []string{"0.0.0.0:53", "*:53", "127.0.0.2:53"} {
		out := "udp UNCONN 0 0 " + local + " 0.0.0.0:* users:((\"dnsmasq\",pid=77,fd=5))\n"
		if got, _ := (linux{}).PortHolder(fakeOut(out, nil), "127.0.0.2", 53); got != "77 dnsmasq" {
			t.Errorf("%s: %q", local, got)
		}
	}
}

func TestLinuxPortHolder_ProbeFailures(t *testing.T) {
	missing := &execx.Fake{}
	if got, err := (linux{}).PortHolder(missing, "", 80); err == nil || got != "" || !strings.Contains(err.Error(), "ss") {
		t.Errorf("missing ss must error: %q %v", got, err)
	}
	if _, err := (linux{}).PortHolder(fakeOut("", errors.New("boom")), "", 80); err == nil {
		t.Error("failing ss must error, not report free")
	}
}

func TestDarwinPortHolder(t *testing.T) {
	x := fakeOut("p812\ncnginx\nn*:80\n", nil)
	got, err := (darwin{}).PortHolder(x, "", 80)
	if err != nil || got != "812 nginx" {
		t.Errorf("got %q %v", got, err)
	}
	if c := x.Calls[0]; c.Name != "lsof" || strings.Join(c.Args, " ") != "-nP -iTCP:80 -sTCP:LISTEN -Fpcn" {
		t.Errorf("cmd = %v", c)
	}
	if len(x.Calls) != 1 {
		t.Errorf("only DNS probes UDP: %v", x.Calls)
	}
}

func TestDarwinPortHolder_FreeAndFailures(t *testing.T) {
	if got, err := (darwin{}).PortHolder(fakeOut("", exit1(t)), "", 80); got != "" || err != nil {
		t.Errorf("lsof exit 1 with no output is free: %q %v", got, err)
	}
	if _, err := (darwin{}).PortHolder(fakeOut("", errors.New("boom")), "", 80); err == nil {
		t.Error("unexpected lsof failure must error")
	}
	if _, err := (darwin{}).PortHolder(&execx.Fake{}, "", 80); err == nil || !strings.Contains(err.Error(), "lsof") {
		t.Errorf("missing lsof must error: %v", err)
	}
}

func TestDarwinPortHolder_DNSUsesUDPAndHost(t *testing.T) {
	x := &execx.Fake{Paths: map[string]string{"lsof": "/usr/sbin/lsof"}, Handler: func(c execx.Cmd) ([]byte, []byte, error) {
		if strings.Contains(strings.Join(c.Args, " "), "-iUDP:53") {
			return []byte("p55\ncGoogle Chrome\nn127.0.0.1:53\np56\ncmdns\nn127.0.0.9:53\n"), nil, nil
		}
		return nil, nil, exit1(t)
	}}
	got, err := (darwin{}).PortHolder(x, "127.0.0.1", 53)
	if err != nil || got != "55 Google Chrome" {
		t.Fatalf("got %q %v", got, err)
	}
	if len(x.Calls) != 2 {
		t.Errorf("want tcp+udp probes: %v", x.Calls)
	}
	if got, _ := (darwin{}).PortHolder(x, "127.0.0.2", 53); got != "" {
		t.Errorf("other specific address must not conflict: %q", got)
	}
}

func TestInstallHint(t *testing.T) {
	for _, p := range []Platform{linux{}, darwin{}} {
		for _, tool := range []string{"docker", "gh", "jdk17", "ffmpeg", "bun", "certutil", "libnss3-tools"} {
			if h := p.InstallHint(tool); h == "" || strings.Contains(h, "sudo ") && p.Name() == "darwin" {
				t.Errorf("%s/%s: %q", p.Name(), tool, h)
			}
		}
		if p.InstallHint("nope-tool") == "" {
			t.Errorf("%s: generic hint empty", p.Name())
		}
	}
	if !strings.Contains((linux{}).InstallHint("gh"), "apt") || !strings.Contains((darwin{}).InstallHint("gh"), "brew") {
		t.Error("hints not OS-specific")
	}
}
