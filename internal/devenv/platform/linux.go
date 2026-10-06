package platform

import (
	"fmt"
	"regexp"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
)

type linux struct{}

func (linux) Name() string                  { return "linux" }
func (linux) ComposeNetworking() Networking { return HostNetwork }
func (linux) UpstreamHost() string          { return "localhost" }

// users:(("nginx",pid=812,fd=6)) — first process wins.
var ssUsers = regexp.MustCompile(`\("([^"]+)",pid=(\d+)`)

func (linux) PortHolder(x execx.Runner, port int) string {
	out, _, err := x.Run(execx.Cmd{Name: "ss", Args: []string{"-ltnpH", "sport", "=", fmt.Sprintf(":%d", port)}})
	if err != nil || len(out) == 0 {
		return ""
	}
	if m := ssUsers.FindSubmatch(out); m != nil {
		return string(m[2]) + " " + string(m[1])
	}
	return "unknown"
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
