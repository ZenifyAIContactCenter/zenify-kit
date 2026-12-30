package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// valueInput are the boundaries `env set` reads hidden values from.
type valueInput struct {
	isTTY func() bool                         // stdin is a terminal
	ask   func(prompt string) (string, error) // one line without echo
	stdin io.Reader
}

func defaultValueInput() valueInput {
	return valueInput{
		isTTY: stdinIsTTY,
		// prompts go to stderr, so stdout stays data only
		ask:   func(prompt string) (string, error) { return askHidden(os.Stderr, prompt) },
		stdin: os.Stdin,
	}
}

// checkSetArgs validates the arguments of `env set` without prompting or
// reading stdin, and returns the keys whose value parseSetArgs has to ask for or
// read. A command runs it, then its own target checks, then parseSetArgs, so
// nobody types a secret into a command that was going to fail. No error ever
// contains a value.
func checkSetArgs(args []string, in valueInput) ([]string, error) {
	var hidden []string
	fromStdin, stdinKey := 0, ""
	for i, a := range args {
		k, v, ok := strings.Cut(a, "=")
		// a bare argument that is no key may be a pasted value: do not echo it
		if !ok && !envKeyRe.MatchString(k) {
			return nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("argument %d: expected KEY=VALUE, KEY or KEY=-", i+1))
		}
		if err := checkEnvKey(k); err != nil {
			return nil, err
		}
		switch {
		case !ok:
			if !in.isTTY() {
				return nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("argument %d: no terminal to prompt on: pass %s=- and pipe the value on stdin", i+1, k))
			}
			hidden = append(hidden, k)
		case v == "-":
			fromStdin, stdinKey = fromStdin+1, k
			hidden = append(hidden, k)
		default:
			if err := checkEnvValue(k, v); err != nil {
				return nil, err
			}
		}
	}
	if fromStdin > 1 {
		return nil, exitcode.New(exitcode.BadArgs, errors.New("only one argument can read from stdin (=-)"))
	}
	// a terminal would echo what is typed
	if fromStdin == 1 && in.isTTY() {
		return nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("%s=- reads the value from stdin: pipe it in, or pass %s alone to be prompted", stdinKey, stdinKey))
	}
	return hidden, nil
}

// parseSetArgs reads the arguments of `env set`: KEY=value, KEY (hidden prompt,
// asked twice) or KEY=- (piped stdin). keys are in argument order, listed once;
// the last value of a key wins. No error ever contains a value.
func parseSetArgs(args []string, in valueInput) ([]string, map[string]string, error) {
	if _, err := checkSetArgs(args, in); err != nil {
		return nil, nil, err
	}
	vals := map[string]string{}
	var keys []string
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		var err error
		switch {
		case !ok:
			v, err = promptValue(k, in)
		case v == "-":
			v, err = stdinValue(k, in.stdin)
		}
		if err != nil {
			return nil, nil, err
		}
		if err := checkEnvValue(k, v); err != nil {
			return nil, nil, err
		}
		if _, dup := vals[k]; !dup {
			keys = append(keys, k)
		}
		vals[k] = v
	}
	return keys, vals, nil
}

func promptValue(k string, in valueInput) (string, error) {
	first, err := in.ask("Value for " + k + ": ")
	if err != nil {
		return "", failStep("prompt", fmt.Errorf("%s: %w", k, err))
	}
	again, err := in.ask("Repeat value for " + k + ": ")
	if err != nil {
		return "", failStep("prompt", fmt.Errorf("%s: %w", k, err))
	}
	if first != again {
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("values for %s do not match", k))
	}
	if first == "" {
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("value for %s is empty", k))
	}
	return first, nil
}

// stdinValue reads stdin to EOF and drops one trailing newline.
func stdinValue(k string, r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", failStep("stdin", fmt.Errorf("%s: %w", k, err))
	}
	v, cut := strings.CutSuffix(string(b), "\n")
	if cut {
		v = strings.TrimSuffix(v, "\r")
	}
	if v == "" {
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("%s: the value on stdin is empty", k))
	}
	return v, nil
}

// checkEnvValue rejects a value the .env line cannot carry.
func checkEnvValue(k, v string) error {
	// the injector renders one KEY=value line per key
	if strings.ContainsAny(v, "\r\n") {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s: the value contains a newline", k))
	}
	// the .env line is KEY='value': these are what dotenv would still change
	if v != strings.TrimSpace(v) || (strings.Contains(v, "'") && strings.Contains(v, "#")) {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s: dotenv cannot read back a value with outer spaces, or with both ' and #", k))
	}
	return nil
}
