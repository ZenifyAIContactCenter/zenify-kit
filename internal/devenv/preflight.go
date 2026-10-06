// Package devenv orchestrates `zenify local`.
package devenv

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/devenv/platform"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// Problem is one failed preflight check.
type Problem struct{ Item, Detail, Fix string }

// Preflight checks the host before `zenify local up`. It returns every
// problem found, never stopping at the first. owned maps a port to the
// localenv container that legitimately holds it. The kit never runs sudo:
// Fix strings are advice for the developer.
func Preflight(p platform.Platform, x execx.Runner, sel infra.Selection, c infra.Catalog, needGH bool, owned map[int]string) []Problem {
	var out []Problem

	if _, err := x.LookPath("docker"); err != nil {
		out = append(out, Problem{"docker", "docker CLI not found on PATH", p.InstallHint("docker")})
	} else {
		if _, _, err := x.Run(execx.Cmd{Name: "docker", Args: []string{"info", "--format", "{{.ServerVersion}}"}}); err != nil {
			out = append(out, Problem{"docker daemon", "cannot reach the docker daemon", "start Docker (Docker Desktop on macOS, `systemctl start docker` on Linux) and make sure your user may use it"})
		}
		if _, _, err := x.Run(execx.Cmd{Name: "docker", Args: []string{"compose", "version"}}); err != nil {
			out = append(out, Problem{"docker compose", "the `docker compose` plugin is missing", p.InstallHint("docker")})
		}
	}

	if needGH {
		if _, err := x.LookPath("gh"); err != nil {
			out = append(out, Problem{"gh", "GitHub CLI not found on PATH", p.InstallHint("gh")})
		} else if _, _, err := x.Run(execx.Cmd{Name: "gh", Args: []string{"auth", "status"}}); err != nil {
			out = append(out, Problem{"gh auth", "GitHub CLI is not authenticated", "run `gh auth login`"})
		}
	}

	for _, t := range portsToCheck(p, sel, c) {
		if owned[t.port] != "" {
			continue
		}
		holder, err := p.PortHolder(x, t.host, t.port)
		if err != nil {
			// The probe tool itself is unusable; every other port would fail alike.
			out = append(out, Problem{
				Item:   fmt.Sprintf("port %d", t.port),
				Detail: fmt.Sprintf("cannot probe port %d: %v", t.port, err),
				Fix:    "install the port probe tool (ss from iproute2 on Linux, lsof on macOS) and re-run",
			})
			break
		}
		if holder != "" {
			out = append(out, Problem{
				Item:   fmt.Sprintf("port %d", t.port),
				Detail: "already in use by " + holder,
				Fix:    portFix(t.port, holder),
			})
		}
	}
	return out
}

type target struct {
	host string
	port int
}

// portsToCheck is 80, 443, the DNS address and every port of every selected
// service, deduplicated and sorted by port. Only the DNS check is bound to a
// specific address: 127.0.0.2 on Linux, 127.0.0.1 on macOS (Docker Desktop).
func portsToCheck(p platform.Platform, sel infra.Selection, c infra.Catalog) []target {
	dnsHost := "127.0.0.2"
	if p.Name() == "darwin" {
		dnsHost = "127.0.0.1"
	}
	set := map[target]bool{{"", 80}: true, {"", 443}: true, {dnsHost, 53}: true}
	chosen := map[string]bool{}
	for _, n := range sel.Services {
		chosen[n] = true
	}
	for _, s := range c.Services {
		if chosen[s.Name] {
			for _, port := range s.Ports {
				if port == 53 {
					continue // covered by the address-specific DNS check
				}
				set[target{"", port}] = true
			}
		}
	}
	out := make([]target, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].port < out[j].port })
	return out
}

func portFix(port int, holder string) string {
	pid, comm, ok := strings.Cut(holder, " ")
	if !ok {
		return fmt.Sprintf("find the process listening on port %d and stop it", port)
	}
	return fmt.Sprintf("stop the process %s (pid %s) and re-run", comm, pid)
}
