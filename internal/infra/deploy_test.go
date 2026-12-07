package infra

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func pickTargets(webHost string) []BuildTarget {
	return []BuildTarget{
		{Repo: "shop-api", Image: "zenify/shop-api"},
		{Repo: "shop-web", Image: "zenify/shop-web", Args: map[string]string{"VITE_API_HOST": webHost}},
		{Repo: "shop-gateway", Image: "zenify/shop-gateway", Args: map[string]string{"NODE_ENV": "production"}},
	}
}

func pickOf(t *testing.T, picks []ImagePick, repo string) ImagePick {
	t.Helper()
	for _, p := range picks {
		if p.Repo == repo {
			return p
		}
	}
	t.Fatalf("no pick for %s in %+v", repo, picks)
	return ImagePick{}
}

// Each image of a slug env must come from the right place: the worktree when
// the dev changed that repo, a slug build when its build args embed the slug
// (a base image would point the web at the base hosts), else base's tag.
func TestPickImages(t *testing.T) {
	baseTargets := pickTargets("be.zenify.test")
	wts := map[string]string{"shop-api": "/ws/repos/shop-api/.worktrees/x"}
	baseTags := map[string]string{"shop-api": "sha-a", "shop-web": "sha-w", "shop-gateway": "sha-h"}

	t.Run("new env: worktree builds, slug-dependent web builds, hub reuses base tag", func(t *testing.T) {
		got, err := PickImages(PickInput{Targets: pickTargets("be-x.zenify.test"), BaseTargets: baseTargets, Worktrees: wts, BaseTags: baseTags})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got[0].Repo != "shop-api" || got[1].Repo != "shop-web" || got[2].Repo != "shop-gateway" {
			t.Fatalf("picks must follow Targets order: %+v", got)
		}
		if p := got[0]; p.Source != SourceWorktree || !p.Build || p.Dir != wts["shop-api"] || p.Target.Image != "zenify/shop-api" {
			t.Errorf("be = %+v, want worktree build from %s", p, wts["shop-api"])
		}
		if p := got[1]; p.Source != SourceBase || !p.Build || p.Tag != "" {
			t.Errorf("web = %+v, want a base build (never base's tag sha-w: its args name base hosts)", p)
		}
		if p := got[2]; p.Source != SourceBase || p.Build || p.Tag != "sha-h" {
			t.Errorf("hub = %+v, want base tag sha-h", p)
		}
	})

	t.Run("second deploy reuses the slug-dependent tag the env runs", func(t *testing.T) {
		got, err := PickImages(PickInput{Targets: pickTargets("be-x.zenify.test"), BaseTargets: baseTargets, Worktrees: wts,
			EnvTags: map[string]string{"shop-web": "sha-w-vX"}, BaseTags: baseTags})
		if err != nil {
			t.Fatal(err)
		}
		if p := pickOf(t, got, "shop-web"); p.Build || p.Tag != "sha-w-vX" || p.Source != SourceBase {
			t.Errorf("web = %+v, want reuse of sha-w-vX without a rebuild", p)
		}
	})

	t.Run("refresh rebuilds slug-dependent images and moves the rest to base tags", func(t *testing.T) {
		got, err := PickImages(PickInput{Targets: pickTargets("be-x.zenify.test"), BaseTargets: baseTargets, Worktrees: wts,
			EnvTags: map[string]string{"shop-web": "sha-w-vX", "shop-gateway": "sha-h-old"}, BaseTags: baseTags, Refresh: true})
		if err != nil {
			t.Fatal(err)
		}
		if p := pickOf(t, got, "shop-web"); !p.Build {
			t.Errorf("web = %+v, want a rebuild on refresh", p)
		}
		if p := pickOf(t, got, "shop-gateway"); p.Build || p.Tag != "sha-h" {
			t.Errorf("hub = %+v, want base tag sha-h on refresh, not the env's sha-h-old", p)
		}
	})

	t.Run("no tag anywhere builds instead of deploying an empty tag", func(t *testing.T) {
		got, err := PickImages(PickInput{Targets: pickTargets("be-x.zenify.test"), BaseTargets: baseTargets, Worktrees: wts,
			BaseTags: map[string]string{"shop-web": "sha-w"}})
		if err != nil {
			t.Fatal(err)
		}
		if p := pickOf(t, got, "shop-gateway"); p.Source != SourceBase || !p.Build || p.Tag != "" {
			t.Errorf("hub = %+v, want a base build", p)
		}
	})

	t.Run("fixed-tag base image is never built from a worktree", func(t *testing.T) {
		ci := []BuildTarget{
			{Repo: "zenify-ci", Image: "zenify/base-spa", Tag: "v1"},
			{Repo: "zenify-ci", Image: "zenify/base-node", Tag: "v2"},
		}
		got, err := PickImages(PickInput{Targets: ci, BaseTargets: ci,
			Worktrees: map[string]string{"zenify-ci": "/ws/repos/zenify-ci/.worktrees/x"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("picks = %+v, want one per target", got)
		}
		for i, p := range got {
			if p.Source != SourceBase || !p.Build || p.Dir != "" || p.Target.Image != ci[i].Image {
				t.Errorf("pick %d = %+v, want base build of %s", i, p, ci[i].Image)
			}
		}
	})

	t.Run("args are compared per image of a multi-image repo", func(t *testing.T) {
		mk := func(host string) []BuildTarget {
			return []BuildTarget{
				{Repo: "shop-web", Image: "zenify/shop-web-admin", Args: map[string]string{"HOST": "admin.zenify.test"}},
				{Repo: "shop-web", Image: "zenify/shop-web", Args: map[string]string{"HOST": host}},
			}
		}
		got, err := PickImages(PickInput{Targets: mk("web-x.zenify.test"), BaseTargets: mk("web.zenify.test"),
			BaseTags: map[string]string{"shop-web": "sha-w"}})
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Build || got[0].Tag != "sha-w" {
			t.Errorf("admin = %+v, want base tag: its args match base", got[0])
		}
		if !got[1].Build {
			t.Errorf("web = %+v, want a build: its args differ from base", got[1])
		}
	})
}

// Capacity counts slug envs only: base is always on and never counts.
func TestCountEnvs_ExcludesBase(t *testing.T) {
	if got := CountEnvs([]string{"env-base", "env-x", "env-y", "local-platform", "shop-api-x-local"}); got != 2 {
		t.Errorf("CountEnvs = %d, want 2", got)
	}
}

// deploy compares the saved profile and config revision with the current
// ones; a missing env is "new", not a failure.
func TestReadEnvMeta(t *testing.T) {
	r := &fakeRunner{respond: func(c call) ([]byte, error) {
		if strings.Contains(c.line(), "get application env-x ") {
			return []byte(`{"metadata":{"name":"env-x","annotations":{"zenify.dev/profile":"full","zenify.dev/config-revision":"c0ffee1"}}}`), nil
		}
		return nil, nil
	}}
	m, err := ReadEnvMeta(context.Background(), r, "x")
	if err != nil {
		t.Fatal(err)
	}
	if m != (EnvMeta{Exists: true, Profile: "full", ConfigRev: "c0ffee1"}) {
		t.Errorf("meta = %+v", m)
	}
	m, err = ReadEnvMeta(context.Background(), r, "nope")
	if err != nil || m.Exists {
		t.Errorf("missing env: meta = %+v, err = %v, want Exists:false and no error", m, err)
	}
	boom := &fakeRunner{respond: func(call) ([]byte, error) { return nil, errors.New("connection refused") }}
	if _, err := ReadEnvMeta(context.Background(), boom, "x"); err == nil {
		t.Error("kubectl failure must surface, not read as a missing env")
	}
}
