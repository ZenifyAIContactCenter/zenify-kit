package modules

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Violation is one rule breach. Code is a stable id, Subject the file or
// module it is about, Message says what is wrong, Fix says how to clear it:
// a runnable `zenify ...` command when one exists, else the exact edit.
type Violation struct {
	Code    string
	Subject string
	Message string
	Fix     string
}

// CheckInput is everything Check reads. Files is the repo's tracked and
// untracked-but-not-ignored paths, repo-relative with forward slashes.
// Untracked is the subset of Files git does not track yet: such a file is
// checked only if it is code, so a scratch file never makes the check fail
// locally while it passes in CI.
type CheckInput struct {
	Repo      string
	Manifest  Manifest
	Files     []string
	Untracked []string
	Provider  Provider
	Now       time.Time
	// FixRepo is the --repo value the user passed, "" for the current
	// directory. Every `zenify ...` command a Fix prints carries it, so the
	// command runs on the repo that was checked.
	FixRepo string
}

var moduleNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// CheckLockfileShape rejects a lockfile value that is not a clean repo path or
// that names a code file (a lockfile is exempt from classification, so a
// script named here would hide from the one-module rule). "" is fine here:
// whether a lockfile is required is a separate rule.
func CheckLockfileShape(lockfile string) error {
	if lockfile == "" {
		return nil
	}
	if err := SafeRelPath(lockfile); err != nil {
		return fmt.Errorf("lockfile %v", err)
	}
	if languageOf(lockfile) != "" {
		return fmt.Errorf("lockfile %q is a code file, not a lockfile", lockfile)
	}
	return nil
}

// CheckRuntimeShape rejects a runtime string CI could not safely read as a
// version. "" is fine: it means "the profile's default".
func CheckRuntimeShape(runtime string) error {
	if runtime != "" && !runtimeRE.MatchString(runtime) {
		return fmt.Errorf("runtime %q must be a version such as 3.12 or 22 (letters, digits and . _ + - only, at most 32)", runtime)
	}
	return nil
}

// runtimeRE bounds the runtime string: CI reads it into a job, so it must not
// carry shell or expression syntax.
var runtimeRE = regexp.MustCompile(`^[0-9A-Za-z._+-]{1,32}$`)

// allowedCommands are the keys a ratchet module may declare.
var allowedCommands = []string{"lint", "type", "test"}

// langNoLockfile lists languages whose modules have no dependency manifest to
// lock, so no lockfile is required.
var langNoLockfile = map[string]bool{"shell": true}

// lockfileCandidates are the lockfile names `module add` suggests per language.
var lockfileCandidates = map[string][]string{
	"python":     {"requirements.txt", "uv.lock", "poetry.lock"},
	"typescript": {"package-lock.json", "pnpm-lock.yaml", "yarn.lock"},
	"go":         {"go.sum"},
}

const kitPR = "PR to zenify-kit"

// Check applies every rule to a repo. It returns the violations sorted by
// code, subject and message; an empty result means the repo is clean.
func Check(in CheckInput) []Violation {
	m, p := in.Manifest, in.Provider
	vs := ValidateManifest(m, p, in.Now)

	rendered, rvs := RenderFiles(m, p)
	vs = append(vs, rvs...)

	// A declared lockfile is exempt from classification, but only if it is not
	// code: otherwise naming a script as "lockfile" would hide it from the gate.
	exempt := map[string]bool{ManifestPath: true}
	for _, mod := range m.Modules {
		if mod.Lockfile != "" && languageOf(mod.Lockfile) == "" {
			exempt[mod.Lockfile] = true
		}
	}
	for _, f := range rendered {
		exempt[f.Path] = true
	}
	untracked := setOf(in.Untracked...)
	present := make(map[string]bool, len(in.Files)) // everything on disk, to guess lockfiles
	tracked := make(map[string]bool, len(in.Files)) // what CI will see, for the presence rules
	for _, f := range in.Files {
		present[f] = true
		if !untracked[f] {
			tracked[f] = true
		}
	}

	// A tracked symlink whose target is not committed is no file at all in a
	// CI checkout: that holds for a lockfile and for an AGENTS.md/CLAUDE.md.
	pruneDanglingSymlinks(in.Repo, m, tracked)

	vs = append(vs, checkFiles(m, p, in.Files, untracked, exempt, present, in.FixRepo)...)
	for i, mod := range m.Modules {
		vs = append(vs, checkLockfile(i, mod, tracked)...)
	}
	vs = append(vs, checkDocs(in.Repo, m, tracked)...)
	vs = append(vs, checkTamper(in.Repo, rendered, tracked, untracked, in.FixRepo)...)

	sortViolations(vs)
	return vs
}

// ValidateManifest applies the rules that need only the manifest and the
// profile catalog: shape, profiles, commands, exceptions and their expiry.
func ValidateManifest(m Manifest, p Provider, now time.Time) []Violation {
	var vs []Violation
	for _, g := range m.NonCode {
		if err := ValidateGlob(g); err != nil {
			vs = append(vs, Violation{
				Code: "module-invalid", Subject: "nonCode", Message: err.Error(),
				Fix: `fix the glob in "nonCode" of ` + ManifestPath,
			})
		}
	}
	for _, g := range m.StaticAssets {
		if err := ValidateGlob(g); err != nil {
			vs = append(vs, Violation{
				Code: "module-invalid", Subject: "staticAssets", Message: err.Error(),
				Fix: `fix the glob in "staticAssets" of ` + ManifestPath,
			})
		}
	}
	seen := map[string]bool{}
	for i, mod := range m.Modules {
		vs = append(vs, validateModule(i, mod, p, now, seen)...)
	}
	return vs
}

func subjectOf(i int, mod Module) string {
	if mod.Name == "" {
		return fmt.Sprintf("modules[%d]", i)
	}
	return mod.Name
}

func validateModule(i int, mod Module, p Provider, now time.Time, seen map[string]bool) []Violation {
	var vs []Violation
	subj := subjectOf(i, mod)
	invalid := func(msg, fix string) {
		vs = append(vs, Violation{Code: "module-invalid", Subject: subj, Message: msg, Fix: fix})
	}
	editFix := "edit module " + subj + " in " + ManifestPath

	switch {
	case mod.Name == "":
		invalid("module has no name", editFix)
	case !moduleNameRE.MatchString(mod.Name):
		invalid(fmt.Sprintf("module name %q must match %s", mod.Name, moduleNameRE), editFix)
	case seen[mod.Name]:
		invalid(fmt.Sprintf("module name %q is used twice", mod.Name), "rename one of the modules in "+ManifestPath)
	}
	seen[mod.Name] = true

	if len(mod.Include) == 0 {
		invalid(`module has no "include" globs`, editFix)
	}
	for _, g := range mod.Include {
		if err := ValidateGlob(g); err != nil {
			invalid(err.Error(), editFix)
		}
	}
	if mod.Lang == "" {
		invalid(`module has no "lang"`, editFix)
	}
	if err := CheckLockfileShape(mod.Lockfile); err != nil {
		invalid(err.Error(), editFix)
	}
	if err := CheckRuntimeShape(mod.Runtime); err != nil {
		invalid(err.Error(), editFix)
	}

	mode := ""
	switch {
	case mod.Profile == "":
		invalid(`module has no "profile"`, editFix)
	case !p.Has(mod.Profile):
		if mod.Lang != "" && !langHasProfile(p, mod.Lang) {
			vs = append(vs, noProfile(subj, mod.Lang, p))
		} else {
			vs = append(vs, Violation{
				Code: "bad-profile", Subject: subj,
				Message: fmt.Sprintf("profile %q does not exist (profiles for %q: %s)", mod.Profile, mod.Lang, strings.Join(profilesFor(p, mod.Lang), ", ")),
				Fix:     "set \"profile\" of module " + subj + " in " + ManifestPath + " to one of those",
			})
		}
	default:
		pl, pm, ok := SplitProfile(mod.Profile)
		switch {
		case !ok:
			vs = append(vs, Violation{
				Code: "bad-profile", Subject: subj,
				Message: fmt.Sprintf("profile %q must be named <lang>-strict or <lang>-ratchet", mod.Profile),
				Fix:     "this is a bug in the kit's profile catalog: report it to zenify-kit",
			})
		case mod.Lang != "" && pl != mod.Lang && !langHasProfile(p, mod.Lang):
			vs = append(vs, noProfile(subj, mod.Lang, p))
		case mod.Lang != "" && pl != mod.Lang:
			vs = append(vs, Violation{
				Code: "bad-profile", Subject: subj,
				Message: fmt.Sprintf("profile %q is for %s but module lang is %q", mod.Profile, pl, mod.Lang),
				Fix:     "set \"profile\" of module " + subj + " in " + ManifestPath + " to one of: " + strings.Join(profilesFor(p, mod.Lang), ", "),
			})
		default:
			mode = pm
		}
	}

	vs = append(vs, validateCommands(subj, mod, mode)...)
	vs = append(vs, validateExceptions(subj, mod, mode, now)...)
	return vs
}

// noProfile is the violation for a language the kit has no profile for.
func noProfile(subj, lang string, p Provider) Violation {
	return Violation{
		Code: "no-profile", Subject: subj,
		Message: fmt.Sprintf("language %q has no profile in this kit (known profiles: %s)", lang, strings.Join(catalog(p), ", ")),
		Fix:     fmt.Sprintf("add a %s profile to zenify-kit with a %s (internal/profiles); until it merges this language cannot be registered", lang, kitPR),
	}
}

func validateCommands(subj string, mod Module, mode string) []Violation {
	if len(mod.Commands) == 0 {
		if mode == ModeRatchet {
			return []Violation{{
				Code: "commands-missing", Subject: subj,
				Message: fmt.Sprintf("module %q uses ratchet profile %s but declares no command, so CI would run nothing for it", subj, mod.Profile),
				Fix:     `add at least one of ` + strings.Join(allowedCommands, ", ") + ` under "commands" of module ` + subj + " in " + ManifestPath + `, for example "commands": {"lint": "<your lint command>"}`,
			}}
		}
		return nil
	}
	if mode == ModeStrict {
		return []Violation{{
			Code: "commands-on-strict", Subject: subj,
			Message: fmt.Sprintf("module %q uses strict profile %s, which takes its commands from zenify-kit and cannot override them", subj, mod.Profile),
			Fix:     `delete "commands" from module ` + subj + " in " + ManifestPath,
		}}
	}
	var vs []Violation
	keys := make([]string, 0, len(mod.Commands))
	for k := range mod.Commands {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case !contains(allowedCommands, k):
			vs = append(vs, Violation{
				Code: "commands-invalid", Subject: subj,
				Message: fmt.Sprintf("command %q is not one of: %s", k, strings.Join(allowedCommands, ", ")),
				Fix:     `rename or delete it under "commands" of module ` + subj + " in " + ManifestPath,
			})
		case strings.TrimSpace(mod.Commands[k]) == "":
			vs = append(vs, Violation{
				Code: "commands-invalid", Subject: subj,
				Message: fmt.Sprintf("command %q is empty", k),
				Fix:     `give it a command or delete it under "commands" of module ` + subj + " in " + ManifestPath,
			})
		}
	}
	return vs
}

func validateExceptions(subj string, mod Module, mode string, now time.Time) []Violation {
	if len(mod.Exceptions) == 0 {
		return nil
	}
	if mode == ModeRatchet {
		return []Violation{{
			Code: "exceptions-on-ratchet", Subject: subj,
			Message: fmt.Sprintf("module %q uses ratchet profile %s: exceptions exist only for strict profiles", subj, mod.Profile),
			Fix:     `delete "exceptions" from module ` + subj + " in " + ManifestPath + ", or move it to the strict profile once its code passes",
		}}
	}
	today := now.UTC().Format("2006-01-02")
	horizon := now.UTC().AddDate(1, 0, 0).Format("2006-01-02")
	var vs []Violation
	for i, e := range mod.Exceptions {
		bad := func(msg string) {
			vs = append(vs, Violation{
				Code: "exception-invalid", Subject: subj,
				Message: fmt.Sprintf("exceptions[%d] %s", i, msg),
				Fix:     `give every exception a "rule", a "reason" and an "expires" date (YYYY-MM-DD) in module ` + subj + " of " + ManifestPath,
			})
		}
		switch {
		case strings.TrimSpace(e.Rule) == "":
			bad(`has no "rule"`)
		case strings.TrimSpace(e.Reason) == "":
			bad(fmt.Sprintf("(rule %s) has no \"reason\"", e.Rule))
		case e.Expires == "":
			bad(fmt.Sprintf("(rule %s) has no \"expires\"", e.Rule))
		default:
			if _, err := time.Parse("2006-01-02", e.Expires); err != nil {
				bad(fmt.Sprintf("(rule %s) has expires %q, want an ISO date YYYY-MM-DD", e.Rule, e.Expires))
			} else if e.Expires > horizon {
				bad(fmt.Sprintf("(rule %s) expires %s, more than 12 months from today (%s): an exception is a short deadline, not a permanent waiver", e.Rule, e.Expires, today))
			} else if e.Expires < today {
				vs = append(vs, Violation{
					Code: "exception-expired", Subject: subj,
					Message: fmt.Sprintf("exception for rule %s on module %q expired on %s (today is %s)", e.Rule, subj, e.Expires, today),
					Fix:     "fix the code the exception covered and delete the exception from " + ManifestPath + "; a longer deadline needs a reviewed change to the manifest",
				})
			}
		}
	}
	return vs
}

func checkFiles(m Manifest, p Provider, files []string, untracked, exempt, present map[string]bool, fixRepo string) []Violation {
	var vs []Violation
	var loose []looseFile
	var owned []string
	for _, f := range files {
		if exempt[f] || isAsset(f) {
			continue
		}
		if matchesAny(m.StaticAssets, f) {
			// Like an unknown extension, a scratch file that is not code must not
			// fail locally while CI (which never sees it) passes.
			if untracked[f] && languageOf(f) == "" && !StaticExt[extOf(f)] {
				continue
			}
			vs = append(vs, checkStatic(m, f)...)
			if StaticExt[extOf(f)] {
				// Claimed, so a suggested `module add` include never swallows it.
				owned = append(owned, f)
			}
			continue
		}
		lang := languageOf(f)
		if lang == "" {
			// nonCode exempts only what is not code: a glob must never switch
			// the one-module rule off for a .py or .ts file.
			if matchesAny(m.NonCode, f) {
				continue
			}
			if !untracked[f] {
				vs = append(vs, unknownExtension(f))
			}
			continue
		}
		// A module owns a file only in its own language: the language's gates
		// run per module, so a python module whose glob swallows a .ts file
		// would leave that file unchecked. A module with no lang is already
		// reported by validateModule and keeps owning, to avoid a second error
		// per file.
		var owners, foreign []string
		for _, mod := range m.Modules {
			if !matchesAny(mod.Include, f) {
				continue
			}
			if mod.Lang == "" || mod.Lang == lang {
				owners = append(owners, mod.Name)
			} else {
				foreign = append(foreign, mod.Name+" ("+mod.Lang+")")
			}
		}
		if len(owners) > 0 {
			owned = append(owned, f)
			if !langHasProfile(p, lang) {
				vs = append(vs, Violation{
					Code: "no-profile", Subject: f,
					Message: fmt.Sprintf("%s file has no profile in this kit, so no module can hold it", lang),
					Fix:     fmt.Sprintf("add a %s profile to zenify-kit with a %s (internal/profiles); until it merges this file cannot be merged", lang, kitPR),
				})
			}
		}
		switch {
		case len(owners) == 0 && len(foreign) > 0 && !langHasProfile(p, lang):
			// No module could hold it anyway: report the missing profile, as for an owned file.
			vs = append(vs, Violation{
				Code: "no-profile", Subject: f,
				Message: fmt.Sprintf("%s file has no profile in this kit, so no module can hold it", lang),
				Fix:     fmt.Sprintf("add a %s profile to zenify-kit with a %s (internal/profiles); until it merges this file cannot be merged", lang, kitPR),
			})
		case len(owners) == 0:
			sort.Strings(foreign)
			loose = append(loose, looseFile{path: f, lang: lang, foreign: foreign})
		case len(owners)+len(foreign) > 1:
			// A module of another language matching an owned file is still an overlap.
			all := append(append([]string(nil), owners...), foreignNames(foreign)...)
			sort.Strings(all)
			vs = append(vs, Violation{
				Code: "overlap", Subject: f,
				Message: "matches more than one module: " + strings.Join(all, ", "),
				Fix:     `narrow "include" of one of those modules in ` + ManifestPath + " so exactly one module matches the file",
			})
		}
	}
	return append(vs, unregistered(loose, owned, m, p, present, fixRepo)...)
}

// checkStatic classifies a file matched by staticAssets: it must be a web
// file and must not also sit in a module, so it has exactly one class.
func checkStatic(m Manifest, f string) []Violation {
	if !StaticExt[extOf(f)] {
		return []Violation{{
			Code: "static-not-static", Subject: f,
			Message: "matched by staticAssets but is not a web file (.js .mjs .cjs .css .html .htm), so it still needs a module",
			Fix:     `narrow "staticAssets" in ` + ManifestPath + " so it no longer matches this file, then register the file with `zenify module add`",
		}}
	}
	var owners []string
	for _, mod := range m.Modules {
		if matchesAny(mod.Include, f) {
			owners = append(owners, mod.Name)
		}
	}
	if len(owners) == 0 {
		return nil
	}
	sort.Strings(owners)
	return []Violation{{
		Code: "overlap", Subject: f,
		Message: "matches both staticAssets and module " + strings.Join(owners, ", "),
		Fix:     `remove it from "staticAssets" or from the module "include" in ` + ManifestPath + " so exactly one class holds the file",
	}}
}

// foreignNames strips the " (lang)" suffix checkFiles adds for messages.
func foreignNames(foreign []string) []string {
	out := make([]string, len(foreign))
	for i, f := range foreign {
		out[i], _, _ = strings.Cut(f, " (")
	}
	return out
}

func unknownExtension(f string) Violation {
	ext := path.Ext(path.Base(f)) // as spelled: matching is case-sensitive
	glob, what := "**/*"+escapeGlob(ext), fmt.Sprintf("extension %q", ext)
	if ext == "" {
		glob, what = "**/"+escapeGlob(path.Base(f)), "no extension"
	}
	return Violation{
		Code: "unknown-extension", Subject: f,
		Message: fmt.Sprintf("file with %s is not code, not a built-in asset and not matched by nonCode", what),
		Fix: fmt.Sprintf("if it is not code, add %q to \"nonCode\" in %s; if it is code, add the extension to the kit's language table (internal/modules/classify.go) with a %s",
			glob, ManifestPath, kitPR),
	}
}

// looseFile is a code file that no module of its language owns. foreign names
// the modules of another language whose include still matches it.
type looseFile struct {
	path, lang string
	foreign    []string
}

// maxExactIncludes caps how many file paths a suggested command lists when it
// has to fall back to one include per file.
const maxExactIncludes = 10

// unregistered builds one violation per loose file, each carrying a runnable
// `zenify module add` for the directory and language it sits in. A directory
// holding several languages gets one module per language, narrowed by
// extension so the modules do not overlap. A suggestion is never allowed to
// match a file another module already owns: it is narrowed by extension, then
// by exact path, then given up on in favour of a prose fix. The suggestion is
// worked out once per (directory, language) and its name reserved, so two
// fixes from one run never name the same module.
func unregistered(loose []looseFile, owned []string, m Manifest, p Provider, present map[string]bool, fixRepo string) []Violation {
	langs := map[string]map[string]bool{}   // top dir to languages
	exts := map[[2]string]map[string]bool{} // (top dir, language) to extensions as spelled
	paths := map[[2]string][]string{}       // (top dir, language) to loose files
	for _, f := range loose {
		d := topDir(f.path)
		if langs[d] == nil {
			langs[d] = map[string]bool{}
		}
		langs[d][f.lang] = true
		key := [2]string{d, f.lang}
		if exts[key] == nil {
			exts[key] = map[string]bool{}
		}
		exts[key][path.Ext(path.Base(f.path))] = true
		paths[key] = append(paths[key], f.path)
	}
	// One fix covers a whole (directory, language) group, and its include can
	// reach files other than the one reported: every other-language module that
	// matches any file of the group has to be narrowed, not only the ones that
	// match the reported file. Root-level files get a fix each.
	groupKey := func(f looseFile) string {
		if topDir(f.path) == "." {
			return "file\x00" + f.path
		}
		return topDir(f.path) + "\x00" + f.lang
	}
	groupForeign := map[string]map[string]bool{}
	for _, f := range loose {
		k := groupKey(f)
		if groupForeign[k] == nil {
			groupForeign[k] = map[string]bool{}
		}
		for _, n := range f.foreign {
			groupForeign[k][n] = true
		}
	}
	ownedBy := map[string][]string{} // top dir to the files modules already own
	for _, f := range owned {
		d := topDir(f)
		ownedBy[d] = append(ownedBy[d], f)
	}
	taken := map[string]bool{}
	for _, mod := range m.Modules {
		taken[mod.Name] = true
	}

	fixes := map[string]string{}
	fixFor := func(f looseFile) string {
		dir, key := topDir(f.path), [2]string{topDir(f.path), f.lang}
		cacheKey := dir + "\x00" + f.lang
		if dir == "." {
			cacheKey = "file\x00" + f.path
		}
		if fix, ok := fixes[cacheKey]; ok {
			return fix
		}
		narrowed := func() []string {
			var out []string
			for _, e := range sortedKeys(exts[key]) {
				out = append(out, escapeGlob(dir)+"/**/*"+escapeGlob(e))
			}
			return out
		}
		overlaps := func(includes []string) bool {
			return dir != "." && overlapsOwned(includes, ownedBy[dir])
		}

		var includes []string
		name := sanitizeName(dir) + "-" + f.lang
		switch {
		case dir == ".":
			includes, name = []string{escapeGlob(f.path)}, sanitizeName(strings.TrimSuffix(path.Base(f.path), path.Ext(f.path)))
		case len(langs[dir]) == 1:
			includes, name = []string{escapeGlob(dir) + "/**"}, sanitizeName(dir)
			if overlaps(includes) {
				includes, name = narrowed(), sanitizeName(dir)+"-"+f.lang
			}
		default:
			includes = narrowed()
		}
		if overlaps(includes) {
			includes = nil
			if len(paths[key]) <= maxExactIncludes {
				for _, pth := range paths[key] {
					includes = append(includes, escapeGlob(pth))
				}
			}
		}
		for base, n := name, 2; taken[name]; n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		taken[name] = true

		profile := pickProfile(p, f.lang)
		var fix string
		switch {
		case includes == nil:
			fix = fmt.Sprintf("these files sit next to files of other modules, so no short include matches only them: register them with `zenify module add <name> --include '<path>' --lang %s --profile %s`, one --include per file or per narrower directory", f.lang, orStrict(profile, f.lang))
		case profile == "":
			fix = fmt.Sprintf("language %q has no profile yet: add one to zenify-kit with a %s (internal/profiles), then register the files with `zenify module add %s%s --lang %s --profile %s-strict`",
				f.lang, kitPR, name, includeFlags(includes), f.lang, f.lang)
		default:
			cmd := fmt.Sprintf("zenify module add %s%s --lang %s --profile %s", name, includeFlags(includes), f.lang, profile)
			if lock := guessLockfile(f.lang, dir, present); lock != "" {
				cmd += " --lockfile " + shellArg(lock)
			}
			fix = withRepo(cmd, fixRepo)
		}
		fixes[cacheKey] = fix
		return fix
	}

	var vs []Violation
	for _, f := range loose {
		narrow := ""
		if mods := sortedKeys(groupForeign[groupKey(f)]); len(mods) > 0 {
			narrow = `narrow "include" of ` + strings.Join(mods, ", ") + " in " + ManifestPath + " so they no longer match the " + f.lang + " files, then register them: "
		}
		if len(f.foreign) > 0 {
			vs = append(vs, Violation{
				Code: "wrong-language", Subject: f.path,
				Message: fmt.Sprintf("%s file is matched only by module(s) of another language: %s, so the %s gates never run on it", f.lang, strings.Join(f.foreign, ", "), f.lang),
				Fix:     narrow + fixFor(f),
			})
			continue
		}
		vs = append(vs, Violation{
			Code: "unregistered", Subject: f.path,
			Message: fmt.Sprintf("%s file belongs to no module", f.lang),
			Fix:     narrow + fixFor(f),
		})
	}
	return vs
}

func orStrict(profile, lang string) string {
	if profile != "" {
		return profile
	}
	return lang + "-strict"
}

// overlapsOwned reports whether any include glob matches a file that already
// belongs to a module.
func overlapsOwned(includes, owned []string) bool {
	for _, f := range owned {
		if matchesAny(includes, f) {
			return true
		}
	}
	return false
}

func includeFlags(includes []string) string {
	var b strings.Builder
	for _, i := range includes {
		b.WriteString(" --include " + shellQuote(i))
	}
	return b.String()
}

// shellQuote wraps s in single quotes for a POSIX shell, so a path with a
// space, a quote or $(...) is one literal argument. Fix commands are pasted
// and run as printed, so a repo file name must never become shell syntax.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9._/@+=:-]+$`)

// shellArg quotes s only when it has characters a shell would treat specially.
func shellArg(s string) string {
	if plainArg.MatchString(s) {
		return s
	}
	return shellQuote(s)
}

// withRepo makes a printed command act on the repo that was checked.
func withRepo(cmd, repo string) string {
	if repo == "" {
		return cmd
	}
	return cmd + " --repo " + shellQuote(repo)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// topDir is the first path segment of a file, or "." for a root-level file.
func topDir(f string) string {
	if i := strings.Index(f, "/"); i >= 0 {
		return f[:i]
	}
	return "."
}

var nonNameChars = regexp.MustCompile(`[^a-z0-9_-]+`)

func sanitizeName(s string) string {
	s = strings.Trim(nonNameChars.ReplaceAllString(strings.ToLower(s), "-"), "-_")
	if s == "" {
		return "module"
	}
	return s
}

// catalog is the profile names in a stable order: the Provider does not
// promise one, and a suggested profile or a message must not vary per run.
func catalog(p Provider) []string {
	out := append([]string(nil), p.Names()...)
	sort.Strings(out)
	return out
}

func pickProfile(p Provider, lang string) string {
	var first string
	for _, n := range catalog(p) {
		if n == lang+"-"+ModeStrict {
			return n
		}
		if first == "" && strings.HasPrefix(n, lang+"-") {
			first = n
		}
	}
	return first
}

func guessLockfile(lang, dir string, present map[string]bool) string {
	for _, base := range []string{dir, "."} {
		for _, name := range lockfileCandidates[lang] {
			cand := name
			if base != "." {
				cand = base + "/" + name
			}
			if present[cand] {
				return cand
			}
		}
	}
	return ""
}

func langHasProfile(p Provider, lang string) bool {
	return len(profilesFor(p, lang)) > 0
}

// profilesFor lists the profile names of one language; all names when the
// language is empty or has none, so a message never lists nothing.
func profilesFor(p Provider, lang string) []string {
	var out []string
	for _, n := range catalog(p) {
		if strings.HasPrefix(n, lang+"-") {
			out = append(out, n)
		}
	}
	if len(out) == 0 && lang != "" {
		return nil
	}
	if len(out) == 0 {
		return catalog(p)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func checkLockfile(i int, mod Module, present map[string]bool) []Violation {
	subj := subjectOf(i, mod)
	switch {
	case mod.Lockfile == "" && langNoLockfile[mod.Lang]:
		return nil
	case mod.Lockfile == "":
		return []Violation{{
			Code: "lockfile", Subject: subj,
			Message: fmt.Sprintf("module %q declares no lockfile", subj),
			Fix:     `set "lockfile" of module ` + subj + " in " + ManifestPath + " to the committed lockfile (for example " + strings.Join(lockfileCandidates[mod.Lang], " or ") + ")",
		}}
	case !present[mod.Lockfile]:
		return []Violation{{
			Code: "lockfile", Subject: subj,
			Message: fmt.Sprintf("lockfile %q of module %q is not a file in the repo", mod.Lockfile, subj),
			Fix:     "generate and commit " + mod.Lockfile + ", or correct \"lockfile\" of module " + subj + " in " + ManifestPath,
		}}
	}
	return nil
}

var docNames = []string{"AGENTS.md", "CLAUDE.md"}

// checkDocs enforces the AGENTS.md / CLAUDE.md rules. A module's directories
// are the static directories of its include globs. A ratchet module needs one
// of those files in the directory or the nearest parent; a strict module needs
// its own, directly in the directory. Every file relied on must stay small.
func checkDocs(repo string, m Manifest, present map[string]bool) []Violation {
	var vs []Violation
	sized := map[string]bool{}
	for i, mod := range m.Modules {
		subj := subjectOf(i, mod)
		_, mode, _ := SplitProfile(mod.Profile)
		dirs := map[string]bool{}
		for _, g := range mod.Include {
			if ValidateGlob(g) != nil {
				continue // reported by ValidateManifest
			}
			dirs[StaticDir(g)] = true
		}
		sortedDirs := make([]string, 0, len(dirs))
		for d := range dirs {
			sortedDirs = append(sortedDirs, d)
		}
		sort.Strings(sortedDirs)
		for _, dir := range sortedDirs {
			var docs []string
			if mode == ModeStrict {
				docs = docsIn(dir, present)
				if len(docs) == 0 {
					vs = append(vs, Violation{
						Code: "agents-own", Subject: subj,
						Message: fmt.Sprintf("strict module %q needs its own AGENTS.md or CLAUDE.md in %q (a parent's file does not count)", subj, dir),
						Fix:     "create " + joinDir(dir, "AGENTS.md") + " (at most 8 KiB): how to build, test and extend this module",
					})
				}
			} else {
				docs = nearestDocs(dir, present)
				if len(docs) == 0 {
					vs = append(vs, Violation{
						Code: "agents-missing", Subject: subj,
						Message: fmt.Sprintf("module %q has no AGENTS.md or CLAUDE.md in %q or any parent directory", subj, dir),
						Fix:     "create " + joinDir(dir, "AGENTS.md") + " (at most 8 KiB): how to build, test and extend this module",
					})
				}
			}
			for _, d := range docs {
				if sized[d] {
					continue
				}
				sized[d] = true
				vs = append(vs, docSize(repo, d)...)
			}
		}
	}
	return vs
}

func joinDir(dir, name string) string {
	if dir == "." {
		return name
	}
	return dir + "/" + name
}

func docsIn(dir string, present map[string]bool) []string {
	var out []string
	for _, n := range docNames {
		if f := joinDir(dir, n); present[f] {
			out = append(out, f)
		}
	}
	return out
}

func nearestDocs(dir string, present map[string]bool) []string {
	for {
		if docs := docsIn(dir, present); len(docs) > 0 {
			return docs
		}
		parent := path.Dir(dir)
		if dir == "." || parent == dir {
			return nil
		}
		dir = parent
	}
}

func docSize(repo, rel string) []Violation {
	info, err := os.Stat(filepath.Join(repo, filepath.FromSlash(rel)))
	if err != nil {
		return []Violation{{
			Code: "agents-size", Subject: rel,
			Message: "cannot read the file to check its size: " + err.Error(),
			Fix:     "make sure " + rel + " is a committed, readable file",
		}}
	}
	if info.Size() > MaxDocBytes {
		return []Violation{{
			Code: "agents-size", Subject: rel,
			Message: fmt.Sprintf("is %d bytes, the limit is %d (8 KiB)", info.Size(), MaxDocBytes),
			Fix:     "shorten " + rel + " to the commands and conventions an agent needs; move reference detail into files it links to",
		}}
	}
	return nil
}

// checkTamper renders every module and compares the files with the repo byte
// for byte: a generated config that was edited by hand, or deleted, fails.
func checkTamper(repo string, rendered []RenderedFile, tracked, untracked map[string]bool, fixRepo string) []Violation {
	render := withRepo("zenify modules render", fixRepo)
	var vs []Violation
	for _, f := range rendered {
		if !tracked[f.Path] {
			// Untracked or gitignored: CI will not see it, so for CI it is missing.
			fix := "git add -- " + shellArg(f.Path)
			if fixRepo != "" {
				fix = "git -C " + shellQuote(fixRepo) + " add -- " + shellArg(f.Path)
			}
			msg := fmt.Sprintf("generated by the profile of module %q but git does not track it yet", f.Module)
			if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(f.Path))); err != nil {
				msg = fmt.Sprintf("generated by the profile of module %q but missing from the repo", f.Module)
				fix = render
			} else if !untracked[f.Path] {
				msg += " (it is gitignored: remove it from .gitignore, then add it)"
			}
			vs = append(vs, Violation{Code: "render-missing", Subject: f.Path, Message: msg, Fix: fix})
			continue
		}
		full := filepath.Join(repo, filepath.FromSlash(f.Path))
		if li, lerr := os.Lstat(full); lerr == nil && li.Mode()&os.ModeSymlink != 0 {
			vs = append(vs, Violation{
				Code: "tampered", Subject: f.Path,
				Message: fmt.Sprintf("is a symlink, but the profile of module %q renders a regular file: CI may not have the target", f.Module),
				Fix:     "rm -- " + shellArg(full) + " && " + render,
			})
			continue
		}
		cur, err := os.ReadFile(full) //nolint:gosec // G304 -- path is validated by SafeRelPath and joined under the repo root
		switch {
		case errors.Is(err, os.ErrNotExist):
			vs = append(vs, Violation{
				Code: "render-missing", Subject: f.Path,
				Message: fmt.Sprintf("generated by the profile of module %q but missing from the repo", f.Module),
				Fix:     render,
			})
		case err != nil:
			vs = append(vs, Violation{
				Code: "render-error", Subject: f.Path,
				Message: "cannot read the generated file: " + err.Error(),
				Fix:     render,
			})
		case !bytes.Equal(cur, f.Content):
			vs = append(vs, Violation{
				Code: "tampered", Subject: f.Path,
				Message: fmt.Sprintf("differs from what the profile of module %q renders: it was edited by hand, or the manifest changed (or the kit's profile was upgraded) without re-rendering; change %s, never this file", f.Module, ManifestPath),
				Fix:     render,
			})
		}
	}
	return vs
}

func sortViolations(vs []Violation) {
	sort.SliceStable(vs, func(i, j int) bool {
		a, b := vs[i], vs[j]
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.Subject != b.Subject {
			return a.Subject < b.Subject
		}
		return a.Message < b.Message
	})
}

// Group is the violations that share one message and one fix, so a hundred
// files under one directory print as one block with one command.
type Group struct {
	Code     string
	Message  string
	Fix      string
	Subjects []string
}

// GroupViolations merges consecutive-order violations by (code, message, fix),
// keeping first-seen order.
func GroupViolations(vs []Violation) []Group {
	var out []Group
	index := map[[3]string]int{}
	for _, v := range vs {
		key := [3]string{v.Code, v.Message, v.Fix}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, Group{Code: v.Code, Message: v.Message, Fix: v.Fix})
		}
		out[i].Subjects = append(out[i].Subjects, v.Subject)
	}
	return out
}

// symlinkTargetTracked reports whether a symlink would resolve in a CI
// checkout. It follows the chain one hop at a time, lexically, so every link
// on the way must itself be tracked; an absolute target never counts (it
// points at this machine's checkout path), and neither does one that leaves
// the repo.
func symlinkTargetTracked(repo, link string, tracked map[string]bool) bool {
	rel, err := filepath.Rel(repo, link)
	if err != nil {
		return false
	}
	cur := filepath.ToSlash(rel)
	for hops := 0; hops < 40; hops++ {
		li, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(cur)))
		if err != nil || !tracked[cur] {
			return false
		}
		if li.Mode()&os.ModeSymlink == 0 {
			return true
		}
		dest, err := os.Readlink(filepath.Join(repo, filepath.FromSlash(cur)))
		if err != nil || filepath.IsAbs(dest) || hasInnerDotDot(filepath.ToSlash(dest)) {
			return false
		}
		cur = path.Join(path.Dir(cur), filepath.ToSlash(dest))
		if cur == ".." || strings.HasPrefix(cur, "../") {
			return false
		}
	}
	return false
}

// pruneDanglingSymlinks drops from tracked every lockfile and AGENTS.md or
// CLAUDE.md that is a symlink to something the repo does not track.
func pruneDanglingSymlinks(repo string, m Manifest, tracked map[string]bool) {
	relevant := map[string]bool{}
	for _, mod := range m.Modules {
		if mod.Lockfile != "" {
			relevant[mod.Lockfile] = true
		}
	}
	for f := range tracked {
		if relevant[f] || contains(docNames, path.Base(f)) {
			full := filepath.Join(repo, filepath.FromSlash(f))
			if li, err := os.Lstat(full); err == nil && li.Mode()&os.ModeSymlink != 0 && !symlinkTargetTracked(repo, full, tracked) {
				delete(tracked, f)
			}
		}
	}
}

// hasInnerDotDot reports a ".." after a real segment (a/../b): path.Join would
// fold it away, but on disk it needs a/ to exist. Leading "../" is fine.
func hasInnerDotDot(p string) bool {
	seenName := false
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "..":
			if seenName {
				return true
			}
		case "", ".":
		default:
			seenName = true
		}
	}
	return false
}
