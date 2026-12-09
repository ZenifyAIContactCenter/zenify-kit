package modules

import "time"

// PlanResult is the output of `zenify modules plan --json`, the contract
// zenify-ci builds its job matrix from. Lists are never null; modules keep
// manifest order.
type PlanResult struct {
	Version   int             `json:"version"`
	Base      string          `json:"base"`
	All       bool            `json:"all"`
	AllReason string          `json:"allReason"`
	Modules   []PlannedModule `json:"modules"`
}

// PlannedModule is one touched module with its commands resolved.
type PlannedModule struct {
	Name     string   `json:"name"`
	Lang     string   `json:"lang"`
	Profile  string   `json:"profile"`
	Runtime  string   `json:"runtime"`
	Lockfile string   `json:"lockfile"`
	Include  []string `json:"include"`
	// Reason is why the module is in the plan: "files" (a changed file
	// matches its include), "lockfile" (only its lockfile changed) or "all"
	// (the manifest or generated profile config changed).
	Reason string `json:"reason"`
	Steps  []Step `json:"steps"`
}

// Plan lists the modules touched by the changed files, with the steps to run.
// A change to the manifest or to any generated profile config touches every
// module. An invalid manifest returns violations and no plan, so CI never runs
// half a gate.
func Plan(m Manifest, p Provider, changed []string, now time.Time) (PlanResult, []Violation) {
	empty := PlanResult{Version: SchemaVersion, Modules: []PlannedModule{}}
	vs := ValidateManifest(m, p, now)
	rendered, rvs := RenderFiles(m, p)
	vs = append(vs, rvs...)
	if len(vs) > 0 {
		sortViolations(vs)
		return empty, vs
	}

	res := empty
	generated := map[string]bool{}
	for _, f := range rendered {
		generated[f.Path] = true
	}
	for _, f := range changed {
		if f == ManifestPath {
			res.All, res.AllReason = true, "manifest"
			break
		}
		if generated[f] && !res.All {
			res.All, res.AllReason = true, "profile-config"
		}
	}

	for _, mod := range m.Modules {
		reason := "all"
		if !res.All {
			reason = touchReason(mod, changed)
			if reason == "" {
				continue
			}
		}
		res.Modules = append(res.Modules, planned(mod, reason, p))
	}
	return res, nil
}

func touchReason(mod Module, changed []string) string {
	lockfile := false
	for _, f := range changed {
		if matchesAny(mod.Include, f) {
			return "files"
		}
		if mod.Lockfile != "" && f == mod.Lockfile {
			lockfile = true
		}
	}
	if lockfile {
		return "lockfile"
	}
	return ""
}

func planned(mod Module, reason string, p Provider) PlannedModule {
	steps := []Step{}
	for _, s := range p.Commands(mod.Profile, mod) {
		s.Tools = append([]Tool{}, s.Tools...)
		steps = append(steps, s)
	}
	return PlannedModule{
		Name: mod.Name, Lang: mod.Lang, Profile: mod.Profile, Runtime: mod.Runtime,
		Lockfile: mod.Lockfile, Include: append([]string{}, mod.Include...), Reason: reason, Steps: steps,
	}
}
