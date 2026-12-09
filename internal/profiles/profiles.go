// Package profiles is the catalog of module profiles.
//
// STUB, owned by stream N1a: the smallest implementation of the interface the
// plan fixes, so internal/modules and `zenify modules` can be built and tested
// before the real catalog exists. Stream N1b replaces this whole file with the
// real profiles (rendered strict configs, pinned tool versions); whichever of
// the two PRs merges second rebases onto the other and keeps N1b's version.
//
// The stub knows the v1 profile names, renders no files, gives strict profiles
// no steps, and turns a ratchet module's declared commands into steps.
package profiles

import (
	"sort"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
)

// Profile is one named profile.
type Profile struct {
	Name string
}

// Step is one command CI runs for a module, with the tools it needs.
type Step struct {
	Name  string
	Run   string
	Tools []Tool
}

// Tool is a tool to install, at a pinned version, before a Step runs.
type Tool struct {
	Name    string
	Version string
}

var names = []string{
	"go-ratchet", "go-strict",
	"python-ratchet", "python-strict",
	"shell-ratchet", "shell-strict",
	"typescript-ratchet", "typescript-strict",
}

// Names lists every profile name, sorted.
func Names() []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}

// Lookup returns the named profile.
func Lookup(name string) (Profile, bool) {
	for _, n := range names {
		if n == name {
			return Profile{Name: n}, true
		}
	}
	return Profile{}, false
}

// Render returns the config files the profile generates for the module, as
// repo-relative path to content. STUB: renders nothing.
func Render(_ Profile, _ modules.Module) (map[string][]byte, error) {
	return nil, nil
}

// Commands returns the steps CI runs for the module. STUB: a ratchet module's
// declared commands in a fixed order; strict profiles have none yet.
func Commands(p Profile, m modules.Module) []Step {
	if _, mode, ok := modules.SplitProfile(p.Name); !ok || mode != modules.ModeRatchet {
		return nil
	}
	var steps []Step
	for _, name := range []string{"lint", "type", "test"} {
		if run, ok := m.Commands[name]; ok {
			steps = append(steps, Step{Name: name, Run: run})
		}
	}
	return steps
}
