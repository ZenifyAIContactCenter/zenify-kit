package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

const figmaGoodLink = "https://www.figma.com/design/AbC123/Name?node-id=1-2"

func runFigma(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmd()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"figma"}, args...))
	err := root.Execute()
	return buf.String(), err
}

func TestFigmaStatus_JSONMixedLinks(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", t.TempDir())
	out, err := runFigma(t, "status", "--json", figmaGoodLink, "https://www.figma.com/board/x?node-id=1-2")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("want BadArgs, got %v", err)
	}
	var arr []map[string]any
	if jerr := json.Unmarshal([]byte(out), &arr); jerr != nil {
		t.Fatalf("json: %v\n%s", jerr, out)
	}
	if len(arr) != 2 {
		t.Fatalf("want 2 elements, got %d: %s", len(arr), out)
	}
	if arr[0]["state"] != "miss" {
		t.Errorf("good link state = %v", arr[0]["state"])
	}
	if arr[1]["error"] == nil || arr[1]["link"] == nil {
		t.Errorf("bad link element = %v", arr[1])
	}
}

func TestFigmaStatus_NoLinks_BadArgs(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", t.TempDir())
	if _, err := runFigma(t, "status"); exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("want BadArgs, got %v", err)
	}
}

func TestFigmaRecordThenStatusPartial(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", t.TempDir())
	src := filepath.Join(t.TempDir(), "meta.xml")
	if err := os.WriteFile(src, []byte("<frame/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runFigma(t, "record", figmaGoodLink, "--part", "metadata", "--from", src)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if want := "recorded metadata "; len(out) < len(want) || out[:len(want)] != want {
		t.Errorf("out = %q", out)
	}
	out, err = runFigma(t, "status", "--json", figmaGoodLink)
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(out), &arr); err != nil || len(arr) != 1 {
		t.Fatalf("json: %v %s", err, out)
	}
	if arr[0]["state"] != "partial" {
		t.Errorf("state = %v", arr[0]["state"])
	}
	if tbl, err := runFigma(t, "status", figmaGoodLink); err != nil || tbl == "" {
		t.Errorf("table: %q %v", tbl, err)
	}
}

func TestFigmaRecord_BadArgs(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", t.TempDir())
	src := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(src, []byte("x"), 0o600)
	for name, args := range map[string][]string{
		"no from":  {"record", figmaGoodLink, "--part", "metadata"},
		"no part":  {"record", figmaGoodLink, "--from", src},
		"bad part": {"record", figmaGoodLink, "--part", "zzz", "--from", src},
		"bad link": {"record", "https://example.com/x", "--part", "metadata", "--from", src},
	} {
		if _, err := runFigma(t, args...); exitcode.Code(err) != exitcode.BadArgs {
			t.Errorf("%s: want BadArgs, got %v", name, err)
		}
	}
}

func TestFigmaRecord_RecordErrorIsFail(t *testing.T) {
	t.Setenv("ZENIFY_FIGMA_CACHE", t.TempDir())
	_, err := runFigma(t, "record", figmaGoodLink, "--part", "metadata", "--from", filepath.Join(t.TempDir(), "missing"))
	if exitcode.Code(err) != exitcode.Fail {
		t.Fatalf("want Fail, got %v", err)
	}
}
