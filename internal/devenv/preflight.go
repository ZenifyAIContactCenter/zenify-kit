// Package devenv orchestrates `zenify local`.
package devenv

import (
	"fmt"
	"sort"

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

	for _, port := range portsToCheck(sel, c) {
		if owned[port] != "" {
			continue
		}
		if holder := p.PortHolder(x, port); holder != "" {
			out = append(out, Problem{
				Item:   fmt.Sprintf("port %d", port),
				Detail: "already in use by " + holder,
				Fix:    portFix(p, port, holder),
			})
		}
	}
	return out
}

// portsToCheck is 80, 443, the DNS port and every port of every selected
// service, deduplicated and sorted.
func portsToCheck(sel infra.Selection, c infra.Catalog) []int {
	set := map[int]bool{80: true, 443: true, 53: true}
	chosen := map[string]bool{}
	for _, n := range sel.Services {
		chosen[n] = true
	}
	for _, s := range c.Services {
		if chosen[s.Name] {
			for _, port := range s.Ports {
				set[port] = true
			}
		}
	}
	ports := make([]int, 0, len(set))
	for port := range set {
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports
}

func portFix(p platform.Platform, port int, holder string) string {
	var pid, comm string
	n, _ := fmt.Sscanf(holder, "%s %s", &pid, &comm)
	if n < 2 {
		return fmt.Sprintf("find the process on port %d and stop it", port)
	}
	if p.Name() == "linux" {
		return fmt.Sprintf("stop %s (e.g. `sudo systemctl stop %s`, or `kill %s`) and re-run", comm, comm, pid)
	}
	return fmt.Sprintf("stop %s (e.g. `kill %s`) and re-run", comm, pid)
}
