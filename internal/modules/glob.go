package modules

import (
	"fmt"
	"path"
	"strings"
)

// MatchGlob reports whether the slash-separated repo-relative name matches the
// pattern. Patterns are anchored at the repo root. A "**" segment matches zero
// or more directories, except as the last segment where it matches one or more
// (so "app/**" is everything under app/, never a file named "app"). Every other
// segment uses path.Match: "*", "?" and "[...]" never cross a "/".
func MatchGlob(pattern, name string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			if len(rest) == 0 {
				return len(name) > 0
			}
			for i := 0; i <= len(name); i++ {
				if matchSegments(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// ValidateGlob rejects a pattern MatchGlob cannot give a sane meaning to:
// empty, absolute, with an empty, "." or ".." segment (a trailing slash
// included), with a "**" that is not a whole segment or that follows another
// "**", with "[!" (path.Match negates with "^"), or with a malformed "[...]".
func ValidateGlob(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("empty glob")
	}
	if strings.HasPrefix(pattern, "/") {
		return fmt.Errorf("glob %q must be relative to the repo root", pattern)
	}
	prevStar := false
	for _, seg := range strings.Split(pattern, "/") {
		switch seg {
		case "":
			if strings.HasSuffix(pattern, "/") && !strings.HasSuffix(pattern, "//") && !strings.Contains(strings.TrimSuffix(pattern, "/"), "//") {
				return fmt.Errorf("glob %q has an empty segment (a trailing slash? use %q)", pattern, strings.TrimSuffix(pattern, "/")+"/**")
			}
			return fmt.Errorf("glob %q has an empty segment (remove the doubled slash)", pattern)
		case ".", "..":
			return fmt.Errorf("glob %q must not contain %q", pattern, seg)
		}
		if seg != "**" && strings.Contains(seg, "**") {
			return fmt.Errorf("glob %q: ** must be a whole path segment (write app/**/*.py, not app/**.py)", pattern)
		}
		if seg == "**" && prevStar {
			return fmt.Errorf("glob %q has two ** segments in a row: use one", pattern)
		}
		prevStar = seg == "**"
		if strings.Contains(seg, "[!") {
			return fmt.Errorf("glob %q: use [^...] to negate a character class, not [!...]", pattern)
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("glob %q: %w", pattern, err)
		}
	}
	return nil
}

// escapeGlob turns a literal repo path into a glob that matches only that
// path: path.Match treats \, *, ? and [ as syntax.
func escapeGlob(p string) string {
	var b strings.Builder
	for _, r := range p {
		if strings.ContainsRune(`\*?[`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// StaticDir is the directory a glob is rooted in: its leading segments that
// carry no wildcard. "app/**" is "app", "**/*.py" is ".", "scripts/run.sh" is
// "scripts" (the last segment is the file part, never a directory).
func StaticDir(pattern string) string {
	segs := strings.Split(pattern, "/")
	var dir []string
	for _, s := range segs[:len(segs)-1] {
		lit, ok := literalSegment(s)
		if !ok {
			break
		}
		dir = append(dir, lit)
	}
	if len(dir) == 0 {
		return "."
	}
	return strings.Join(dir, "/")
}

// literalSegment is the text a glob segment matches when it has no real
// wildcard: an escaped \* \? \[ \\ stands for itself, an unescaped one does not.
func literalSegment(seg string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		switch c := seg[i]; c {
		case '\\':
			if i+1 == len(seg) {
				return "", false
			}
			i++
			b.WriteByte(seg[i])
		case '*', '?', '[':
			return "", false
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), true
}
