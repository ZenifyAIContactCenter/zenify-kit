package modules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ManifestPath is where the manifest lives, relative to the repo root.
	ManifestPath = ".github/modules.json"
	// SchemaVersion is the only manifest version this kit reads.
	SchemaVersion = 1
	// MaxDocBytes caps an AGENTS.md / CLAUDE.md that a module relies on.
	MaxDocBytes = 8 * 1024

	ModeStrict  = "strict"
	ModeRatchet = "ratchet"
)

// Manifest is .github/modules.json.
type Manifest struct {
	Version int      `json:"version"`
	NonCode []string `json:"nonCode"`
	// StaticAssets are globs of hand-written web files served as-is (never
	// built): .js .mjs .cjs .css .html .htm. They belong to no module, run no
	// lint job, and are still counted by check (see StaticExt).
	StaticAssets []string `json:"staticAssets,omitempty"`
	Modules      []Module `json:"modules"`
}

// Module is one registered module. Strict modules take their commands from the
// kit profile and may carry exceptions; ratchet modules declare their own
// commands and may not carry exceptions.
type Module struct {
	Name       string            `json:"name"`
	Include    []string          `json:"include"`
	Lang       string            `json:"lang"`
	Profile    string            `json:"profile"`
	Runtime    string            `json:"runtime,omitempty"`
	Lockfile   string            `json:"lockfile,omitempty"`
	Commands   map[string]string `json:"commands,omitempty"`
	Exceptions []Exception       `json:"exceptions,omitempty"`
}

// Exception is a time-boxed waiver of one rule on a strict module.
type Exception struct {
	Rule    string `json:"rule"`
	Reason  string `json:"reason"`
	Expires string `json:"expires"`
}

// Step is one command a module's profile runs in CI, with the tools it needs.
type Step struct {
	Name  string `json:"name"`
	Run   string `json:"run"`
	Tools []Tool `json:"tools"`
}

// Tool is a tool CI must install, at a pinned version, before running a Step.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Provider is what this package needs from the profile catalog. The real
// implementation adapts internal/profiles (see internal/cli); tests use a fake.
type Provider interface {
	// Names lists every profile name the kit knows.
	Names() []string
	// Has reports whether the named profile exists.
	Has(name string) bool
	// Render returns the config files a strict module's profile generates,
	// as repo-relative path to content. A ratchet profile returns none.
	Render(profile string, m Module) (map[string][]byte, error)
	// Commands returns the steps CI runs for the module.
	Commands(profile string, m Module) []Step
}

// Parse decodes a manifest strictly: an unknown field, trailing data or a
// version other than SchemaVersion is an error.
func Parse(data []byte) (Manifest, error) {
	// Read the version first and without the strict decode, so a manifest
	// from a newer schema says "upgrade the kit" and not "unknown field".
	var probe struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w; fix the JSON syntax (the format is in `zenify modules --help`)", ManifestPath, err)
	}
	if probe.Version != SchemaVersion {
		return Manifest{}, fmt.Errorf("%s: version %d is not supported, this kit reads version %d; set \"version\": %d or upgrade zenify", ManifestPath, probe.Version, SchemaVersion, SchemaVersion)
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w; remove or rename that field (the format is in `zenify modules --help`)", ManifestPath, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("%s: unexpected data after the top-level object; delete everything after the closing brace", ManifestPath)
	}
	return m, nil
}

// Marshal renders a manifest in the canonical form that `zenify module add`
// writes: two-space indent, no HTML escaping, trailing newline.
func Marshal(m Manifest) ([]byte, error) {
	if m.NonCode == nil {
		m.NonCode = []string{}
	}
	if m.Modules == nil {
		m.Modules = []Module{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Load reads and parses the manifest of the repo at root. A symlink is
// refused: an edit to its target would change the effective manifest without
// touching the path every other rule watches.
func Load(root string) (Manifest, error) {
	full := filepath.Join(root, filepath.FromSlash(ManifestPath))
	info, err := os.Lstat(full)
	if err != nil {
		return Manifest{}, err
	}
	if !info.Mode().IsRegular() {
		return Manifest{}, fmt.Errorf("%s is not a regular file (a symlink or special file): replace it with the real manifest", ManifestPath)
	}
	data, err := os.ReadFile(full) //nolint:gosec // G304 -- fixed manifest path under the resolved repo root, checked to be a regular file
	if err != nil {
		return Manifest{}, err
	}
	return Parse(data)
}

// SplitProfile splits "<lang>-<mode>" at the last dash. ok is false unless the
// mode is strict or ratchet and the language part is non-empty.
func SplitProfile(name string) (lang, mode string, ok bool) {
	i := strings.LastIndex(name, "-")
	if i <= 0 {
		return "", "", false
	}
	lang, mode = name[:i], name[i+1:]
	if mode != ModeStrict && mode != ModeRatchet {
		return "", "", false
	}
	return lang, mode, true
}
