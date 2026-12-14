package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/wt"
)

func TestPrintWtChecks(t *testing.T) {
	cfg := &wt.Config{Checks: []wt.Check{
		{Name: "lint", Run: "ruff check .", Paths: []string{"**/*.py"}},
		{Name: "test", Run: "pytest tests/unit"},
		{Name: "docs", Run: "mdl .", Paths: []string{"docs/**"}},
	}}
	cases := []struct {
		name  string
		files []string
		all   bool
		want  string
	}{
		{"python change", []string{"app/x.py"}, false, "lint\truff check .\ntest\tpytest tests/unit\n"},
		{"root py file", []string{"main.py"}, false, "lint\truff check .\ntest\tpytest tests/unit\n"},
		{"docs only", []string{"docs/a/b.md"}, false, "test\tpytest tests/unit\ndocs\tmdl .\n"},
		{"nothing changed", nil, false, ""},
		{"all ignores paths", nil, true, "lint\truff check .\ntest\tpytest tests/unit\ndocs\tmdl .\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := printWtChecks(cfg, c.files, c.all, &b); err != nil || b.String() != c.want {
				t.Fatalf("got %q err %v, want %q", b.String(), err, c.want)
			}
		})
	}
}

func TestPrintWtChecks_UndeclaredAndInvalid(t *testing.T) {
	err := printWtChecks(&wt.Config{}, []string{"a.py"}, false, &bytes.Buffer{})
	if exitcode.Code(err) != exitChecksUndeclared {
		t.Fatalf("undeclared: code %d, want %d (%v)", exitcode.Code(err), exitChecksUndeclared, err)
	}
	err = printWtChecks(&wt.Config{ChecksErr: "boom"}, nil, false, &bytes.Buffer{})
	if err == nil || exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("invalid must fail loudly, not fall back: %v", err)
	}
}

type changedRunner struct{ out map[string]string }

func (f changedRunner) Run(_ string, args ...string) ([]byte, error) {
	k := strings.Join(args, " ")
	if v, ok := f.out[k]; ok {
		return []byte(v), nil
	}
	return nil, errors.New("unexpected: " + k)
}

func TestChangedFiles(t *testing.T) {
	r := changedRunner{out: map[string]string{
		"merge-base origin/staging HEAD":                                   "abc\n",
		"-c core.quotePath=false diff --name-only --diff-filter=ACMRD abc": "a.py\nb/c.py\n",
		"-c core.quotePath=false ls-files --others --exclude-standard":     "new.py\n",
	}}
	got, err := changedFiles(r, "/wt", "origin/staging")
	if err != nil || strings.Join(got, ",") != "a.py,b/c.py,new.py" {
		t.Fatalf("got %v err %v", got, err)
	}
	if _, err := changedFiles(changedRunner{}, "/wt", "origin/staging"); err == nil {
		t.Fatal("missing merge-base must fail")
	}
}
