package stgenv

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// Kind says how the variables of a secret are stored.
type Kind int

const (
	// KindDotenv: one field holds a whole .env file.
	KindDotenv Kind = iota
	// KindPerKey: each variable is its own field.
	KindPerKey
	// KindConfig: the fields are config files, not variables.
	KindConfig
)

// Classify reports the Kind of data: the field named field present → Dotenv;
// at least one field named like a variable → PerKey; otherwise Config.
func Classify(data map[string]string, field string, validKey func(string) bool) Kind {
	if _, ok := data[field]; ok {
		return KindDotenv
	}
	for k := range data {
		if validKey(k) {
			return KindPerKey
		}
	}
	return KindConfig
}

// Change is the effect of an edit on one requested key. Op is add, change,
// remove or unchanged. It never carries a value.
type Change struct {
	Key, Op string
}

// requestOrder lists the set keys sorted, then the unset keys in argument
// order, so the reported changes are deterministic. A key both set and unset
// is rejected.
func requestOrder(set map[string]string, unset []string) ([]string, error) {
	keys := make([]string, 0, len(set)+len(unset))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range unset {
		if _, ok := set[k]; ok {
			return nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("key %s is both set and unset", k))
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// lineKey splits a .env line into the prefix before the key (leading spaces and
// an optional "export "), the key, and the raw text after the first '='.
// Like dotenv, whitespace between the key and '=' is allowed.
// ok is false for blank, comment and non-assignment lines.
func lineKey(line string) (prefix, key, raw string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	if after, found := strings.CutPrefix(rest, "export "); found {
		rest = strings.TrimLeft(after, " \t")
	}
	if strings.HasPrefix(rest, "#") {
		return "", "", "", false
	}
	key, raw, found := strings.Cut(rest, "=")
	key = strings.TrimRight(key, " \t")
	if !found || key == "" || strings.ContainsAny(key, " \t") {
		return "", "", "", false
	}
	return line[:len(line)-len(rest)], key, raw, true
}

// parseValue reads the raw text after '=' the way dotenv does: a value opening
// with ', " or ` is the text up to the first unescaped matching quote (what
// follows, such as a comment, is ignored); an unquoted value ends at the first
// '#' and is trimmed. open is true when the quote does not close on this line,
// i.e. the value spans several lines. bare is true when nothing follows the
// value on the line: no '#' after an unquoted value, no text after the closing
// quote. Only a bare value reads the same in dotenv 4 (no comment stripping)
// and dotenv 16/17.
func parseValue(raw string) (val string, open, bare bool) {
	v := strings.TrimSpace(raw)
	if v != "" && strings.IndexByte("'\"`", v[0]) >= 0 {
		for i := 1; i < len(v); i++ {
			switch v[i] {
			case '\\':
				i++
			case v[0]:
				return v[1:i], false, strings.TrimSpace(v[i+1:]) == ""
			}
		}
		return "", true, false
	}
	if i := strings.IndexByte(v, '#'); i >= 0 {
		return strings.TrimSpace(v[:i]), false, false
	}
	return v, false, true
}

// checkSingleLine fails when any assignment opens a quoted value that does not
// close on its line: editing such a file line by line would corrupt it.
func checkSingleLine(lines []string) error {
	for _, l := range lines {
		if _, key, raw, ok := lineKey(l); ok {
			if _, open, _ := parseValue(raw); open {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("the .env holds a multi-line quoted value (key %s) that this command cannot edit safely: edit it in zenify infra ui", key))
			}
		}
	}
	return nil
}

// ApplyDotenv edits the .env text. set rewrites every KEY= line as KEY='v'
// (each keeps its leading spaces and "export " prefix), or appends one when
// none matches: dotenv reads the last duplicate, so rewriting only one would
// be silently ignored. A key is unchanged only when every matching line
// already holds v with nothing after it (no inline comment), so unchanged is
// byte-safe for dotenv 4 and 16/17. unset removes every KEY= line. Every other line stays byte-identical. The
// output ends with a newline if the input did or a line was appended; with
// CRLF line endings a rewritten line keeps its \r and an appended line gets one.
// A file holding a multi-line quoted value is refused.
// changes lists the set keys sorted, then the unset keys in argument order.
func ApplyDotenv(text string, set map[string]string, unset []string) (out string, changes []Change, err error) {
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if strings.Contains(set[k], "'") {
			return "", nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("value of %s contains a single quote, which a .env line cannot hold here: edit it in zenify infra ui", k))
		}
	}
	order, err := requestOrder(set, unset)
	if err != nil {
		return "", nil, err
	}

	trailingNL := strings.HasSuffix(text, "\n")
	var lines []string
	if text != "" {
		lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	if err := checkSingleLine(lines); err != nil {
		return "", nil, err
	}
	crlf := strings.Contains(text, "\r\n")

	appended := false
	for _, k := range order {
		if v, ok := set[k]; ok {
			matched, differs := false, false
			for i, l := range lines {
				prefix, key, raw, ok := lineKey(l)
				if !ok || key != k {
					continue
				}
				matched = true
				// a value with trailing content is rewritten even when equal, so
				// every dotenv version reads exactly v
				if old, _, bare := parseValue(raw); old != v || !bare {
					differs = true
					cr := ""
					if strings.HasSuffix(l, "\r") {
						cr = "\r"
					}
					lines[i] = prefix + k + "='" + v + "'" + cr
				}
			}
			switch {
			case !matched:
				line := k + "='" + v + "'"
				if crlf {
					// the last line of a file without a final newline gets its terminator too
					if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\r") {
						lines[n-1] += "\r"
					}
					line += "\r"
				}
				lines = append(lines, line)
				appended = true
				changes = append(changes, Change{k, "add"})
			case differs:
				changes = append(changes, Change{k, "change"})
			default:
				changes = append(changes, Change{k, "unchanged"})
			}
			continue
		}
		n := len(lines)
		lines = slices.DeleteFunc(lines, func(l string) bool { _, key, _, ok := lineKey(l); return ok && key == k })
		if len(lines) < n {
			changes = append(changes, Change{k, "remove"})
		} else {
			changes = append(changes, Change{k, "unchanged"})
		}
	}

	out = strings.Join(lines, "\n")
	if len(lines) > 0 && (trailingNL || appended) {
		out += "\n"
	}
	return out, changes, nil
}

// ApplyPerKey returns a copy of data with set and unset applied; fields that
// are not variables are kept as they are. changes follow ApplyDotenv's order.
func ApplyPerKey(data map[string]string, set map[string]string, unset []string) (out map[string]string, changes []Change) {
	out = make(map[string]string, len(data)+len(set))
	for k, v := range data {
		out[k] = v
	}
	order := slices.Sorted(maps.Keys(set))
	order = append(order, unset...)
	for _, k := range order {
		old, exists := out[k]
		if v, ok := set[k]; ok {
			switch {
			case !exists:
				changes = append(changes, Change{k, "add"})
			case old == v:
				changes = append(changes, Change{k, "unchanged"})
				continue
			default:
				changes = append(changes, Change{k, "change"})
			}
			out[k] = v
			continue
		}
		if exists {
			delete(out, k)
			changes = append(changes, Change{k, "remove"})
		} else {
			changes = append(changes, Change{k, "unchanged"})
		}
	}
	return out, changes
}

// DotenvValues parses .env text: keys in order of first appearance, values
// read like ApplyDotenv compares them; a duplicate key takes its last line,
// as dotenv does. A file holding a multi-line quoted value is refused.
func DotenvValues(text string) (keys []string, vals map[string]string, err error) {
	lines := strings.Split(text, "\n")
	if err := checkSingleLine(lines); err != nil {
		return nil, nil, err
	}
	vals = map[string]string{}
	for _, l := range lines {
		_, k, raw, ok := lineKey(l)
		if !ok {
			continue
		}
		if _, seen := vals[k]; !seen {
			keys = append(keys, k)
		}
		vals[k], _, _ = parseValue(raw)
	}
	return keys, vals, nil
}
