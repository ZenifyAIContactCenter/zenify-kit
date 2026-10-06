package infra

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

// Selection is what the developer chose to run: infra services and repos.
// Both lists are sorted and free of duplicates.
type Selection struct {
	Services []string `json:"services"`
	Repos    []string `json:"repos"`
}

// Reason explains why Item was added to a selection: Because is the service
// or repo that needs it, or "required".
type Reason struct {
	Item, Because string
}

const stateFile = "zenify-local.json"

func normalize(s Selection) Selection {
	return Selection{Services: sortedUnique(s.Services), Repos: sortedUnique(s.Repos)}
}

func sortedUnique(in []string) []string {
	set := map[string]bool{}
	for _, v := range in {
		set[v] = true
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func findRepo(m *manifest.Manifest, name string) (manifest.Repo, bool) {
	if m == nil {
		return manifest.Repo{}, false
	}
	for _, r := range m.Repos {
		if r.Name == name {
			return r, true
		}
	}
	return manifest.Repo{}, false
}

func repoNames(m *manifest.Manifest) []string {
	if m == nil {
		return nil
	}
	out := make([]string, 0, len(m.Repos))
	for _, r := range m.Repos {
		out = append(out, r.Name)
	}
	return out
}

// DefaultSelection is every required and default service, with no repos.
func DefaultSelection(c Catalog) Selection {
	var s Selection
	for _, svc := range c.Services {
		if svc.Required || svc.Default {
			s.Services = append(s.Services, svc.Name)
		}
	}
	return normalize(s)
}

// Resolve adds required services and the transitive needs of every selected
// service and repo (a repo's local.needs). It returns the closed selection and
// a Reason for each service that was added rather than asked for.
func Resolve(c Catalog, m *manifest.Manifest, want Selection) (Selection, []Reason, error) {
	want = normalize(want)
	have := map[string]bool{}
	var reasons []Reason
	var queue []string
	var keptRepos []string

	add := func(name, because string) {
		if have[name] {
			return
		}
		have[name] = true
		if because != "" {
			reasons = append(reasons, Reason{Item: name, Because: because})
		}
		queue = append(queue, name)
	}

	for _, n := range want.Services {
		if _, ok := c.service(n); !ok {
			return Selection{}, nil, badArgs(fmt.Errorf("unknown service %q", n))
		}
		add(n, "")
	}
	for _, svc := range c.Services {
		if svc.Required {
			add(svc.Name, "required")
		}
	}
	for _, rn := range want.Repos {
		r, ok := findRepo(m, rn)
		if !ok {
			return Selection{}, nil, badArgs(fmt.Errorf("unknown repo %q", rn))
		}
		if r.Local == nil {
			reasons = append(reasons, Reason{Item: rn, Because: "no local: block"})
			continue
		}
		keptRepos = append(keptRepos, rn)
		for _, n := range r.Local.Needs {
			if _, ok := c.service(n); !ok {
				return Selection{}, nil, fmt.Errorf("repo %q needs unknown service %q", rn, n)
			}
			add(n, rn)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		svc, _ := c.service(cur)
		for _, n := range svc.Needs {
			add(n, cur)
		}
	}

	out := Selection{Repos: keptRepos}
	for n := range have {
		out.Services = append(out.Services, n)
	}
	return normalize(out), reasons, nil
}

// ApplyFlags layers --with / --without on base. Removing a required service
// or naming an unknown one is a BadArgs error.
func ApplyFlags(base Selection, with, without []string, c Catalog) (Selection, error) {
	set := map[string]bool{}
	for _, n := range base.Services {
		set[n] = true
	}
	for _, n := range with {
		if _, ok := c.service(n); !ok {
			return Selection{}, badArgs(unknownErr("service", n, c.Names()))
		}
		set[n] = true
	}
	for _, n := range without {
		svc, ok := c.service(n)
		if !ok {
			return Selection{}, badArgs(unknownErr("service", n, c.Names()))
		}
		if svc.Required {
			return Selection{}, badArgs(fmt.Errorf("service %q is required and cannot be removed", n))
		}
		delete(set, n)
	}
	out := Selection{Repos: base.Repos}
	for n := range set {
		out.Services = append(out.Services, n)
	}
	return normalize(out), nil
}

// ParseAddArgs turns `local add` arguments into a Selection. A name may carry
// a `svc:` or `repo:` prefix; an unprefixed name must match exactly one of
// the catalog or the manifest.
func ParseAddArgs(args []string, c Catalog, m *manifest.Manifest) (Selection, error) {
	var sel Selection
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "svc:"):
			n := strings.TrimPrefix(a, "svc:")
			if _, ok := c.service(n); !ok {
				return Selection{}, badArgs(unknownErr("service", n, c.Names()))
			}
			sel.Services = append(sel.Services, n)
		case strings.HasPrefix(a, "repo:"):
			n := strings.TrimPrefix(a, "repo:")
			r, ok := findRepo(m, n)
			if !ok {
				return Selection{}, badArgs(unknownErr("repo", n, repoNames(m)))
			}
			if err := requireLocal(r); err != nil {
				return Selection{}, err
			}
			sel.Repos = append(sel.Repos, n)
		default:
			_, isSvc := c.service(a)
			_, isRepo := findRepo(m, a)
			switch {
			case isSvc && isRepo:
				return Selection{}, badArgs(fmt.Errorf("%q is both a service and a repo; use svc:%s or repo:%s", a, a, a))
			case isSvc:
				sel.Services = append(sel.Services, a)
			case isRepo:
				r, _ := findRepo(m, a)
				if err := requireLocal(r); err != nil {
					return Selection{}, err
				}
				sel.Repos = append(sel.Repos, a)
			default:
				return Selection{}, badArgs(unknownErr("name", a, append(c.Names(), repoNames(m)...)))
			}
		}
	}
	return normalize(sel), nil
}

func requireLocal(r manifest.Repo) error {
	if r.Local == nil {
		return badArgs(fmt.Errorf("repo %s has no local: block (nothing to set up locally)", r.Name))
	}
	return nil
}

func badArgs(err error) error { return exitcode.New(exitcode.BadArgs, err) }

// unknownErr names the closest candidate within edit distance 3, if any.
func unknownErr(kind, name string, candidates []string) error {
	best, bestD := "", 4
	for _, cand := range candidates {
		if d := levenshtein(name, cand); d < bestD {
			best, bestD = cand, d
		}
	}
	if best != "" {
		return fmt.Errorf("unknown %s %q; did you mean %q?", kind, name, best)
	}
	return fmt.Errorf("unknown %s %q", kind, name)
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// LoadState reads the saved selection; ok is false when none was saved yet.
func LoadState(localenvDir string) (Selection, bool, error) {
	b, err := os.ReadFile(filepath.Join(localenvDir, stateFile)) //nolint:gosec // G304 -- path built from the kit's own localenv dir
	if errors.Is(err, os.ErrNotExist) {
		return Selection{}, false, nil
	}
	if err != nil {
		return Selection{}, false, fmt.Errorf("read %s: %w", stateFile, err)
	}
	var s Selection
	if err := json.Unmarshal(b, &s); err != nil {
		return Selection{}, false, fmt.Errorf("parse %s: %w", stateFile, err)
	}
	return normalize(s), true, nil
}

// SaveState writes the selection to zenify-local.json atomically, mode 0600.
// It holds names only, never secrets.
func SaveState(localenvDir string, s Selection) error {
	b, err := json.MarshalIndent(normalize(s), "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(localenvDir, ".zenify-local-*") // CreateTemp creates the file 0600
	if err != nil {
		return fmt.Errorf("write %s: %w", stateFile, err)
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", stateFile, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", stateFile, err)
	}
	if err := os.Rename(name, filepath.Join(localenvDir, stateFile)); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", stateFile, err)
	}
	return nil
}
