package stgenv

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var testKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validKey(k string) bool { return testKeyRe.MatchString(k) }

func TestApplyDotenv(t *testing.T) {
	const base = "A=1\n# c\nB='x'\n"
	cases := []struct {
		name    string
		in      string
		set     map[string]string
		unset   []string
		want    string
		changes []Change
	}{
		{
			// set keeps comments/order, replaces in place, appends new keys
			name: "set replaces in place and appends new key",
			in:   base, set: map[string]string{"B": "y", "C": "z"},
			want:    "A=1\n# c\nB='y'\nC='z'\n",
			changes: []Change{{"B", "change"}, {"C", "add"}},
		},
		{
			name: "unset removes the line and keeps the rest",
			in:   base, unset: []string{"A"},
			want:    "# c\nB='x'\n",
			changes: []Change{{"A", "remove"}},
		},
		{
			// the same value under other quoting must not rewrite the file
			name: "same value in double quotes is unchanged",
			in:   "B=\"x\"\n", set: map[string]string{"B": "x"},
			want:    "B=\"x\"\n",
			changes: []Change{{"B", "unchanged"}},
		},
		{
			name: "unset removes every duplicate line",
			in:   "A=1\nA=2\n", unset: []string{"A"},
			want:    "",
			changes: []Change{{"A", "remove"}},
		},
		{
			// dotenv reads the last duplicate: every one must carry the new value
			name: "set rewrites every duplicate",
			in:   "A=1\n# c\nA=2\n", set: map[string]string{"A": "3"},
			want:    "A='3'\n# c\nA='3'\n",
			changes: []Change{{"A", "change"}},
		},
		{
			// the effective (last) value already matches, but an earlier duplicate differs
			name: "set equal to last duplicate still changes the others",
			in:   "A=1\nA=2\n", set: map[string]string{"A": "2"},
			want:    "A='2'\nA=2\n",
			changes: []Change{{"A", "change"}},
		},
		{
			name: "space before equals matches",
			in:   "KEY = v\n", set: map[string]string{"KEY": "w"},
			want:    "KEY='w'\n",
			changes: []Change{{"KEY", "change"}},
		},
		{
			// no final newline: the new line is separated by exactly one \n and the output ends with \n
			name: "append to file without final newline",
			in:   "A=1", set: map[string]string{"B": "2"},
			want:    "A=1\nB='2'\n",
			changes: []Change{{"B", "add"}},
		},
		{
			// an edit without an append keeps the missing final newline
			name: "in-place change keeps missing final newline",
			in:   "A=1", set: map[string]string{"A": "2"},
			want:    "A='2'",
			changes: []Change{{"A", "change"}},
		},
		{
			// KEY_2 must not be touched when KEY is edited
			name: "prefix key does not match",
			in:   "KEY_2=a\n", set: map[string]string{"KEY": "b"}, unset: []string{"KEY_2X"},
			want:    "KEY_2=a\nKEY='b'\n",
			changes: []Change{{"KEY", "add"}, {"KEY_2X", "unchanged"}},
		},
		{
			name: "export line matches and keeps its prefix",
			in:   "export A=1\n  B=2\n", set: map[string]string{"A": "9", "B": "8"},
			want:    "export A='9'\n  B='8'\n",
			changes: []Change{{"A", "change"}, {"B", "change"}},
		},
		{
			name: "export line is removed by unset",
			in:   "export A=1\nB=2\n", unset: []string{"A"},
			want:    "B=2\n",
			changes: []Change{{"A", "remove"}},
		},
		{
			// dotenv 4 (contact-center-be) keeps an inline comment in the value: an
			// equal value with trailing content is rewritten so every version reads v
			name: "quoted value with inline comment is rewritten",
			in:   "B='x' # note\n", set: map[string]string{"B": "x"},
			want:    "B='x'\n",
			changes: []Change{{"B", "change"}},
		},
		{
			name: "unquoted value with inline comment is rewritten",
			in:   "B=x # note\n", set: map[string]string{"B": "x"},
			want:    "B='x'\n",
			changes: []Change{{"B", "change"}},
		},
		{
			name: "hash inside an unquoted value is rewritten",
			in:   "A=abc#def\n", set: map[string]string{"A": "abc"},
			want:    "A='abc'\n",
			changes: []Change{{"A", "change"}},
		},
		{
			name: "bare single-quoted equal value is unchanged",
			in:   "B='x'\n", set: map[string]string{"B": "x"},
			want:    "B='x'\n",
			changes: []Change{{"B", "unchanged"}},
		},
		{
			// the rewritten line drops the old comment
			name: "unquoted value with inline comment changes",
			in:   "B=x # note\n", set: map[string]string{"B": "y"},
			want:    "B='y'\n",
			changes: []Change{{"B", "change"}},
		},
		{
			name: "crlf file keeps crlf on rewritten and appended lines",
			in:   "A=1\r\nB=2\r\n", set: map[string]string{"A": "3", "C": "4"},
			want:    "A='3'\r\nB=2\r\nC='4'\r\n",
			changes: []Change{{"A", "change"}, {"C", "add"}},
		},
		{
			// changes follow sorted set keys, then unset keys in argument order
			name: "changes are deterministic",
			in:   "Z=1\nY=1\n", set: map[string]string{"M": "1", "B": "1"}, unset: []string{"Z", "Y"},
			want:    "B='1'\nM='1'\n",
			changes: []Change{{"B", "add"}, {"M", "add"}, {"Z", "remove"}, {"Y", "remove"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changes, err := ApplyDotenv(tc.in, tc.set, tc.unset)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("out = %q, want %q", got, tc.want)
			}
			if !reflect.DeepEqual(changes, tc.changes) {
				t.Fatalf("changes = %v, want %v", changes, tc.changes)
			}
		})
	}
}

// A value with a single quote cannot be written as KEY='v'; the error names the
// key, points at the UI, and never echoes the value.
func TestApplyDotenvRejectsSingleQuote(t *testing.T) {
	_, _, err := ApplyDotenv("A=1\n", map[string]string{"SECRET_KEY": "a'bSECRETVAL"}, nil)
	if err == nil {
		t.Fatal("want error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "SECRET_KEY") || !strings.Contains(msg, "zenify infra ui") {
		t.Fatalf("err = %q: want key and zenify infra ui", msg)
	}
	if strings.Contains(msg, "SECRETVAL") {
		t.Fatalf("err leaks the value: %q", msg)
	}
}

// A multi-line quoted value (PEM, JSON) cannot be edited line by line without
// corrupting it, even when another key is the target: refuse the whole file.
const pemEnv = "A=1\nK=\"-----BEGIN\nabc\n-----END\"\n"

func TestApplyDotenvRejectsMultilineValue(t *testing.T) {
	_, _, err := ApplyDotenv(pemEnv, map[string]string{"A": "2"}, nil)
	if err == nil || !strings.Contains(err.Error(), "zenify infra ui") {
		t.Fatalf("err = %v, want multi-line refusal pointing at zenify infra ui", err)
	}
	if strings.Contains(err.Error(), "BEGIN") || strings.Contains(err.Error(), "abc") {
		t.Fatalf("err leaks the value: %q", err)
	}
}

func TestDotenvValuesRejectsMultilineValue(t *testing.T) {
	if _, _, err := DotenvValues(pemEnv); err == nil {
		t.Fatal("want error")
	}
}

func TestApplyDotenvRejectsSetAndUnsetSameKey(t *testing.T) {
	if _, _, err := ApplyDotenv("A=1\n", map[string]string{"A": "2"}, []string{"A"}); err == nil {
		t.Fatal("want error")
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name  string
		data  map[string]string
		field string
		want  Kind
	}{
		{"dotenv field", map[string]string{".env": "A=1"}, ".env", KindDotenv},
		{"per-key with a non-key file", map[string]string{"A": "1", "x.xml": "<x/>"}, ".env", KindPerKey},
		{"config files only", map[string]string{"default.yaml": "a: 1"}, ".env", KindConfig},
		{"chosen field .env.wf", map[string]string{".env.wf": "A=1", "A": "1"}, ".env.wf", KindDotenv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Classify(tc.data, tc.field, validKey); got != tc.want {
				t.Fatalf("Classify = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyPerKey(t *testing.T) {
	data := map[string]string{"A": "1", "B": "1", "D": "1", "x.xml": "<x/>"}
	out, changes := ApplyPerKey(data, map[string]string{"A": "2", "B": "1", "C": "3"}, []string{"D", "E"})
	want := map[string]string{"A": "2", "B": "1", "C": "3", "x.xml": "<x/>"}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("out = %v, want %v", out, want)
	}
	wantChanges := []Change{{"A", "change"}, {"B", "unchanged"}, {"C", "add"}, {"D", "remove"}, {"E", "unchanged"}}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Fatalf("changes = %v, want %v", changes, wantChanges)
	}
	// the caller's map is the read snapshot: it must stay as read
	if data["A"] != "1" || data["D"] != "1" {
		t.Fatalf("input mutated: %v", data)
	}
}

func TestDotenvValues(t *testing.T) {
	// a duplicate key takes its last line, as dotenv does; key order is first appearance
	keys, vals, err := DotenvValues("A=1\n# c\nB='x y'\nA=2\nexport C=\"q\"\n\nD= ' sp' \nE = e\nF=f # note\nG='g' # note\n")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(keys, []string{"A", "B", "C", "D", "E", "F", "G"}) {
		t.Fatalf("keys = %v", keys)
	}
	want := map[string]string{"A": "2", "B": "x y", "C": "q", "D": " sp", "E": "e", "F": "f", "G": "g"}
	if !reflect.DeepEqual(vals, want) {
		t.Fatalf("vals = %v, want %v", vals, want)
	}
}
