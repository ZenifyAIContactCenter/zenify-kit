package managed

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Outcome says what a Writer did (or, in preview, would do) with one file.
type Outcome int

const (
	Created   Outcome = iota // file was absent; written and recorded
	Updated                  // kit-owned and unmodified; overwritten with new content
	Unchanged                // already has the desired content (or Remove refused)
	KitNew                   // user content kept; new content written to <path>.kit-new
	Adopted                  // pre-existing file already matched; only recorded
	BackedUp                 // pre-existing file copied to BackupDir, then overwritten
	Removed                  // kit-owned, unmodified file deleted
)

// Policy decides what happens to a pre-existing file the kit does not own.
type Policy int

const (
	// PolicyKitOwned keeps differing user content and offers <path>.kit-new.
	PolicyKitOwned Policy = iota
	// PolicyBackupThenWrite copies the file to BackupDir, then overwrites it.
	PolicyBackupThenWrite
)

const kitNewSuffix = ".kit-new"

// Change is one entry of the writer's report. Diff is a unified diff
// (original -> new) and is set only for KitNew.
type Change struct {
	Path    string
	Outcome Outcome
	Diff    string
}

// Writer performs managed writes: it never clobbers user content, records what
// it wrote in its own manifest, and with Apply=false touches nothing on disk.
type Writer struct {
	Root         string   // workspace root; Protected and backup paths are relative to it
	ManifestPath string   // where the writer's own manifest lives
	Apply        bool     // false = preview: report the same Changes, write nothing
	BackupDir    string   // parent of the <yyyymmdd-hhmmss>/ backup directories
	Protected    []string // directory prefixes relative to Root; never written or removed
	Now          func() time.Time

	manifest *Manifest
	changes  []Change
}

func (w *Writer) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Writer) load() error {
	if w.manifest != nil {
		return nil
	}
	m, err := Load(w.ManifestPath)
	if err != nil {
		return err
	}
	w.manifest = m
	return nil
}

func (w *Writer) abs(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(w.Root, path)
}

// resolve returns abs with symlinks resolved in its deepest existing
// ancestor; the not-yet-existing tail is appended unchanged.
func resolve(abs string) (string, error) {
	abs = filepath.Clean(abs)
	var tail []string
	cur := abs
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				r = filepath.Join(r, tail[i])
			}
			return r, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkProtected refuses targets that resolve outside Root or at/under a
// Protected directory, following symlinks on both sides.
func (w *Writer) checkProtected(abs string) error {
	root, err := resolve(w.Root)
	if err != nil {
		return err
	}
	target, err := resolve(abs)
	if err != nil {
		return err
	}
	if !within(root, target) {
		return fmt.Errorf("refusing to touch %s: outside workspace root %s", abs, w.Root)
	}
	for _, p := range w.Protected {
		prot, err := resolve(filepath.Join(w.Root, p))
		if err != nil {
			return err
		}
		if within(prot, target) {
			return fmt.Errorf("refusing to touch protected path %s (under %s)", abs, p)
		}
	}
	return nil
}

func (w *Writer) add(c Change) Change {
	w.changes = append(w.changes, c)
	return c
}

// beforeWriteHook is a test seam called with the temp file path after it has
// been chmoded and before any content is written.
var beforeWriteHook func(tmp string)

// writeFile writes content so that the final path never exists with a mode
// other than mode: a same-directory temp file is chmoded first, filled,
// synced, then renamed over path.
func writeFile(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".zenify-write-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if beforeWriteHook != nil {
		beforeWriteHook(name)
	}
	if _, err := tmp.Write(content); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (w *Writer) record(abs string, content []byte) {
	w.manifest.Entries[abs] = Entry{Path: abs, SHA256: Fingerprint(content)}
}

// Write applies the managed-write semantics to path.
func (w *Writer) Write(path string, content []byte, mode os.FileMode, policy Policy) (Change, error) {
	abs := w.abs(path)
	if err := w.checkProtected(abs); err != nil {
		return Change{}, err
	}
	if err := w.load(); err != nil {
		return Change{}, err
	}
	onDisk, err := os.ReadFile(abs) //nolint:gosec // G304 -- path is computed by this tool from workspace config, not externally-tainted input
	if os.IsNotExist(err) {
		if w.Apply {
			if err := writeFile(abs, content, mode); err != nil {
				return Change{}, err
			}
			w.record(abs, content)
		}
		return w.add(Change{Path: abs, Outcome: Created}), nil
	}
	if err != nil {
		return Change{}, err
	}

	same := bytes.Equal(onDisk, content)
	_, recorded := w.manifest.Get(abs)
	if recorded && w.manifest.DecideRefresh(abs, onDisk) == DecisionUpdate {
		if same {
			return w.add(Change{Path: abs, Outcome: Unchanged}), nil
		}
		if w.Apply {
			if err := writeFile(abs, content, mode); err != nil {
				return Change{}, err
			}
			w.record(abs, content)
		}
		return w.add(Change{Path: abs, Outcome: Updated}), nil
	}

	// Pre-existing and not provably ours (unrecorded, or edited since we wrote it).
	if same {
		if w.Apply {
			w.record(abs, content)
		}
		return w.add(Change{Path: abs, Outcome: Adopted}), nil
	}
	if policy == PolicyBackupThenWrite {
		if w.Apply {
			if err := w.backup(abs, onDisk); err != nil {
				return Change{}, err
			}
			if err := writeFile(abs, content, mode); err != nil {
				return Change{}, err
			}
			w.record(abs, content)
		}
		return w.add(Change{Path: abs, Outcome: BackedUp}), nil
	}
	diff := unifiedDiff(string(onDisk), string(content), abs, abs+kitNewSuffix)
	if w.Apply {
		if err := writeFile(abs+kitNewSuffix, content, mode); err != nil {
			return Change{}, err
		}
	}
	return w.add(Change{Path: abs, Outcome: KitNew, Diff: diff}), nil
}

// backup copies the original to BackupDir/<yyyymmdd-hhmmss>/<path relative to Root>,
// preserving its mode.
func (w *Writer) backup(abs string, original []byte) error {
	rel, err := filepath.Rel(w.Root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = filepath.Base(abs)
	}
	dst := filepath.Join(w.BackupDir, w.now().Format("20060102-150405"), rel)
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(abs); err == nil {
		mode = fi.Mode().Perm()
	}
	return writeFile(dst, original, mode)
}

// Remove deletes a file only when the kit recorded it and it is unmodified.
// Anything else (user-edited, never recorded) is left alone and reported as
// Unchanged without error.
func (w *Writer) Remove(path string) (Change, error) {
	abs := w.abs(path)
	if err := w.checkProtected(abs); err != nil {
		return Change{}, err
	}
	if err := w.load(); err != nil {
		return Change{}, err
	}
	if _, ok := w.manifest.Get(abs); !ok {
		return w.add(Change{Path: abs, Outcome: Unchanged}), nil
	}
	onDisk, err := os.ReadFile(abs) //nolint:gosec // G304 -- path is computed by this tool from workspace config, not externally-tainted input
	if os.IsNotExist(err) {
		if w.Apply {
			delete(w.manifest.Entries, abs)
		}
		return w.add(Change{Path: abs, Outcome: Unchanged}), nil
	}
	if err != nil {
		return Change{}, err
	}
	if w.manifest.DecideRefresh(abs, onDisk) != DecisionUpdate {
		return w.add(Change{Path: abs, Outcome: Unchanged}), nil
	}
	if w.Apply {
		if err := os.Remove(abs); err != nil {
			return Change{}, err
		}
		delete(w.manifest.Entries, abs)
	}
	return w.add(Change{Path: abs, Outcome: Removed}), nil
}

// Changes returns the report of every Write/Remove so far, in call order.
func (w *Writer) Changes() []Change { return append([]Change(nil), w.changes...) }

// Flush saves the manifest. It is a no-op in preview mode.
func (w *Writer) Flush() error {
	if !w.Apply || w.manifest == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(w.ManifestPath), 0o750); err != nil {
		return err
	}
	return w.manifest.Save(w.ManifestPath)
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// lineOps computes a line-based edit script from a to b via an LCS table.
func lineOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

const diffContext = 3

// unifiedDiff renders a unified diff (3 lines of context) from a to b; it
// returns "" when they are identical.
func unifiedDiff(a, b, oldName, newName string) string {
	ops := lineOps(splitLines(a), splitLines(b))
	// oldPos[i]/newPos[i] = old/new lines consumed before ops[i].
	oldPos := make([]int, len(ops)+1)
	newPos := make([]int, len(ops)+1)
	for i, op := range ops {
		oldPos[i+1], newPos[i+1] = oldPos[i], newPos[i]
		if op.kind != '+' {
			oldPos[i+1]++
		}
		if op.kind != '-' {
			newPos[i+1]++
		}
	}
	type span struct{ start, end int }
	var spans []span
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		s, e := max(i-diffContext, 0), min(i+diffContext+1, len(ops))
		if k := len(spans) - 1; k >= 0 && s <= spans[k].end {
			spans[k].end = e
		} else {
			spans = append(spans, span{s, e})
		}
	}
	if len(spans) == 0 {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", oldName, newName)
	for _, sp := range spans {
		oc, nc := oldPos[sp.end]-oldPos[sp.start], newPos[sp.end]-newPos[sp.start]
		oldStart, newStart := oldPos[sp.start]+1, newPos[sp.start]+1
		if oc == 0 {
			oldStart--
		}
		if nc == 0 {
			newStart--
		}
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", hunkRange(oldStart, oc), hunkRange(newStart, nc))
		for _, op := range ops[sp.start:sp.end] {
			sb.WriteByte(op.kind)
			sb.WriteString(op.text)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func hunkRange(start, count int) string {
	if count == 1 {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}
