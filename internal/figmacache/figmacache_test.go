package figmacache

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const pngSig = "\x89PNG\r\n\x1a\n"

func TestParseLink(t *testing.T) {
	ok := []struct{ link, key, node string }{
		{"https://www.figma.com/design/AbCdEfGhIjKlMnOpQrStUv/Design?node-id=25674-15992&t=x", "AbCdEfGhIjKlMnOpQrStUv", "25674:15992"},
		{"https://www.figma.com/design/AAAAAAAAAAAAAAAAAAAAAA/branch/BBBBBBBBBBBBBBBBBBBBBB/X?node-id=1-2", "BBBBBBBBBBBBBBBBBBBBBB", "1:2"},
	}
	for _, c := range ok {
		n, err := ParseLink(c.link)
		if err != nil {
			t.Errorf("ParseLink(%q) err = %v", c.link, err)
			continue
		}
		if n.FileKey != c.key || n.NodeID != c.node || n.Link != c.link {
			t.Errorf("ParseLink(%q) = %+v, want key %q node %q", c.link, n, c.key, c.node)
		}
	}
	for _, l := range []string{
		"https://www.figma.com/board/KEY/X?node-id=1-2",
		"https://www.figma.com/make/KEY/X?node-id=1-2",
		"https://www.figma.com/slides/KEY/X?node-id=1-2",
		"https://www.figma.com/spec/KEY/X?node-id=1-2",
		"https://example.com/x",
		"https://www.figma.com/design/KEY/X?node-id=I12-34;5-6",
		"https://www.figma.com/design/KEY/X?node-id=I12-34%3B5-6",
		"https://www.figma.com/design/KEY/X?node-id=I12-34",
		"https://www.figma.com/design/KEY/X?node-id=T12-34",
		"https://www.figma.com/design/KEY/X?node-id=12-34;5-6",
	} {
		if _, err := ParseLink(l); !errors.Is(err, ErrUnsupported) {
			t.Errorf("ParseLink(%q) err = %v, want ErrUnsupported", l, err)
		} else if !strings.Contains(err.Error(), l) {
			t.Errorf("error %q does not carry link", err)
		}
	}
	if _, err := ParseLink("https://www.figma.com/design/KEY/X?node-id=I12-34"); err == nil || !strings.Contains(err.Error(), "instance or text node, not cacheable") {
		t.Errorf("instance node err = %v", err)
	}
	if _, err := ParseLink("https://www.figma.com/design/KEY/X"); !errors.Is(err, ErrNoNodeID) {
		t.Errorf("no node-id err = %v, want ErrNoNodeID", err)
	}
}

func TestRoot(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", "/tmp/x")
	if got := Root(); got != "/tmp/x" {
		t.Errorf("Root() = %q", got)
	}
	t.Setenv("ZENIFY_FIGMA_CACHE", "")
	if got := Root(); !strings.HasSuffix(got, filepath.Join(".zenify", "cache", "figma")) {
		t.Errorf("Root() = %q", got)
	}
}

func TestNodeDirName(t *testing.T) {
	for in, want := range map[string]string{"12:34": "12-34", "I12:34;5:6": "I12-34_5-6"} {
		if got := NodeDirName(in); got != want {
			t.Errorf("NodeDirName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePart(t *testing.T) {
	for in, want := range map[string]string{
		"metadata": "metadata.xml", "screenshot": "screenshot.png",
		"variables": "variables.json", "design-context": "design-context.md",
	} {
		p, err := ParsePart(in)
		if err != nil || p.FileName() != want {
			t.Errorf("ParsePart(%q) = %q, %v; file want %q", in, p, err, want)
		}
	}
	if _, err := ParsePart("bogus"); err == nil {
		t.Error("ParsePart(bogus) want error")
	}
}

func src(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var testNode = Node{Link: "https://www.figma.com/design/KEY/X?node-id=1-2", FileKey: "KEY", NodeID: "1:2"}

func TestStat(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	st, err := Stat(root, testNode)
	if err != nil || st.State != "miss" {
		t.Fatalf("miss: %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(root, "KEY")); !os.IsNotExist(err) {
		t.Fatalf("Stat created directory: %v", err)
	}
	if st.Dir != filepath.Join(root, "KEY", "1-2") {
		t.Errorf("Dir = %q", st.Dir)
	}

	if _, err := Record(root, testNode, PartMetadata, src(t, "<x/>"), "", now); err != nil {
		t.Fatal(err)
	}
	if st, _ = Stat(root, testNode); st.State != "partial" {
		t.Errorf("metadata only: state %q", st.State)
	}

	if _, err := Record(root, testNode, PartScreenshot, src(t, pngSig+"data"), "", now); err != nil {
		t.Fatal(err)
	}
	if st, _ = Stat(root, testNode); st.State != "hit" || st.Deep {
		t.Errorf("metadata+screenshot: %+v", st)
	}

	if _, err := Record(root, testNode, PartVariables, src(t, "{}"), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Record(root, testNode, PartDesignContext, src(t, "ctx"), "", now); err != nil {
		t.Fatal(err)
	}
	if st, _ = Stat(root, testNode); st.State != "hit" || !st.Deep || len(st.Parts) != 4 {
		t.Errorf("all parts: %+v", st)
	}

	if err := os.Remove(filepath.Join(st.Dir, "screenshot.png")); err != nil {
		t.Fatal(err)
	}
	st, _ = Stat(root, testNode)
	if _, has := st.Parts[PartScreenshot]; st.State != "partial" || has {
		t.Errorf("after delete: %+v", st)
	}
}

func TestRecord_Rejects(t *testing.T) {
	cases := map[string]struct {
		part Part
		from func(t *testing.T) string
	}{
		"missing":        {PartMetadata, func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope") }},
		"empty":          {PartMetadata, func(t *testing.T) string { return src(t, "") }},
		"html shot":      {PartScreenshot, func(t *testing.T) string { return src(t, "<html>") }},
		"json metadata":  {PartMetadata, func(t *testing.T) string { return src(t, `{"a":1}`) }},
		"bad variables":  {PartVariables, func(t *testing.T) string { return src(t, "not json") }},
		"binary context": {PartDesignContext, func(t *testing.T) string { return src(t, "\xff\xfe\x00bad") }},
		"directory":      {PartMetadata, func(t *testing.T) string { return t.TempDir() }},
		"outside temp":   {PartMetadata, outsideFile},
		"symlink":        {PartMetadata, func(t *testing.T) string { return symlinkTo(t, src(t, "<x/>")) }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if _, err := Record(root, testNode, c.part, c.from(t), "", time.Now()); err == nil {
				t.Error("want error")
			}
			if _, err := os.Stat(filepath.Join(Dir(root, testNode), "manifest.json")); !os.IsNotExist(err) {
				t.Errorf("manifest exists (%v)", err)
			}
		})
	}
}

func TestRecord_ScreenshotAndUpdate(t *testing.T) {
	root := t.TempDir()
	t1 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("x", 7*3600))
	t2 := t1.Add(time.Hour)
	shot := pngSig + "pixels"

	m, err := Record(root, testNode, PartScreenshot, src(t, shot), "acct@example.com", t1)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(Dir(root, testNode), "screenshot.png"))
	if string(got) != shot {
		t.Errorf("file content mismatch")
	}
	pi := m.Parts[PartScreenshot]
	if pi.Bytes != int64(len(shot)) || pi.FetchedAt != "2026-12-03T03:00:00Z" {
		t.Errorf("part info %+v", pi)
	}

	m, err = Record(root, testNode, PartMetadata, src(t, "<new/>"), "", t2)
	if err != nil {
		t.Fatal(err)
	}
	if m.Parts[PartScreenshot] != pi {
		t.Errorf("screenshot changed: %+v", m.Parts[PartScreenshot])
	}
	if m.Parts[PartMetadata].FetchedAt != "2026-12-03T04:00:00Z" || m.Parts[PartMetadata].Bytes != 6 {
		t.Errorf("metadata info %+v", m.Parts[PartMetadata])
	}
	if m.Account != "acct@example.com" {
		t.Errorf("account = %q", m.Account)
	}
	if m.FileKey != "KEY" || m.NodeID != "1:2" || m.Link != testNode.Link {
		t.Errorf("manifest ids %+v", m)
	}
	st, _ := Stat(root, testNode)
	if st.Account != "acct@example.com" {
		t.Errorf("Stat account = %q", st.Account)
	}
}

func TestParseLink_RejectsTraversal(t *testing.T) {
	for _, l := range []string{
		"https://figma.com/design/../x?node-id=1-2",
		"https://figma.com/design/%2e%2e/x?node-id=1-2",
	} {
		if _, err := ParseLink(l); !errors.Is(err, ErrUnsupported) {
			t.Errorf("ParseLink(%q) err = %v, want ErrUnsupported", l, err)
		}
	}
	for _, l := range []string{
		"https://figma.com/design/KEY/x?node-id=..%2F..%2Fx",
		"https://figma.com/design/KEY/x?node-id=..",
	} {
		if _, err := ParseLink(l); !errors.Is(err, ErrNoNodeID) {
			t.Errorf("ParseLink(%q) err = %v, want ErrNoNodeID", l, err)
		}
	}
}

func TestStatusJSONSnakeCase(t *testing.T) {
	b, err := json.Marshal(Status{Node: testNode})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"file_key":"KEY"`, `"node_id":"1:2"`, `"link":`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s missing %s", b, want)
		}
	}
}

func TestPartUnknown(t *testing.T) {
	root := t.TempDir()
	if _, err := Record(root, testNode, Part("../evil"), src(t, "x"), "", time.Now()); err == nil {
		t.Error("Record unknown part want error")
	}
	if _, err := Record(root, testNode, PartMetadata, src(t, "<x/>"), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(Dir(root, testNode), "manifest.json")
	data, _ := os.ReadFile(mp)
	data = []byte(strings.Replace(string(data), `"metadata": {`, `"bogus": {"fetched_at":"x","bytes":1},"metadata": {`, 1))
	os.WriteFile(mp, data, 0o644)
	st, err := Stat(root, testNode)
	if err != nil || len(st.Parts) != 1 {
		t.Errorf("Stat = %+v, %v; want bogus part skipped", st, err)
	}
}

// outsideFile is a regular file outside every temp directory: this test file.
func outsideFile(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("figmacache_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range tempRoots() {
		if _, in := relUnder(p, r[0]); in {
			t.Skip("package directory is under the temp directory")
		}
		if _, in := relUnder(p, r[1]); in {
			t.Skip("package directory is under the temp directory")
		}
	}
	return p
}

func symlinkTo(t *testing.T, target string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	return link
}

func TestRelUnder(t *testing.T) {
	sep := string(filepath.Separator)
	root := sep + filepath.Join("private", "tmp")
	for path, want := range map[string]bool{
		root:                                   false,
		filepath.Join(root, "a", "b"):          true,
		sep + filepath.Join("private", "tmpx"): false,
		sep + filepath.Join("Users", "me", ".ssh"): false,
		filepath.Join(root, "..", "etc"):           false,
	} {
		if _, got := relUnder(filepath.Clean(path), root); got != want {
			t.Errorf("relUnder(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestRecord_FileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix modes")
	}
	root := t.TempDir()
	if _, err := Record(root, testNode, PartMetadata, src(t, "<x/>"), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	dir := Dir(root, testNode)
	for name, want := range map[string]os.FileMode{"": 0o700, "metadata.xml": 0o600, "manifest.json": 0o600} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q mode = %v, %v; want %v", name, fi.Mode().Perm(), err, want)
		}
	}
}

func TestRecord_StripsAssetURLs(t *testing.T) {
	root := t.TempDir()
	in := "img src=\"https://www.figma.com/api/mcp/asset/abc-123\" and (http://figma.com/api/mcp/asset/x?y=1) keep https://example.com/a"
	if _, err := Record(root, testNode, PartDesignContext, src(t, in), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(Dir(root, testNode), "design-context.md"))
	want := "img src=\"<figma-asset-url-removed>\" and (<figma-asset-url-removed>) keep https://example.com/a"
	if string(got) != want {
		t.Errorf("design-context = %q, want %q", got, want)
	}
	in = "const img = `https://www.figma.com/api/mcp/asset/abc`;\n[a](https://figma.com/api/mcp/asset/b),<https://figma.com/api/mcp/asset/c>"
	if _, err := Record(root, testNode, PartDesignContext, src(t, in), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(Dir(root, testNode), "design-context.md"))
	want = "const img = `<figma-asset-url-removed>`;\n[a](<figma-asset-url-removed>),<<figma-asset-url-removed>>"
	if string(got) != want {
		t.Errorf("design-context = %q, want %q", got, want)
	}
}

func TestCorruptManifest(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root, testNode)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Stat(root, testNode)
	if err != nil || st.State != "miss" {
		t.Fatalf("Stat corrupt = %+v, %v; want miss", st, err)
	}
	m, err := Record(root, testNode, PartMetadata, src(t, "<x/>"), "", time.Now())
	if err != nil || len(m.Parts) != 1 {
		t.Fatalf("Record over corrupt = %+v, %v", m, err)
	}
	if st, _ = Stat(root, testNode); st.State != "partial" {
		t.Errorf("after record state = %q", st.State)
	}
}

func TestRecord_Concurrent(t *testing.T) {
	root := t.TempDir()
	meta, shot := src(t, "<x/>"), src(t, pngSig+"p")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []struct {
		p    Part
		from string
	}{{PartMetadata, meta}, {PartScreenshot, shot}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = Record(root, testNode, c.p, c.from, "", time.Now())
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if st, _ := Stat(root, testNode); st.State != "hit" {
		t.Errorf("concurrent parts lost: %+v", st)
	}
}

func TestRecord_RemovesStaleTemps(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root, testNode)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTmp, newTmp := filepath.Join(dir, ".tmp-old"), filepath.Join(dir, ".tmp-new")
	for _, p := range []string{oldTmp, newTmp} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldTmp, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Record(root, testNode, PartMetadata, src(t, "<x/>"), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Errorf("stale temp kept: %v", err)
	}
	if _, err := os.Stat(newTmp); err != nil {
		t.Errorf("fresh temp removed: %v", err)
	}
}

func TestRecord_RejectsSymlinkedDirOutsideTemp(t *testing.T) {
	outside := filepath.Dir(outsideFile(t))
	link := filepath.Join(t.TempDir(), "d")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if _, err := Record(t.TempDir(), testNode, PartMetadata, filepath.Join(link, "figmacache_test.go"), "", time.Now()); err == nil || !strings.Contains(err.Error(), "outside the temp directory") {
		t.Errorf("symlinked dir err = %v, want outside the temp directory", err)
	}
}
