package trackstats

import "strings"

// DailyPlanItem is one planned id with its progress. Status is todo, running, done or cancelled.
type DailyPlanItem struct {
	ID     string `json:"id"`
	Repo   string `json:"repo"`
	Est    string `json:"est"`
	Title  string `json:"title"`
	Status string `json:"status"`
	URL    string `json:"url"`
	Code   string `json:"code"`
}

// DailyPlan is today's plan: EstMin sums the scale bounds of the estimated items, WallMin the
// wall minutes of the track items attached to the plan.
type DailyPlan struct {
	Items   []DailyPlanItem `json:"items"`
	EstMin  int             `json:"estMin"`
	WallMin int             `json:"wallMin"`
}

// todayPlanIDs returns the ids of the latest `plan` row dated today, nil when there is none.
func todayPlanIDs(logEv []Event, today string) []string {
	var ids []string
	for _, e := range logEv {
		if e.Type == "plan" && e.ID == today {
			ids = e.F
		}
	}
	return ids
}

// planPRIDs returns the PR URLs in today's plan, so mergedToday can ask about them.
func planPRIDs(logEv []Event, today string) []string {
	var out []string
	for _, id := range todayPlanIDs(logEv, today) {
		if isPRURL(id) {
			out = append(out, id)
		}
	}
	return out
}

func isPRURL(u string) bool { return strings.HasPrefix(u, "http") && strings.Contains(u, "/pull/") }

// planPRURLs returns the PR URLs of a computed plan.
func planPRURLs(p *DailyPlan) []string {
	var out []string
	if p == nil {
		return out
	}
	for _, it := range p.Items {
		if isPRURL(it.URL) {
			out = append(out, it.URL)
		}
	}
	return out
}

func planStatus(trackStatus string) string {
	switch trackStatus {
	case "running", "stale":
		return "running"
	case "done", "pushed":
		return "done"
	case "cancelled", "rollback":
		return "cancelled"
	}
	return "todo"
}

// computeDailyPlan builds today's plan from the latest plan row, or returns nil. items are the
// computed track items; brief is the kitchen title of a track item.
func computeDailyPlan(in Input, logEv []Event, items []Item, works map[string]*work, backlog []BacklogItem, mergedCache map[string]string, scale Scale, brief func(Item, bool) string) *DailyPlan {
	ids := todayPlanIDs(logEv, in.Today)
	if ids == nil {
		return nil
	}
	itemOf := map[string]Item{}
	// The first item started from a ref wins, unless it ended and a later one took the ref
	// again (an open GitHub/Plane item can be re-taken): then the later run wins.
	from := map[string]Item{}
	runs := map[string][]Item{} // every item started from a ref: their wall time all counts
	for _, it := range items {
		itemOf[it.ID] = it
		if f := works[it.ID].from; f != "" {
			runs[f] = append(runs[f], it)
			if prev, ok := from[f]; !ok || (prev.Status != "running" && prev.Status != "stale") {
				from[f] = it
			}
		}
	}
	type brow struct{ repo, est, title, url string }
	refURL := func(ref string) string {
		if strings.HasPrefix(ref, "http") {
			return ref
		}
		return ""
	}
	rows := map[string]brow{}
	for _, e := range logEv {
		if e.Type == "backlog" {
			rows[e.ID] = brow{e.F[0], e.F[1], e.F[3], refURL(e.F[2])}
		}
	}
	// The backlog lists one row per SDD ledger; a plan may still hold one finding's
	// path:line id, so each finding keeps its own lookup row.
	for _, f := range in.SDD {
		rows[f.ID] = brow{f.Repo, "-", f.Title, ""}
	}
	for _, b := range backlog {
		for _, k := range []string{b.ID, b.Ref} {
			if _, ok := rows[k]; !ok && k != "" && k != "-" {
				rows[k] = brow{b.Repo, b.Est, b.Title, refURL(b.Ref)}
			}
		}
	}
	bound := map[string]int{"S": scale.S, "M": scale.M, "L": scale.L}
	plan := &DailyPlan{Items: []DailyPlanItem{}}
	// Wall time and estimate are deduplicated apart: counting an earlier run's wall time
	// under a re-taken ref must not mark that run's own plan row as estimated.
	wallCounted, estCounted := map[string]bool{}, map[string]bool{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		pi := DailyPlanItem{ID: id, Code: Code(id), Repo: "-", Est: "-", Title: id, Status: "todo"}
		if strings.HasPrefix(id, "http") {
			pi.URL = id
		}
		tr, tracked := itemOf[id]
		viaFrom := false
		if !tracked {
			tr, tracked = from[id]
			viaFrom = tracked
		}
		if r, ok := rows[id]; ok {
			pi.Repo, pi.Est, pi.Title = r.repo, r.est, r.title
			if pi.URL == "" {
				pi.URL = r.url
			}
		} else if t := in.PRTitles[id]; t != "" && !strings.HasPrefix(t, titleFailedPrefix) {
			pi.Title = t
		}
		if tracked {
			pi.Repo, pi.Status = tr.Repo, planStatus(tr.Status)
			if _, real := bound[tr.Est]; real {
				pi.Est = tr.Est
			}
			pi.Title = brief(tr, false)
			if !estCounted[tr.ID] {
				estCounted[tr.ID] = true
				plan.EstMin += bound[pi.Est]
			}
			wallRuns := []Item{tr}
			if viaFrom {
				wallRuns = runs[id]
			}
			for _, r := range wallRuns {
				if !wallCounted[r.ID] {
					wallCounted[r.ID] = true
					plan.WallMin += r.WallMin
				}
			}
		} else {
			if at, ok := mergedCache[id]; ok && isPRURL(id) && at != ClosedUnmerged {
				pi.Status = "done"
			}
			plan.EstMin += bound[pi.Est]
		}
		plan.Items = append(plan.Items, pi)
	}
	return plan
}
