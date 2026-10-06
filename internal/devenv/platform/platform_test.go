package platform

import (
	"errors"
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

func fakeOut(out string, err error) *execx.Fake {
	return &execx.Fake{Handler: func(c execx.Cmd) ([]byte, []byte, error) { return []byte(out), nil, err }}
}

func TestLinuxPortHolder(t *testing.T) {
	x := fakeOut("LISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:((\"nginx\",pid=812,fd=6),(\"nginx\",pid=813,fd=6))\n", nil)
	if got := (linux{}).PortHolder(x, 80); got != "812 nginx" {
		t.Errorf("got %q", got)
	}
	c := x.Calls[0]
	if c.Name != "ss" || strings.Join(c.Args, " ") != "-ltnpH sport = :80" {
		t.Errorf("cmd = %v", c)
	}
	if got := (linux{}).PortHolder(fakeOut("", nil), 80); got != "" {
		t.Errorf("free port: %q", got)
	}
	if got := (linux{}).PortHolder(fakeOut("LISTEN 0 511 0.0.0.0:80 0.0.0.0:*\n", nil), 80); got != "unknown" {
		t.Errorf("no process info: %q", got)
	}
}

func TestDarwinPortHolder(t *testing.T) {
	x := fakeOut("p812\ncnginx\n", nil)
	if got := (darwin{}).PortHolder(x, 80); got != "812 nginx" {
		t.Errorf("got %q", got)
	}
	if c := x.Calls[0]; c.Name != "lsof" || strings.Join(c.Args, " ") != "-nP -iTCP:80 -sTCP:LISTEN -Fpc" {
		t.Errorf("cmd = %v", c)
	}
	if got := (darwin{}).PortHolder(fakeOut("", errors.New("exit 1")), 80); got != "" {
		t.Errorf("free port: %q", got)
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
