// Package figmacache is the on-disk cache for Figma node data behind
// `zenify figma status|record`. It parses a Figma design link into a node,
// maps the node to a cache directory, reports what is cached, and records a
// part (metadata, screenshot, ...) the agent already fetched. It never touches
// the network: the agent fetches, this package only stores and reports.
package figmacache

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ErrUnsupported marks a link that is not a figma.com design link.
var ErrUnsupported = errors.New("unsupported figma link (only figma.com/design is cached)")

// ErrNoNodeID marks a design link without a node-id query parameter.
var ErrNoNodeID = errors.New("figma link has no node-id")

// Node identifies one Figma node: the original link, the file (or branch) key
// and the node id in colon form.
type Node struct {
	Link    string `json:"link"`
	FileKey string `json:"file_key"`
	NodeID  string `json:"node_id"`
}

var (
	fileKeyRe = regexp.MustCompile(`^[A-Za-z0-9]{1,128}$`)
	nodeSegRe = regexp.MustCompile(`^[IT]?[0-9]+:[0-9]+$`)
)

// validNodeID reports whether every ';'-separated segment looks like a Figma
// node id, so the id is safe to use as a directory name.
func validNodeID(id string) bool {
	for _, seg := range strings.Split(id, ";") {
		if !nodeSegRe.MatchString(seg) {
			return false
		}
	}
	return true
}

// ParseLink extracts the file key and node id from a figma.com/design link.
// A branch link (/design/<file>/branch/<branch>/...) resolves to the branch key.
func ParseLink(link string) (Node, error) {
	raw := strings.TrimSpace(link)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Node{}, fmt.Errorf("%w: %s", ErrUnsupported, link)
	}
	host := strings.ToLower(u.Hostname())
	if host != "figma.com" && !strings.HasSuffix(host, ".figma.com") {
		return Node{}, fmt.Errorf("%w: %s", ErrUnsupported, link)
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 || segs[0] != "design" || segs[1] == "" {
		return Node{}, fmt.Errorf("%w: %s", ErrUnsupported, link)
	}
	key := segs[1]
	if len(segs) >= 4 && segs[2] == "branch" && segs[3] != "" {
		key = segs[3]
	}
	if !fileKeyRe.MatchString(key) {
		return Node{}, fmt.Errorf("%w: %s", ErrUnsupported, link)
	}
	id := nodeIDParam(u.RawQuery)
	if id == "" || !validNodeID(id) {
		return Node{}, fmt.Errorf("%w: %s", ErrNoNodeID, link)
	}
	return Node{Link: link, FileKey: key, NodeID: id}, nil
}

// nodeIDParam reads node-id from a raw query by hand: net/url drops any pair
// containing a literal ';', which instance node ids (I12-34;5-6) carry.
func nodeIDParam(rawQuery string) string {
	for _, pair := range strings.Split(rawQuery, "&") {
		k, v, _ := strings.Cut(pair, "=")
		if k != "node-id" {
			continue
		}
		if dec, err := url.QueryUnescape(v); err == nil {
			v = dec
		}
		if v == "" {
			return ""
		}
		parts := strings.Split(v, ";")
		for i, p := range parts {
			parts[i] = strings.ReplaceAll(p, "-", ":")
		}
		return strings.Join(parts, ";")
	}
	return ""
}

// Root is the cache root: $ZENIFY_FIGMA_CACHE, else ~/.zenify/cache/figma.
func Root() string {
	if v := os.Getenv("ZENIFY_FIGMA_CACHE"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".zenify", "cache", "figma")
}

// NodeDirName makes a node id safe as a directory name.
func NodeDirName(nodeID string) string {
	return strings.NewReplacer(":", "-", ";", "_").Replace(nodeID)
}

// Dir is the cache directory of a node: <root>/<fileKey>/<NodeDirName>.
func Dir(root string, n Node) string {
	return filepath.Join(root, n.FileKey, NodeDirName(n.NodeID))
}

// Part is one cached artifact of a node.
type Part string

const (
	PartMetadata      Part = "metadata"
	PartScreenshot    Part = "screenshot"
	PartVariables     Part = "variables"
	PartDesignContext Part = "design-context"
)

// ParsePart validates a part name.
func ParsePart(s string) (Part, error) {
	switch p := Part(s); p {
	case PartMetadata, PartScreenshot, PartVariables, PartDesignContext:
		return p, nil
	}
	return "", fmt.Errorf("unknown figma part %q (want metadata|screenshot|variables|design-context)", s)
}

func (p Part) known() bool {
	_, err := ParsePart(string(p))
	return err == nil
}

// FileName is the file a part is stored as inside the node directory.
func (p Part) FileName() string {
	switch p {
	case PartMetadata:
		return "metadata.xml"
	case PartScreenshot:
		return "screenshot.png"
	case PartVariables:
		return "variables.json"
	case PartDesignContext:
		return "design-context.md"
	}
	return string(p)
}

// PartInfo describes one recorded part.
type PartInfo struct {
	FetchedAt string `json:"fetched_at"`
	Bytes     int64  `json:"bytes"`
}

// Manifest is the manifest.json stored beside a node's parts.
type Manifest struct {
	Link    string            `json:"link"`
	FileKey string            `json:"file_key"`
	NodeID  string            `json:"node_id"`
	Account string            `json:"account,omitempty"`
	Parts   map[Part]PartInfo `json:"parts"`
}

// Status is what is cached for a node. State is hit (metadata and screenshot
// present), partial (some part present) or miss; Deep means variables and
// design-context are cached too.
type Status struct {
	Node
	Dir     string            `json:"dir"`
	State   string            `json:"state"`
	Deep    bool              `json:"deep"`
	Parts   map[Part]PartInfo `json:"parts"`
	Account string            `json:"account,omitempty"`
}

const manifestName = "manifest.json"

func readManifest(dir string) (Manifest, error) {
	var m Manifest
	data, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("parse %s: %w", filepath.Join(dir, manifestName), err)
	}
	return m, nil
}

// Stat reports the cache state of a node. It only reads: a part counts only
// when it is in the manifest and its file still exists on disk.
func Stat(root string, n Node) (Status, error) {
	dir := Dir(root, n)
	st := Status{Node: n, Dir: dir, State: "miss", Parts: map[Part]PartInfo{}}
	m, err := readManifest(dir)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Account = m.Account
	for p, info := range m.Parts {
		if !p.known() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, p.FileName())); err == nil {
			st.Parts[p] = info
		}
	}
	_, hasMeta := st.Parts[PartMetadata]
	_, hasShot := st.Parts[PartScreenshot]
	_, hasVars := st.Parts[PartVariables]
	_, hasCtx := st.Parts[PartDesignContext]
	switch {
	case hasMeta && hasShot:
		st.State = "hit"
	case len(st.Parts) > 0:
		st.State = "partial"
	}
	st.Deep = hasVars && hasCtx
	return st, nil
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Record stores the file at from as the given part of a node and updates the
// manifest. A non-empty account replaces the recorded one; an empty one keeps it.
func Record(root string, n Node, p Part, from, account string, now time.Time) (Manifest, error) {
	if !p.known() {
		return Manifest{}, fmt.Errorf("unknown figma part %q", string(p))
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", from, err)
	}
	if len(data) == 0 {
		return Manifest{}, fmt.Errorf("%s is empty", from)
	}
	if p == PartScreenshot && !bytes.HasPrefix(data, pngSignature) {
		return Manifest{}, fmt.Errorf("%s is not a PNG image", from)
	}
	dir := Dir(root, n)
	m, err := readManifest(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, err
	}
	if m.Parts == nil {
		m.Parts = map[Part]PartInfo{}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("create %s: %w", dir, err)
	}
	if err := writeAtomic(filepath.Join(dir, p.FileName()), data); err != nil {
		return Manifest{}, err
	}
	m.Link, m.FileKey, m.NodeID = n.Link, n.FileKey, n.NodeID
	if account != "" {
		m.Account = account
	}
	m.Parts[p] = PartInfo{FetchedAt: now.UTC().Format(time.RFC3339), Bytes: int64(len(data))}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	if err := writeAtomic(filepath.Join(dir, manifestName), append(out, '\n')); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// writeAtomic writes via a temp file in the same directory, then renames.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %w", path, errors.Join(werr, cerr))
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
