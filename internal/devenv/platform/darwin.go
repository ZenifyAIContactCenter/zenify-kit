package platform

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
)

type darwin struct{}

func (darwin) Name() string                  { return "darwin" }
func (darwin) ComposeNetworking() Networking { return PortMapping }
func (darwin) UpstreamHost() string          { return "host.docker.internal" }

// PortHolder runs lsof and parses its -Fpcn output: "p<pid>", "c<comm>", then
// one "n<addr:port>" line per listener of that process.
func (darwin) PortHolder(x execx.Runner, host string, port int) (string, error) {
	if _, err := x.LookPath("lsof"); err != nil {
		return "", fmt.Errorf("lsof not available: %w", err)
	}
	probes := [][]string{{"-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-Fpcn"}}
	if port == 53 {
		probes = append(probes, []string{"-nP", fmt.Sprintf("-iUDP:%d", port), "-Fpcn"})
	}
	holder := ""
	for _, args := range probes {
		out, _, err := x.Run(execx.Cmd{Name: "lsof", Args: args})
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 1 || len(out) != 0 {
				return "", fmt.Errorf("lsof failed: %w", err)
			}
			continue // exit 1 with no output: nothing listens
		}
		if h := lsofConflict(string(out), host); h != "" && (holder == "" || holder == "unknown") {
			holder = h
		}
	}
	return holder, nil
}

func lsofConflict(out, host string) string {
	var pid, comm string
	for _, l := range strings.Split(out, "\n") {
		if l == "" {
			continue
		}
		v := l[1:]
		switch l[0] {
		case 'p':
			pid, comm = v, ""
		case 'c':
			comm = v
		case 'n':
			bound, _ := splitLocal(v)
			if conflicts(host, bound) {
				if pid == "" {
					return "unknown"
				}
				return strings.TrimSpace(pid + " " + comm)
			}
		}
	}
	return ""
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
