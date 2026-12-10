// Package modules reads and enforces a repo's module manifest,
// .github/modules.json (schema v1).
//
// The manifest registers every code module of a repo: which files belong to
// it (include globs), its language, and the kit profile (strict or ratchet)
// that gates it. Check is fail-closed: a tracked code file that belongs to no
// module, a language without a profile, or a generated config edited by hand
// all fail. Plan resolves which modules a diff touches, with the commands to
// run, so CI executes exactly the kit's output and nothing hand-written.
//
// The package is pure mechanism. Profiles live elsewhere and reach it through
// the Provider interface, because internal/profiles imports this package for
// the Module type: importing it back would be a cycle.
package modules
