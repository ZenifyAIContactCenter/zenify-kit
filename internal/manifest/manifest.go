// Package manifest reads the repo-manifest (FR-068): the desired set of repos
// zenify onboarding may wire, versioned inside the kit. Read-only.
package manifest

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Repo is one entry in the manifest desired-set.
type Repo struct {
	Name       string   `yaml:"name"`
	URL        string   `yaml:"url"`
	Path       string   `yaml:"path"` // relative to workspace root, overridable via overlay
	Base       string   `yaml:"base"`
	Tags       []string `yaml:"tags"`
	SecretKeys []string `yaml:"secretKeys"` // repo-only env keys, scaffolded on top of Manifest.SecretKeys; names only, never values (FR-041)
	Local      *Local   `yaml:"local"`      // local-dev profile; nil when the repo declares none
}

// Manifest is the full desired-set plus the GitHub org that owns it.
type Manifest struct {
	Org        string   `yaml:"org"`
	Repos      []Repo   `yaml:"repos"`
	SecretKeys []string `yaml:"secretKeys"` // env keys the kit scaffolds as empty placeholders (FR-065); values never distributed
}

// Load parses a manifest YAML file. A missing file, empty org, or empty repo
// list is an error — the manifest is required input, not optional.
func Load(path string) (*Manifest, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- path is computed internally by this tool from its own config/workspace state, not externally-tainted input
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	return Parse(b, path)
}

// Parse parses manifest YAML bytes. label names the source in error messages
// (a file path, or "embedded" for the compiled-in default).
func Parse(b []byte, label string) (*Manifest, error) {
	var m Manifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if m.Org == "" {
		return nil, fmt.Errorf("manifest %s: org is required", label)
	}
	if len(m.Repos) == 0 {
		return nil, fmt.Errorf("manifest %s: repos is empty", label)
	}
	return &m, nil
}

// LoadWithOverlay loads base, then lets a personal overlay override each repo's
// Path by Name (FR-068 local overlay). A missing overlay file is not an error.
func LoadWithOverlay(basePath, overlayPath string) (*Manifest, error) {
	m, err := Load(basePath)
	if err != nil {
		return nil, err
	}
	return applyOverlay(m, overlayPath)
}

// ParseWithOverlay is LoadWithOverlay for in-memory manifest bytes (the
// embedded default). Same overlay semantics.
func ParseWithOverlay(b []byte, label, overlayPath string) (*Manifest, error) {
	m, err := Parse(b, label)
	if err != nil {
		return nil, err
	}
	return applyOverlay(m, overlayPath)
}

func applyOverlay(m *Manifest, overlayPath string) (*Manifest, error) {
	ob, err := os.ReadFile(overlayPath) //nolint:gosec // G304 -- path is computed internally by this tool from its own config/workspace state, not externally-tainted input
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read overlay: %w", err)
	}
	var ov struct {
		Repos []struct {
			Name  string `yaml:"name"`
			Path  string `yaml:"path"`
			Local *Local `yaml:"local"`
		} `yaml:"repos"`
	}
	if err := yaml.Unmarshal(ob, &ov); err != nil {
		return nil, fmt.Errorf("parse overlay: %w", err)
	}
	for _, o := range ov.Repos {
		for i := range m.Repos {
			if m.Repos[i].Name != o.Name {
				continue
			}
			if o.Path != "" {
				m.Repos[i].Path = o.Path
			}
			if o.Local != nil && m.Repos[i].Local != nil {
				mergeLocal(m.Repos[i].Local, o.Local)
			}
		}
	}
	return m, nil
}

// ByName returns the manifest entry for name.
func (m *Manifest) ByName(name string) (Repo, bool) {
	for _, r := range m.Repos {
		if r.Name == name {
			return r, true
		}
	}
	return Repo{}, false
}
