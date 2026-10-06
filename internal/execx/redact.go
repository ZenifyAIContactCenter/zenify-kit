package execx

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	redactMask   = "***"
	redactMinLen = 4
)

// uriPassword matches the password part of scheme://user:pass@host.
var uriPassword = regexp.MustCompile(`(://[^/\s:@]+:)[^@\s/]+(@)`)

// Redactor masks known secret values (and URI passwords) in text so command
// output and errors can be shown without leaking credentials.
type Redactor struct {
	mu      sync.Mutex
	secrets []string
}

// NewRedactor returns a Redactor seeded with values.
func NewRedactor(values ...string) *Redactor {
	r := &Redactor{}
	for _, v := range values {
		r.Add(v)
	}
	return r
}

// Add registers a secret. Empty values and values shorter than 4 characters
// are ignored: masking them would corrupt unrelated text.
func (r *Redactor) Add(v string) {
	if len(v) < redactMinLen {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.secrets {
		if s == v {
			return
		}
	}
	r.secrets = append(r.secrets, v)
	// Longest first so a secret containing another is masked whole.
	sort.SliceStable(r.secrets, func(i, j int) bool { return len(r.secrets[i]) > len(r.secrets[j]) })
}

// String returns s with every registered secret and URI password replaced by ***.
// A nil Redactor still masks URI passwords.
func (r *Redactor) String(s string) string {
	if r != nil {
		r.mu.Lock()
		secrets := append([]string(nil), r.secrets...)
		r.mu.Unlock()
		for _, v := range secrets {
			s = strings.ReplaceAll(s, v, redactMask)
		}
	}
	return uriPassword.ReplaceAllString(s, "${1}"+redactMask+"${2}")
}

// Bytes is String over a byte slice.
func (r *Redactor) Bytes(b []byte) []byte { return []byte(r.String(string(b))) }
