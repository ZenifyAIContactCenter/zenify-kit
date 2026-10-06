package manifest

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// ValidateLocal checks every repo's local block and returns all problems joined,
// one per line as `repo <name>: local.<field>: <reason>`. Repos without a local
// block are skipped, so a manifest that declares none always validates.
func ValidateLocal(m *Manifest, secretNames, serviceNames []string) error {
	var errs []error
	fail := func(repo, field, format string, a ...any) {
		errs = append(errs, fmt.Errorf("repo %s: local.%s: %s", repo, field, fmt.Sprintf(format, a...)))
	}

	repoNames := make([]string, 0, len(m.Repos))
	for _, r := range m.Repos {
		repoNames = append(repoNames, r.Name)
	}

	type site struct{ repo, field string }
	names := map[string][]site{}
	ports := map[int][]site{}

	checkPort := func(repo, field string, p int) {
		switch {
		case p == 0: // unset
		case p < 1 || p > 65535:
			fail(repo, field, "port %d out of range 1-65535", p)
		default:
			ports[p] = append(ports[p], site{repo, field})
		}
	}

	for _, r := range m.Repos {
		l := r.Local
		if l == nil {
			continue
		}
		for i, d := range l.Domains {
			names[d.Name] = append(names[d.Name], site{r.Name, fmt.Sprintf("domains[%d].name", i)})
			checkPort(r.Name, fmt.Sprintf("domains[%d].port", i), d.Port)
			for j, rt := range d.Routes {
				if rt.Port != 0 && (rt.Port < 1 || rt.Port > 65535) {
					fail(r.Name, fmt.Sprintf("domains[%d].routes[%d].port", i, j), "port %d out of range 1-65535", rt.Port)
				}
			}
		}
		for i, e := range l.Run {
			checkPort(r.Name, fmt.Sprintf("run[%d].port", i), e.Port)
		}
		for i, n := range l.Needs {
			if !slices.Contains(serviceNames, n) {
				fail(r.Name, fmt.Sprintf("needs[%d]", i), "unknown service %q", n)
			}
		}
		for i, s := range l.Migrate {
			if !validWhen(s.When) {
				fail(r.Name, fmt.Sprintf("migrate[%d].when", i), "%q must be always, no-table:<name> or has-table:<name>", s.When)
			}
		}
		if l.Env == nil {
			continue
		}
		if f := l.Env.Format; f != "" && f != "dotenv" && f != "yaml" {
			fail(r.Name, "env.format", "%q must be dotenv or yaml", f)
		}
		keys := make([]string, 0, len(l.Env.Set))
		for k := range l.Env.Set {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			validateEnvValue(l.Env.Set[k], func(format string, a ...any) {
				fail(r.Name, "env.set."+k, format, a...)
			}, repoNames, secretNames)
		}
	}

	for _, n := range sortedKeys(names) {
		if sites := names[n]; len(sites) > 1 {
			for _, s := range sites {
				fail(s.repo, s.field, "domain name %q is used more than once", n)
			}
		}
	}
	portKeys := make([]int, 0, len(ports))
	for p := range ports {
		portKeys = append(portKeys, p)
	}
	sort.Ints(portKeys)
	for _, p := range portKeys {
		sites := ports[p]
		owners := map[string]bool{}
		for _, s := range sites {
			owners[s.repo] = true
		}
		if len(owners) < 2 { // same repo may reuse its own port
			continue
		}
		for _, s := range sites {
			fail(s.repo, s.field, "port %d is also used by another repo", p)
		}
	}
	return errors.Join(errs...)
}

func validateEnvValue(v EnvValue, fail func(string, ...any), repoNames, secretNames []string) {
	kinds := 0
	if v.Literal != nil {
		kinds++
	}
	if v.Local != "" || v.Peer != "" {
		kinds++
	}
	if v.Secret != "" {
		kinds++
	}
	if v.LANPort != 0 {
		kinds++
	}
	switch {
	case kinds == 0:
		fail("sets no value: use a string, {local, peer}, {secret} or {lanIP}")
		return
	case kinds > 1:
		fail("sets more than one of literal, local+peer, secret, lanIP")
		return
	}
	switch {
	case v.Local != "" && v.Peer == "":
		fail("local requires peer")
	case v.Peer != "" && v.Local == "":
		fail("peer requires local")
	case v.Peer != "" && !slices.Contains(repoNames, v.Peer):
		fail("peer %q is not a repo in the manifest", v.Peer)
	case v.Secret != "" && !slices.Contains(secretNames, v.Secret):
		fail("secret %q is not a known secret name", v.Secret)
	case v.LANPort != 0 && (v.LANPort < 1 || v.LANPort > 65535):
		fail("lanIP port %d out of range 1-65535", v.LANPort)
	}
}

func validWhen(w string) bool {
	if w == "always" {
		return true
	}
	for _, p := range []string{"no-table:", "has-table:"} {
		if rest, ok := strings.CutPrefix(w, p); ok {
			return rest != ""
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
