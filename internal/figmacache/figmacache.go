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
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/lock"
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
	nodeIDRe  = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
)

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
	if strings.HasPrefix(id, "I") || strings.HasPrefix(id, "T") || strings.Contains(id, ";") {
		// get_screenshot and get_variable_defs only take plain <n>:<n> ids.
		return Node{}, fmt.Errorf("%w: instance or text node, not cacheable: %s", ErrUnsupported, link)
	}
	if id == "" || !nodeIDRe.MatchString(id) {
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

// readManifest reads a node's manifest. An unparseable manifest reads as an
// empty one: Stat reports a miss and Record replaces it with a fresh manifest.
func readManifest(dir string) (Manifest, error) {
	var m Manifest
	data, err := os.ReadFile(filepath.Join(dir, manifestName)) //nolint:gosec // G304 -- dir is Dir(root, n): fileKey and nodeId pass ParseLink's allowlist, so the path stays inside the cache root
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, nil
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

// MaxRecordBytes caps the size of a file Record accepts.
const MaxRecordBytes = 20 << 20

const (
	lockWait     = 5 * time.Second
	lockRetry    = 50 * time.Millisecond
	tmpStaleAge  = 10 * time.Minute
	assetURLMark = "<figma-asset-url-removed>"
)

// assetURLRe matches the short-lived asset URLs get_design_context returns.
var assetURLRe = regexp.MustCompile("https?://[^\\s\"'`()<>\\[\\],;]*figma\\.com/api/mcp/asset/[^\\s\"'`()<>\\[\\],;]*")

// tempRoots are the directories --from may live under: os.TempDir() and,
// outside Windows, /tmp. Each comes in its given and its symlink-resolved
// form (on macOS /tmp is /private/tmp and $TMPDIR is under /private/var).
func tempRoots() [][2]string {
	cands := []string{os.TempDir()}
	if runtime.GOOS != "windows" {
		cands = append(cands, "/tmp")
	}
	var roots [][2]string
	for _, c := range cands {
		if r, err := filepath.EvalSymlinks(c); err == nil {
			roots = append(roots, [2]string{filepath.Clean(c), r})
		}
	}
	return roots
}

// relUnder returns path relative to root when path is inside root (not root
// itself). Both must be absolute and clean.
func relUnder(path, root string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// readSource reads the --from file: a regular file (not a symlink) inside a
// temp directory, at most MaxRecordBytes. The file is opened through an
// os.Root on the temp directory, so no symlink or ".." along the path can
// lead the read outside it, even if a directory is swapped after a check.
func readSource(from string) ([]byte, error) {
	abs, err := filepath.Abs(from)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	rootDir, rel := "", ""
	for _, r := range tempRoots() {
		if x, ok := relUnder(abs, r[0]); ok {
			rootDir, rel = r[1], x
			break
		}
		if x, ok := relUnder(abs, r[1]); ok {
			rootDir, rel = r[1], x
			break
		}
	}
	if rootDir == "" {
		return nil, fmt.Errorf("%s is outside the temp directory: --from must be a file under $TMPDIR or /tmp", from)
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	defer func() { _ = root.Close() }()
	// Check the type before opening: opening a FIFO with no writer blocks forever.
	li, err := root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s is outside the temp directory or unreadable: %w", from, err)
	}
	if li.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink: --from must be a regular file", from)
	}
	if !li.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", from)
	}
	f, err := root.Open(rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s is outside the temp directory or unreadable: %w", from, err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", from)
	}
	if fi.Size() > MaxRecordBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", from, MaxRecordBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxRecordBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	if len(data) > MaxRecordBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", from, MaxRecordBytes)
	}
	return data, nil
}

// checkContent rejects data that does not look like the given part.
func checkContent(p Part, from string, data []byte) error {
	switch p {
	case PartMetadata:
		if t := bytes.TrimLeft(data, " \t\r\n"); len(t) == 0 || t[0] != '<' {
			return fmt.Errorf("%s is not get_metadata XML (must start with '<')", from)
		}
	case PartScreenshot:
		if !bytes.HasPrefix(data, pngSignature) {
			return fmt.Errorf("%s is not a PNG image", from)
		}
	case PartVariables:
		if !json.Valid(data) {
			return fmt.Errorf("%s is not valid JSON", from)
		}
	case PartDesignContext:
		if !utf8.Valid(data) {
			return fmt.Errorf("%s is not UTF-8 text", from)
		}
	}
	return nil
}

// lockNode takes the node directory lock (internal/lock, .zenify.lock),
// retrying every lockRetry while another process holds it, up to lockWait.
func lockNode(dir string, now time.Time) (*lock.Handle, error) {
	host, _ := os.Hostname()
	deadline := time.Now().Add(lockWait)
	for {
		h, err := lock.Acquire(dir, os.Getpid(), host, now.Unix())
		if err == nil {
			return h, nil
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return nil, fmt.Errorf("lock %s: %w", dir, err)
		}
		time.Sleep(lockRetry)
	}
}

// removeStaleTemps deletes .tmp-* files a crashed writeAtomic left behind.
func removeStaleTemps(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	for _, m := range matches {
		if fi, err := os.Lstat(m); err == nil && time.Since(fi.ModTime()) > tmpStaleAge {
			_ = os.Remove(m)
		}
	}
}

// Record stores the file at from as the given part of a node and updates the
// manifest. from must be a regular file under the temp directory whose content
// matches the part. Asset URLs are stripped from design-context. A non-empty
// account replaces the recorded one; an empty one keeps it.
func Record(root string, n Node, p Part, from, account string, now time.Time) (Manifest, error) {
	if !p.known() {
		return Manifest{}, fmt.Errorf("unknown figma part %q", string(p))
	}
	data, err := readSource(from)
	if err != nil {
		return Manifest{}, err
	}
	if len(data) == 0 {
		return Manifest{}, fmt.Errorf("%s is empty", from)
	}
	if err := checkContent(p, from, data); err != nil {
		return Manifest{}, err
	}
	if p == PartDesignContext {
		data = assetURLRe.ReplaceAll(data, []byte(assetURLMark))
	}
	dir := Dir(root, n)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Manifest{}, fmt.Errorf("create %s: %w", dir, err)
	}
	h, err := lockNode(dir, now)
	if err != nil {
		return Manifest{}, err
	}
	defer func() { _ = h.Release() }()
	removeStaleTemps(dir)
	m, err := readManifest(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, err
	}
	if m.Parts == nil {
		m.Parts = map[Part]PartInfo{}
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
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", path, errors.Join(werr, cerr))
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
