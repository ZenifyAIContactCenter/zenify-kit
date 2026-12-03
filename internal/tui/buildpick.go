package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"
)

const (
	buildBasic  = "basic"
	buildFull   = "full"
	buildCustom = "custom"
)

// PickBuild asks which repos `zenify infra up` builds: basic (the repos the
// apps of profile use), full (every repo in all) or a custom checklist with
// basic preselected. It returns the chosen repos, never nil: nil is the
// caller's "no prompt, build all", so an empty choice must stay empty.
func PickBuild(profile string, basic, all []string) ([]string, error) {
	mode := buildBasic
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title("Which images to build?").
			Options(
				huh.NewOption(fmt.Sprintf("Basic: apps of profile %s (%s)", profile, strings.Join(basic, ", ")), buildBasic),
				huh.NewOption(fmt.Sprintf("Full: every image (%d)", len(all)), buildFull),
				huh.NewOption("Custom: pick the repos", buildCustom),
			).
			Value(&mode),
	)).Run(); err != nil {
		return nil, err
	}
	switch mode {
	case buildBasic:
		return append([]string{}, basic...), nil
	case buildFull:
		return all, nil
	}
	picked := append([]string(nil), basic...)
	opts := make([]huh.Option[string], 0, len(all))
	for _, r := range all {
		opts = append(opts, huh.NewOption(r, r))
	}
	if err := huh.NewForm(huh.NewGroup(
		huh.NewMultiSelect[string]().
			Title("Repos to build (bases and the seed are always built)").
			Options(opts...).
			Value(&picked),
	)).Run(); err != nil {
		return nil, err
	}
	return append([]string{}, picked...), nil
}
