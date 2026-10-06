package platform

import (
	"fmt"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
)

type darwin struct{}

func (darwin) Name() string                  { return "darwin" }
func (darwin) ComposeNetworking() Networking { return PortMapping }
func (darwin) UpstreamHost() string          { return "host.docker.internal" }

// PortHolder parses `lsof -Fpc` output: "p<pid>" then "c<comm>" lines.
func (darwin) PortHolder(x execx.Runner, port int) string {
	out, _, err := x.Run(execx.Cmd{Name: "lsof", Args: []string{"-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-Fpc"}})
	if err != nil || len(out) == 0 {
		return ""
	}
	var pid, comm string
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "p") && pid == "":
			pid = l[1:]
		case strings.HasPrefix(l, "c") && comm == "":
			comm = l[1:]
		}
	}
	if pid == "" {
		return "unknown"
	}
	return strings.TrimSpace(pid + " " + comm)
}

func (darwin) InstallHint(tool string) string {
	switch tool {
	case "docker":
		return "brew install --cask docker"
	case "gh":
		return "brew install gh"
	case "jdk17":
		return "brew install openjdk@17"
	case "ffmpeg":
		return "brew install ffmpeg"
	case "bun":
		return "brew install oven-sh/bun/bun"
	case "libnss3-tools", "certutil":
		return "brew install nss"
	}
	return genericHint(tool)
}
