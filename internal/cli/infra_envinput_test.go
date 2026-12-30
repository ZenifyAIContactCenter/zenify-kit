package cli

import (
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// fakeValueInput answers the hidden prompts in order; with no answers there is
// no terminal.
func fakeValueInput(stdin string, answers ...string) (valueInput, *[]string) {
	prompts := &[]string{}
	return valueInput{
		isTTY: func() bool { return len(answers) > 0 },
		ask: func(p string) (string, error) {
			*prompts = append(*prompts, p)
			a := answers[0]
			answers = answers[1:]
			return a, nil
		},
		stdin: strings.NewReader(stdin),
	}, prompts
}

func TestParseSetArgs_PromptedTwiceAndMatching(t *testing.T) {
	in, prompts := fakeValueInput("", "s3cret", "s3cret")
	keys, vals, err := parseSetArgs([]string{"PASS", "A=1"}, in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "PASS,A" || vals["PASS"] != "s3cret" || vals["A"] != "1" {
		t.Fatalf("keys = %v vals = %v", keys, vals)
	}
	if strings.Join(*prompts, "|") != "Value for PASS: |Repeat value for PASS: " {
		t.Fatalf("prompts = %q", *prompts)
	}
}

func TestParseSetArgs_StdinDropsOneTrailingNewline(t *testing.T) {
	for _, stdin := range []string{"s3cret\n", "s3cret\r\n", "s3cret"} {
		in, _ := fakeValueInput(stdin)
		_, vals, err := parseSetArgs([]string{"PASS=-"}, in)
		if err != nil || vals["PASS"] != "s3cret" {
			t.Fatalf("%q: vals = %v err = %v", stdin, vals, err)
		}
	}
}

// Rejected input is BadArgs, says why, and never echoes the value.
func TestParseSetArgs_RejectsWithoutTheValue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		stdin   string
		answers []string
		want    string
	}{
		{"mismatch", []string{"PASS"}, "", []string{"s3cret", "s3creT"}, "values for PASS do not match"},
		{"no terminal", []string{"PASS"}, "", nil, "PASS=-"},
		{"two stdin args", []string{"A=-", "B=-"}, "s3cret", nil, "only one"},
		{"empty stdin", []string{"PASS=-"}, "\n", nil, "empty"},
		{"outer space", []string{"PASS=-"}, "s3cret b ", nil, "outer spaces"},
		{"second newline kept", []string{"PASS=-"}, "s3cret\n\n", nil, "newline"},
		{"prompted quote and hash", []string{"PASS"}, "", []string{"s3cret'#", "s3cret'#"}, "both ' and #"},
		{"stdin is a terminal", []string{"PASS=-"}, "s3cret", []string{"unused"}, "PASS=- reads the value from stdin"},
		{"empty prompt", []string{"PASS"}, "", []string{"", ""}, "value for PASS is empty"},
		{"bare non-key", []string{"s3cret!"}, "", nil, "argument 1"},
		{"bad key before any prompt", []string{"PASS", "1BAD=s3cret"}, "", []string{"unused"}, "1BAD"},
	} {
		in, prompts := fakeValueInput(tc.stdin, tc.answers...)
		_, _, err := parseSetArgs(tc.args, in)
		if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
		if strings.Contains(err.Error(), "s3cre") {
			t.Fatalf("%s: value in the error: %v", tc.name, err)
		}
		if tc.name == "bad key before any prompt" && len(*prompts) != 0 {
			t.Fatalf("prompted before validating keys: %q", *prompts)
		}
	}
}
