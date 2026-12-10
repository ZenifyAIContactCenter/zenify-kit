package modules

import (
	"strings"
	"testing"
)

const goodManifest = `{
  "version": 1,
  "nonCode": ["docs/**", "**/*.md"],
  "modules": [
    {
      "name": "app",
      "include": ["app/**", "tests/**"],
      "lang": "python",
      "profile": "python-ratchet",
      "runtime": "3.12",
      "lockfile": "requirements.txt",
      "commands": {"lint": "ruff check .", "test": "pytest"}
    },
    {
      "name": "svc",
      "include": ["svc/**"],
      "lang": "go",
      "profile": "go-strict",
      "exceptions": [{"rule": "gocognit", "reason": "legacy parser", "expires": "2027-06-30"}]
    }
  ]
}`

func TestParse_Good(t *testing.T) {
	m, err := Parse([]byte(goodManifest))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Version != 1 || len(m.Modules) != 2 || len(m.NonCode) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if m.Modules[0].Commands["lint"] != "ruff check ." || m.Modules[1].Exceptions[0].Rule != "gocognit" {
		t.Errorf("fields not decoded: %+v", m.Modules)
	}
}

func TestParse_Rejects(t *testing.T) {
	cases := map[string]string{
		"not json":          `{`,
		"unknown top field": `{"version":1,"nonCode":[],"modules":[],"extra":1}`,
		"unknown module":    `{"version":1,"nonCode":[],"modules":[{"name":"a","bogus":true}]}`,
		"missing version":   `{"nonCode":[],"modules":[]}`,
		"wrong version":     `{"version":2,"nonCode":[],"modules":[]}`,
		"trailing data":     `{"version":1,"nonCode":[],"modules":[]} {}`,
		"empty":             ``,
	}
	for name, in := range cases {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: Parse accepted %q", name, in)
		}
	}
}

func TestMarshal_RoundTripIsStable(t *testing.T) {
	m, err := Parse([]byte(goodManifest))
	if err != nil {
		t.Fatal(err)
	}
	first, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := Parse(first)
	if err != nil {
		t.Fatalf("Marshal output does not parse: %v", err)
	}
	second, _ := Marshal(m2)
	if string(first) != string(second) {
		t.Errorf("Marshal is not stable:\n%s\n---\n%s", first, second)
	}
	if !strings.HasSuffix(string(first), "\n") {
		t.Error("Marshal output must end with a newline")
	}
}

func TestMarshal_EmptyListsAreArraysNotNull(t *testing.T) {
	out, err := Marshal(Manifest{Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "null") {
		t.Errorf("empty manifest marshals null: %s", out)
	}
}

func TestSplitProfile(t *testing.T) {
	cases := []struct {
		in         string
		lang, mode string
		ok         bool
	}{
		{"python-strict", "python", "strict", true},
		{"typescript-ratchet", "typescript", "ratchet", true},
		{"go-strict", "go", "strict", true},
		{"python", "", "", false},
		{"python-custom", "", "", false},
		{"-strict", "", "", false},
	}
	for _, c := range cases {
		lang, mode, ok := SplitProfile(c.in)
		if lang != c.lang || mode != c.mode || ok != c.ok {
			t.Errorf("SplitProfile(%q) = %q,%q,%v want %q,%q,%v", c.in, lang, mode, ok, c.lang, c.mode, c.ok)
		}
	}
}
