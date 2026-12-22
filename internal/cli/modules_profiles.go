package cli

import (
	"fmt"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/profiles"
)

// profileProvider is the profile catalog the modules commands use. It is a
// variable so tests can swap in a fake that renders files.
var profileProvider modules.Provider = profilesAdapter{}

// profilesAdapter lets internal/modules use internal/profiles without
// importing it: profiles imports modules for the Module type, so the reverse
// import would be a cycle. This is the only place the two meet.
type profilesAdapter struct{}

func (profilesAdapter) Names() []string { return profiles.Names() }

func (profilesAdapter) Has(name string) bool {
	_, ok := profiles.Lookup(name)
	return ok
}

func (profilesAdapter) Render(name string, m modules.Module) (map[string][]byte, error) {
	p, ok := profiles.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("unknown profile %q", name)
	}
	return profiles.Render(p, m)
}

func (profilesAdapter) Commands(name string, m modules.Module) []modules.Step {
	p, ok := profiles.Lookup(name)
	if !ok {
		return nil
	}
	var out []modules.Step
	for _, s := range profiles.Commands(p, m) {
		step := modules.Step{Name: s.Name, Run: s.Run}
		for _, t := range s.Tools {
			step.Tools = append(step.Tools, modules.Tool{Name: t.Name, Version: t.Version})
		}
		out = append(out, step)
	}
	return out
}
