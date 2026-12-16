package modules

import "testing"

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"app/**", "app/main.py", true},
		{"app/**", "app/a/b/c.py", true},
		{"app/**", "app", false}, // a trailing ** needs at least one segment
		{"app/**", "application/x.py", false},
		{"**/*.md", "README.md", true},
		{"**/*.md", "docs/a/b.md", true},
		{"**/*.md", "docs/a/b.txt", false},
		{"docs/**/*.md", "docs/x.md", true},
		{"docs/**/*.md", "docs/a/b/x.md", true},
		{"docs/**/*.md", "other/x.md", false},
		{"*.py", "main.py", true},
		{"*.py", "app/main.py", false}, // anchored at the repo root, * stays in one segment
		{"scripts/run.sh", "scripts/run.sh", true},
		{"scripts/run.sh", "scripts/run.bash", false},
		{"**", "any/file.txt", true},
		{"a/**/b/**", "a/x/y/b/z.go", true},
		{"a/**/b/**", "a/b/z.go", true},
		{"a/**/b/**", "a/b", false},
		{"svc_?/**", "svc_a/x.py", true},
		{"svc_?/**", "svc_ab/x.py", false},
		{"[ab]/*.go", "a/x.go", true},
		{"[ab]/*.go", "c/x.go", false},
	}
	for _, c := range cases {
		if got := MatchGlob(c.pattern, c.name); got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", c.pattern, c.name, got, c.want)
		}
	}
}

func TestValidateGlob(t *testing.T) {
	good := []string{"app/**", "**/*.md", "*.py", "a/b/c.txt", "[ab]/x"}
	for _, p := range good {
		if err := ValidateGlob(p); err != nil {
			t.Errorf("ValidateGlob(%q) = %v, want nil", p, err)
		}
	}
	bad := []string{"", "/abs/**", "app/", "a//b", "../x/**", "a/./b", "[unclosed/**"}
	for _, p := range bad {
		if err := ValidateGlob(p); err == nil {
			t.Errorf("ValidateGlob(%q) = nil, want an error", p)
		}
	}
}

func TestStaticDir(t *testing.T) {
	cases := map[string]string{
		"app/**":          "app",
		"tests/**":        "tests",
		"scripts/**/*.py": "scripts",
		"a/b/*.go":        "a/b",
		"**/*.py":         ".",
		"*.py":            ".",
		"scripts/run.sh":  "scripts",
		"main.py":         ".",
		"a/[bc]/x.py":     "a",
	}
	for in, want := range cases {
		if got := StaticDir(in); got != want {
			t.Errorf("StaticDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStaticDir_EscapedWildcardIsLiteral(t *testing.T) {
	for in, want := range map[string]string{
		`foo\[bar]/**`: "foo[bar]",
		`a\*b/c/**`:    "a*b/c",
		`foo[bar]/**`:  ".",
		`foo\/**`:      ".",
	} {
		if got := StaticDir(in); got != want {
			t.Errorf("StaticDir(%q) = %q, want %q", in, got, want)
		}
	}
}
