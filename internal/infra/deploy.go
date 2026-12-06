package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// ImageSource says where an env image comes from.
type ImageSource string

const (
	// SourceWorktree is an image built from the slug's worktree of the repo.
	SourceWorktree ImageSource = "worktree"
	// SourceBase is an image of the repo's base ref: base's tag, the env's
	// own tag, or a build of the base ref.
	SourceBase ImageSource = "base"
)

// ImagePick is the image one build target of an env runs. Build true: build
// Target (from Dir for a worktree, from the base ref for base); false: deploy Tag.
type ImagePick struct {
	Repo   string
	Source ImageSource
	Build  bool
	Dir    string
	Tag    string
	Target BuildTarget
}

// PickInput is what PickImages decides from. Targets are ScanTargets for the
// slug, BaseTargets for base; EnvTags and BaseTags map a repo to the tag the
// env and base run; Worktrees maps a repo to the slug's worktree dir.
type PickInput struct {
	Targets, BaseTargets []BuildTarget
	Worktrees            map[string]string
	EnvTags, BaseTags    map[string]string
	Refresh              bool
}

// PickImages returns one pick per target, in Targets order:
//  1. a fixed-tag target (a base image) is built from the base ref; Build
//     skips it once the tag exists, so a worktree never rebuilds it;
//  2. a repo with a worktree is built from it;
//  3. a target whose build args differ from base's target of the same image
//     depends on the slug: it reuses the env's tag unless Refresh, else builds;
//  4. any other reuses the env's tag unless Refresh, else base's tag, else builds.
func PickImages(in PickInput) ([]ImagePick, error) {
	baseArgs := map[string]map[string]string{}
	for _, t := range in.BaseTargets {
		if _, dup := baseArgs[t.Image]; dup {
			return nil, fmt.Errorf("pick images: base targets list image %s twice", t.Image)
		}
		baseArgs[t.Image] = t.Args
	}
	out := make([]ImagePick, 0, len(in.Targets))
	for _, t := range in.Targets {
		p := ImagePick{Repo: t.Repo, Source: SourceBase, Build: true, Target: t}
		envTag := in.EnvTags[t.Repo]
		if in.Refresh {
			envTag = ""
		}
		args, inBase := baseArgs[t.Image]
		switch {
		case t.Tag != "":
		case in.Worktrees[t.Repo] != "":
			p.Source, p.Dir = SourceWorktree, in.Worktrees[t.Repo]
		case !inBase || !maps.Equal(args, t.Args):
			if envTag != "" {
				p.Build, p.Tag = false, envTag
			}
		case envTag != "":
			p.Build, p.Tag = false, envTag
		case in.BaseTags[t.Repo] != "":
			p.Build, p.Tag = false, in.BaseTags[t.Repo]
		}
		out = append(out, p)
	}
	return out, nil
}

// EnvSlugs lists the slug envs among Application names: env-* except env-base.
func EnvSlugs(apps []string) []string {
	var out []string
	for _, a := range apps {
		if s, ok := strings.CutPrefix(a, "env-"); ok && a != EnvAppName(BaseSlug) {
			out = append(out, s)
		}
	}
	return out
}

// CountEnvs counts the slug envs among Application names.
func CountEnvs(apps []string) int { return len(EnvSlugs(apps)) }

// EnvMeta is what the root Application env-<slug> was last applied with.
type EnvMeta struct {
	Exists             bool
	Profile, ConfigRev string
}

// ReadEnvMeta reads the profile and config revision annotations of the root
// Application env-<slug>; a missing Application is Exists false, not an error.
func ReadEnvMeta(ctx context.Context, r Runner, slug string) (EnvMeta, error) {
	name := EnvAppName(slug)
	out, err := kubectl(ctx, r, nil, "-n", argoNS, "get", "application", name, "--ignore-not-found", "-o", "json")
	if err != nil {
		return EnvMeta{}, fmt.Errorf("read env meta: get application %s: %w", name, err)
	}
	if strings.TrimSpace(string(out)) == "" {
		return EnvMeta{}, nil
	}
	var app struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(out, &app); err != nil {
		return EnvMeta{}, fmt.Errorf("read env meta: parse application %s: %w", name, err)
	}
	a := app.Metadata.Annotations
	return EnvMeta{Exists: true, Profile: a[ProfileAnnotation], ConfigRev: a[ConfigRevisionAnnotation]}, nil
}
