package platform

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
)

type linux struct{}

func (linux) Name() string                  { return "linux" }
func (linux) ComposeNetworking() Networking { return HostNetwork }
func (linux) UpstreamHost() string          { return "localhost" }

// users:(("nginx",pid=812,fd=6)) — first process wins.
var ssUsers = regexp.MustCompile(`\("([^"]+)",pid=(\d+)`)

func (linux) PortHolder(x execx.Runner, host string, port int) (string, error) {
	if _, err := x.LookPath("ss"); err != nil {
		return "", fmt.Errorf("ss not available (install iproute2): %w", err)
	}
	flags := "-ltnpH"
	if port == 53 {
		flags = "-ltnupH" // DNS listens on TCP and UDP
	}
	out, _, err := x.Run(execx.Cmd{Name: "ss", Args: []string{flags, "sport", "=", fmt.Sprintf(":%d", port)}})
	if err != nil {
		return "", fmt.Errorf("ss failed: %w", err)
	}
	holder := ""
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		// `ss -t` prints State Recv-Q Send-Q Local Peer; with -u as well a
		// leading Netid column shifts everything right by one.
		col := 3
		if len(f) > 0 && (strings.HasPrefix(f[0], "tcp") || strings.HasPrefix(f[0], "udp")) {
			col = 4
		}
		if len(f) <= col {
			continue
		}
		bound, _ := splitLocal(f[col])
		if !conflicts(host, bound) {
			continue
		}
		if m := ssUsers.FindStringSubmatch(line); m != nil {
			return m[2] + " " + m[1], nil
		}
		holder = "unknown"
	}
	return holder, nil
}

func (linux) InstallHint(tool string) string {
	switch tool {
	case "docker":
		return "sudo apt install docker.io docker-compose-v2 (or see https://docs.docker.com/engine/install/)"
	case "gh":
		return "sudo apt install gh (or see https://cli.github.com)"
	case "jdk17":
		return "sudo apt install openjdk-17-jdk"
	case "ffmpeg":
		return "sudo apt install ffmpeg"
	case "bun":
		return "curl -fsSL https://bun.sh/install | bash"
	case "libnss3-tools", "certutil":
		return "sudo apt install libnss3-tools"
	}
	return genericHint(tool)
}
