// Package analyze inspects a spec + plan pair mechanically: requirement
// coverage (FR -> plan task via _Requirements:), leftover clarification
// markers, and Brief structural shape. Pure and deterministic; all I/O
// lives in the cli wrapper. Every scan key is a kit convention (FR-, SC-,
// _Requirements:, [NEEDS CLARIFICATION, ## Brief), never a project-language
// label — the package stays project-agnostic.
package analyze

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type Severity string

const (
	Critical Severity = "CRITICAL"
	High     Severity = "HIGH"
)

// Marker is one leftover [NEEDS CLARIFICATION ...] occurrence.
type Marker struct {
	File string `json:"file"` // "spec" or "plan"
	Line int    `json:"line"` // 1-indexed
	Text string `json:"text"`
}

// Finding is one mechanical defect.
type Finding struct {
	Severity Severity `json:"severity"`
	Kind     string   `json:"kind"` // orphan-fr | orphan-task | dangling-ref | marker | missing-blast-radius | missing-db-guarantee | missing-rollback
	ID       string   `json:"id,omitempty"`
	Location string   `json:"location,omitempty"`
	Message  string   `json:"message"`
}

// Result is the full mechanical analysis. MEDIUM findings are NOT produced
// here — they come from the judgment layer (the skill).
type Result struct {
	SpecFRs        []string            `json:"spec_frs"`
	PlanRefs       []string            `json:"plan_refs"`
	Coverage       map[string][]string `json:"coverage"`
	Findings       []Finding           `json:"findings"`
	BriefFound     bool                `json:"brief_found"`
	BriefFields    int                 `json:"brief_fields"`
	Markers        []Marker            `json:"markers"`
	SeverityCounts map[string]int      `json:"severity_counts"`
}

var (
	frRe          = regexp.MustCompile(`\bFR-\d+(?:\.\d+)*`)
	scRe          = regexp.MustCompile(`\bSC-\d+(?:\.\d+)*`)
	taskRe        = regexp.MustCompile(`^###\s+Task\b`)
	numberedRe    = regexp.MustCompile(`^\s*\d+\.\s`)
	briefRe       = regexp.MustCompile(`(?i)^##\s+brief\b`)
	nextSectionRe = regexp.MustCompile(`^#{1,2}\s`)
	// A _Requirements: line as writing-plans authors it is a markdown bullet with the
	// tag wrapped in backticks — `- ` + "`_Requirements: FR-N_`". Tolerate an optional
	// leading list marker and any backtick/emphasis run before the literal tag, so a
	// template-compliant plan is detected (a bare line-start tag still matches too).
	reqLineRe   = regexp.MustCompile("^\\s*(?:[-*+]\\s+)?[`*]*_Requirements:")
	markerToken = "[NEEDS CLARIFICATION" //nolint:gosec // G101 -- a spec marker string the scanner looks for, not a credential

	// A _Skills: line (writing-plans FR-3.2, 2026-09-20) sits under _Requirements: in the same
	// bullet+backtick form. Group 1 is the value: `none`, or a comma-separated skill list. It
	// stops at the closing emphasis `_` or backtick, so prose after the tag (`- `_Skills: x_` —
	// why`) never leaks into the last skill name; skill names themselves carry no `_`.
	skillsLineRe = regexp.MustCompile("^\\s*(?:[-*+]\\s+)?[`*]*_Skills:\\s*([^`_]*)")
	// A routed skill is a plugin skill (znf:<x>), a repo conventions skill (<x>-conventions), or a repo skill
	// that the repo's CLAUDE.md routing table maps (repo:<name>).
	skillNameRe = regexp.MustCompile(`^(?:znf:[a-z0-9-]+|repo:[a-z0-9-]+|[a-z0-9-]+-conventions)$`)

	// Risk-metadata tags (M6c1): line-start markers inside ## Brief, same tolerance as
	// reqLineRe — an optional list marker and any backtick/emphasis run before the literal
	// tag. Capture group 1 is the value (may carry a trailing wrapper to trim).
	blastTagRe    = regexp.MustCompile("^\\s*(?:[-*+]\\s+)?[`*]*_Blast-radius:\\s*(.*)$")
	dbTagRe       = regexp.MustCompile("^\\s*(?:[-*+]\\s+)?[`*]*_DB:\\s*(.*)$")
	rollbackTagRe = regexp.MustCompile("^\\s*(?:[-*+]\\s+)?[`*]*_Rollback:\\s*(.*)$")
)

// tagValue strips a risk-metadata tag value of trailing backtick/emphasis wrappers and
// surrounding space; "" means the tag carried no content (treated as absent).
func tagValue(s string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), "`*"))
}

// topLevel strips a sub-part: FR-1.2 -> FR-1, SC-3 -> SC-3.
func topLevel(id string) string {
	if i := strings.Index(id, "."); i >= 0 {
		return id[:i]
	}
	return id
}

// Analyze is AnalyzeWith without repo skills.
func Analyze(specText, planText string) Result { return AnalyzeWith(specText, planText, nil) }

// AnalyzeWith also accepts each name in repoSkills (see RepoSkills) as a routed skill.
func AnalyzeWith(specText, planText string, repoSkills []string) Result {
	r := Result{
		Coverage:       map[string][]string{},
		SeverityCounts: map[string]int{},
	}

	// --- spec FR set (top-level) ---
	frSet := map[string]bool{}
	for _, m := range frRe.FindAllString(specText, -1) {
		frSet[topLevel(m)] = true
	}
	for id := range frSet {
		r.SpecFRs = append(r.SpecFRs, id)
	}
	sort.Strings(r.SpecFRs)

	// --- plan: task blocks + _Requirements: refs ---
	refSet := map[string]bool{} // top-level FR/SC cited in plan
	planLines := strings.Split(planText, "\n")
	type block struct {
		title     string
		hasReqs   bool
		refs      []string
		hasSkills bool
		skills    []string
	}
	var blocks []block
	cur := -1
	for _, ln := range planLines {
		if taskRe.MatchString(ln) {
			blocks = append(blocks, block{title: strings.TrimSpace(ln)})
			cur = len(blocks) - 1
			continue
		}
		if reqLineRe.MatchString(ln) {
			ids := append(frRe.FindAllString(ln, -1), scRe.FindAllString(ln, -1)...)
			for _, id := range ids {
				tl := topLevel(id)
				refSet[tl] = true
				if cur >= 0 {
					blocks[cur].refs = append(blocks[cur].refs, tl)
				}
			}
			if cur >= 0 {
				blocks[cur].hasReqs = true
			}
		}
		if m := skillsLineRe.FindStringSubmatch(ln); m != nil && cur >= 0 {
			for _, s := range strings.Split(tagValue(m[1]), ",") {
				if s = strings.TrimSpace(s); s != "" {
					blocks[cur].skills = append(blocks[cur].skills, s)
				}
			}
			// An empty tag (`_Skills: _`) declares nothing: it stays missing-skills.
			blocks[cur].hasSkills = len(blocks[cur].skills) > 0
		}
	}
	for id := range refSet {
		r.PlanRefs = append(r.PlanRefs, id)
	}
	sort.Strings(r.PlanRefs)

	// --- coverage: FR -> tasks citing it ---
	for _, b := range blocks {
		for _, ref := range b.refs {
			if strings.HasPrefix(ref, "FR-") {
				r.Coverage[ref] = append(r.Coverage[ref], b.title)
			}
		}
	}

	// --- orphan FR (CRITICAL): spec FR not cited anywhere in plan ---
	for _, id := range r.SpecFRs {
		if !refSet[id] {
			r.add(Finding{Severity: Critical, Kind: "orphan-fr", ID: id,
				Message: "FR has no implementing task (orphan)"})
		}
	}
	// --- orphan task (HIGH): task block with no _Requirements: line ---
	for _, b := range blocks {
		if !b.hasReqs {
			r.add(Finding{Severity: High, Kind: "orphan-task", Location: b.title,
				Message: "task declares no _Requirements:"})
		}
	}
	// --- skills routing (HIGH): every task names its skills, and each name resolves ---
	for _, b := range blocks {
		if !b.hasSkills {
			r.add(Finding{Severity: High, Kind: "missing-skills", Location: b.title,
				Message: "task declares no _Skills: (use `none` when no skill applies)"})
			continue
		}
		for _, s := range b.skills {
			if s == "none" || skillNameRe.MatchString(s) || slices.Contains(repoSkills, s) {
				continue
			}
			r.add(Finding{Severity: High, Kind: "unknown-skill", ID: s, Location: b.title,
				Message: "skill name is neither none, znf:<skill>, <repo>-conventions nor repo:<skill>"})
		}
	}
	// --- dangling ref (HIGH): plan cites an FR the spec never declares ---
	for _, id := range r.PlanRefs {
		if strings.HasPrefix(id, "FR-") && !frSet[id] {
			r.add(Finding{Severity: High, Kind: "dangling-ref", ID: id,
				Message: "plan cites an FR not declared in the spec"})
		}
	}

	// --- markers ---
	scanMarkers := func(text, file string) {
		for i, ln := range strings.Split(text, "\n") {
			if strings.Contains(ln, markerToken) {
				m := Marker{File: file, Line: i + 1, Text: strings.TrimSpace(ln)}
				r.Markers = append(r.Markers, m)
				r.add(Finding{Severity: High, Kind: "marker", Location: file + ":" + strconv.Itoa(i+1),
					Message: "unresolved clarification marker"})
			}
		}
	}
	scanMarkers(specText, "spec")
	scanMarkers(planText, "plan")

	// --- structural Brief + risk-metadata tags (M6c1) ---
	specLines := strings.Split(specText, "\n")
	for i, ln := range specLines {
		if briefRe.MatchString(ln) {
			r.BriefFound = true
			var haveBlast, haveDB, haveRollback bool
			for _, bl := range specLines[i+1:] {
				if nextSectionRe.MatchString(bl) {
					break
				}
				if numberedRe.MatchString(bl) {
					r.BriefFields++
				}
				if m := blastTagRe.FindStringSubmatch(bl); m != nil && tagValue(m[1]) != "" {
					haveBlast = true
				}
				if m := dbTagRe.FindStringSubmatch(bl); m != nil && tagValue(m[1]) != "" {
					haveDB = true
				}
				if m := rollbackTagRe.FindStringSubmatch(bl); m != nil && tagValue(m[1]) != "" {
					haveRollback = true
				}
			}
			if !haveBlast {
				r.add(Finding{Severity: High, Kind: "missing-blast-radius", Location: "spec:Brief",
					Message: "Brief has no non-empty _Blast-radius: tag"})
			}
			if !haveDB {
				r.add(Finding{Severity: High, Kind: "missing-db-guarantee", Location: "spec:Brief",
					Message: "Brief has no non-empty _DB: tag (write N/A when no DB is touched)"})
			}
			if !haveRollback {
				r.add(Finding{Severity: High, Kind: "missing-rollback", Location: "spec:Brief",
					Message: "Brief has no non-empty _Rollback: tag"})
			}
			break
		}
	}

	return r
}

func (r *Result) add(f Finding) {
	r.Findings = append(r.Findings, f)
	r.SeverityCounts[string(f.Severity)]++
}
