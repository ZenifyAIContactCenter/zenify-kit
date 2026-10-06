package managed

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestWriter(t *testing.T, apply bool) (*Writer, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "localenv"), 0o750); err != nil {
		t.Fatal(err)
	}
	w := &Writer{
		Root:         root,
		ManifestPath: filepath.Join(root, "localenv", ".zenify-managed.json"),
		Apply:        apply,
		BackupDir:    filepath.Join(root, "backups"),
		Protected:    []string{"localenv/data", "localenv/secrets"},
		Now:          func() time.Time { return time.Date(2026, 10, 6, 13, 4, 5, 0, time.UTC) },
	}
	return w, root
}

func mustWrite(t *testing.T, p string, b []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, mode); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestManagedWriterCreated(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "localenv", "a.txt")
	c, err := w.Write(p, []byte("one\n"), 0o600, PolicyKitOwned)
	if err != nil || c.Outcome != Created {
		t.Fatalf("got %+v err %v", c, err)
	}
	if string(mustRead(t, p)) != "one\n" {
		t.Fatal("content")
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	m, err := Load(w.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get(p); !ok {
		t.Fatal("not recorded")
	}
}

func TestManagedWriterUpdatedWhenUnmodified(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "f")
	if _, err := w.Write(p, []byte("v1\n"), 0o644, PolicyKitOwned); err != nil {
		t.Fatal(err)
	}
	c, err := w.Write(p, []byte("v2\n"), 0o644, PolicyKitOwned)
	if err != nil || c.Outcome != Updated {
		t.Fatalf("got %+v err %v", c, err)
	}
	if string(mustRead(t, p)) != "v2\n" {
		t.Fatal("content")
	}
	c, _ = w.Write(p, []byte("v2\n"), 0o644, PolicyKitOwned)
	if c.Outcome != Unchanged {
		t.Fatalf("got %v", c.Outcome)
	}
}

func TestManagedWriterKitNewWhenUserEdited(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "f")
	if _, err := w.Write(p, []byte("a\nb\n"), 0o644, PolicyKitOwned); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, p, []byte("a\nuser\n"), 0o644)
	c, err := w.Write(p, []byte("a\nc\n"), 0o644, PolicyKitOwned)
	if err != nil || c.Outcome != KitNew || c.Diff == "" {
		t.Fatalf("got %+v err %v", c, err)
	}
	if string(mustRead(t, p)) != "a\nuser\n" {
		t.Fatal("original changed")
	}
	if string(mustRead(t, p+".kit-new")) != "a\nc\n" {
		t.Fatal(".kit-new content")
	}
}

func TestManagedWriterPreexistingDifferentIsKitNew(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "f")
	mustWrite(t, p, []byte("mine\n"), 0o644)
	c, err := w.Write(p, []byte("kit\n"), 0o644, PolicyKitOwned)
	if err != nil || c.Outcome != KitNew {
		t.Fatalf("got %+v err %v", c, err)
	}
	if string(mustRead(t, p)) != "mine\n" || string(mustRead(t, p+".kit-new")) != "kit\n" {
		t.Fatal("files")
	}
}

func TestManagedWriterPreexistingSameIsAdopted(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "f")
	mustWrite(t, p, []byte("same\n"), 0o644)
	c, err := w.Write(p, []byte("same\n"), 0o644, PolicyKitOwned)
	if err != nil || c.Outcome != Adopted {
		t.Fatalf("got %+v err %v", c, err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	m, _ := Load(w.ManifestPath)
	if e, ok := m.Get(p); !ok || e.SHA256 != Fingerprint([]byte("same\n")) {
		t.Fatalf("manifest %+v", e)
	}
	if _, err := os.Stat(p + ".kit-new"); err == nil {
		t.Fatal("unexpected .kit-new")
	}
}

func TestManagedWriterBackupThenWrite(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "repo", ".env")
	mustWrite(t, p, []byte("OLD=1\n"), 0o640)
	c, err := w.Write(p, []byte("NEW=1\n"), 0o600, PolicyBackupThenWrite)
	if err != nil || c.Outcome != BackedUp {
		t.Fatalf("got %+v err %v", c, err)
	}
	bk := filepath.Join(w.BackupDir, "20261006-130405", "repo", ".env")
	if !bytes.Equal(mustRead(t, bk), []byte("OLD=1\n")) {
		t.Fatal("backup content")
	}
	if fi, _ := os.Stat(bk); fi.Mode().Perm() != 0o640 {
		t.Fatalf("backup mode %v", fi.Mode().Perm())
	}
	if string(mustRead(t, p)) != "NEW=1\n" {
		t.Fatal("new content")
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		s := fi.Mode().String()
		if !fi.IsDir() {
			s += string(mustRead(t, p))
		}
		out[p] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestManagedWriterPreviewTouchesNothing(t *testing.T) {
	w, root := newTestWriter(t, false)
	mustWrite(t, filepath.Join(root, "exists"), []byte("x\n"), 0o644)
	mustWrite(t, filepath.Join(root, "same"), []byte("s\n"), 0o644)
	before := snapshotTree(t, root)

	cases := []struct {
		name    string
		content string
		policy  Policy
		want    Outcome
	}{
		{"new", "n\n", PolicyKitOwned, Created},
		{"exists", "y\n", PolicyKitOwned, KitNew},
		{"same", "s\n", PolicyKitOwned, Adopted},
		{"exists", "y\n", PolicyBackupThenWrite, BackedUp},
	}
	for _, tc := range cases {
		c, err := w.Write(filepath.Join(root, tc.name), []byte(tc.content), 0o600, tc.policy)
		if err != nil || c.Outcome != tc.want {
			t.Fatalf("%s: got %+v err %v want %v", tc.name, c, err, tc.want)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	after := snapshotTree(t, root)
	if len(before) != len(after) {
		t.Fatalf("tree changed: %v -> %v", before, after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s changed", k)
		}
	}
	if len(w.Changes()) != len(cases) {
		t.Fatalf("changes %d", len(w.Changes()))
	}
}

func TestManagedWriterProtected(t *testing.T) {
	w, root := newTestWriter(t, true)
	for _, rel := range []string{"localenv/data/x", "localenv/secrets", "localenv/secrets/a/b"} {
		p := filepath.Join(root, rel)
		if _, err := w.Write(p, []byte("x"), 0o600, PolicyKitOwned); err == nil {
			t.Fatalf("write %s: want error", rel)
		}
		if _, err := w.Remove(p); err == nil {
			t.Fatalf("remove %s: want error", rel)
		}
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s created", rel)
		}
	}
	// A sibling that merely shares a name prefix is not protected.
	if _, err := w.Write(filepath.Join(root, "localenv/database.txt"), []byte("x"), 0o600, PolicyKitOwned); err != nil {
		t.Fatalf("sibling refused: %v", err)
	}
}

func TestManagedWriterSecondRunUnchanged(t *testing.T) {
	w, root := newTestWriter(t, true)
	files := map[string]string{"a": "1\n", "sub/b": "2\n"}
	run := func(w *Writer) {
		for n, c := range files {
			if _, err := w.Write(filepath.Join(root, n), []byte(c), 0o644, PolicyKitOwned); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	run(w)
	w2, _ := newTestWriter(t, true)
	w2.Root, w2.ManifestPath = root, w.ManifestPath
	run(w2)
	for _, c := range w2.Changes() {
		if c.Outcome != Unchanged {
			t.Fatalf("%s: %v", c.Path, c.Outcome)
		}
	}
	if len(w2.Changes()) != 2 {
		t.Fatalf("changes %d", len(w2.Changes()))
	}
}

func TestManagedWriterRemove(t *testing.T) {
	w, root := newTestWriter(t, true)
	p := filepath.Join(root, "f")
	if _, err := w.Write(p, []byte("a\n"), 0o644, PolicyKitOwned); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, p, []byte("edited\n"), 0o644)
	c, err := w.Remove(p)
	if err != nil || c.Outcome != Unchanged {
		t.Fatalf("modified: %+v %v", c, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("modified file deleted")
	}
	// Unrecorded file is never deleted.
	q := filepath.Join(root, "user")
	mustWrite(t, q, []byte("u\n"), 0o644)
	if c, _ := w.Remove(q); c.Outcome != Unchanged {
		t.Fatalf("unrecorded: %v", c.Outcome)
	}
	if _, err := os.Stat(q); err != nil {
		t.Fatal("unrecorded file deleted")
	}
	// Unmodified recorded file is removed.
	r := filepath.Join(root, "r")
	if _, err := w.Write(r, []byte("r\n"), 0o644, PolicyKitOwned); err != nil {
		t.Fatal(err)
	}
	c, err = w.Remove(r)
	if err != nil || c.Outcome != Removed {
		t.Fatalf("got %+v %v", c, err)
	}
	if _, err := os.Stat(r); err == nil {
		t.Fatal("not removed")
	}
}

func TestUnifiedDiffHunks(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	b := "1\n2\n3\n4\nFIVE\n6\n7\n8\n9\n10\n"
	got := unifiedDiff(a, b, "old", "new")
	want := "--- old\n+++ new\n@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+FIVE\n 6\n 7\n 8\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// Two distant changes yield two hunks.
	c := strings.Repeat("x\n", 20)
	d := "y\n" + strings.Repeat("x\n", 18) + "z\n"
	if n := strings.Count(unifiedDiff(c, d, "o", "n"), "@@ -"); n != 2 {
		t.Fatalf("hunks %d", n)
	}
	if unifiedDiff(a, a, "o", "n") != "" {
		t.Fatal("identical must be empty")
	}
}

func TestManagedWriterModeExactOnNewAndOverwrite(t *testing.T) {
	w, root := newTestWriter(t, true)
	oldMask := syscallUmask(0)
	defer syscallUmask(oldMask)

	p := filepath.Join(root, "new.env")
	if _, err := w.Write(p, []byte("S=1\n"), 0o600, PolicyKitOwned); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("new mode %v", fi.Mode().Perm())
	}
	q := filepath.Join(root, "old.env")
	mustWrite(t, q, []byte("OLD=1\n"), 0o644)
	if err := os.Chmod(q, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(q, []byte("NEW=1\n"), 0o600, PolicyBackupThenWrite); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(q); fi.Mode().Perm() != 0o600 {
		t.Fatalf("overwrite mode %v", fi.Mode().Perm())
	}
}

func TestManagedWriterTempChmodedBeforeContent(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "s")
	var seen os.FileMode
	beforeWriteHook = func(tmp string) {
		fi, err := os.Stat(tmp)
		if err != nil {
			t.Fatal(err)
		}
		seen = fi.Mode().Perm()
	}
	defer func() { beforeWriteHook = nil }()
	if err := writeFile(p, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if seen != 0o600 {
		t.Fatalf("temp mode before content = %v", seen)
	}
}

func TestManagedWriterSymlinkIntoProtectedRefused(t *testing.T) {
	w, root := newTestWriter(t, true)
	data := filepath.Join(root, "localenv", "data")
	if err := os.MkdirAll(data, 0o750); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(data, "keep"), []byte("k"), 0o600)
	link := filepath.Join(root, "localenv", "x")
	if err := os.Symlink(data, link); err != nil {
		t.Skip("symlink unsupported:", err)
	}
	if _, err := w.Write(filepath.Join(link, "f"), []byte("x"), 0o600, PolicyKitOwned); err == nil {
		t.Fatal("write through link: want error")
	}
	if _, err := os.Stat(filepath.Join(data, "f")); err == nil {
		t.Fatal("file written into protected dir")
	}
	if _, err := w.Remove(filepath.Join(link, "keep")); err == nil {
		t.Fatal("remove through link: want error")
	}
	if _, err := os.Stat(filepath.Join(data, "keep")); err != nil {
		t.Fatal("protected file removed")
	}
}

func TestManagedWriterEscapingRootRefused(t *testing.T) {
	w, root := newTestWriter(t, true)
	outside := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-outside")
	for _, p := range []string{"../escape", outside, filepath.Join(root, "..", "escape2")} {
		if _, err := w.Write(p, []byte("x"), 0o600, PolicyKitOwned); err == nil {
			t.Fatalf("write %s: want error", p)
		}
		if _, err := w.Remove(p); err == nil {
			t.Fatalf("remove %s: want error", p)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("outside file created")
	}
	// A symlink inside Root pointing outside is also an escape.
	out := t.TempDir()
	link := filepath.Join(root, "out")
	if err := os.Symlink(out, link); err != nil {
		t.Skip("symlink unsupported:", err)
	}
	if _, err := w.Write(filepath.Join(link, "f"), []byte("x"), 0o600, PolicyKitOwned); err == nil {
		t.Fatal("symlink escape: want error")
	}
}
