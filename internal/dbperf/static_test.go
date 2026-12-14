package dbperf

import "testing"

func mk(text string) []AddedLine { return []AddedLine{{File: "f.js", Line: 1, Text: text}} }

func hasSignal(r Result, sig string, tier Tier) bool {
	for _, f := range r.Findings {
		if f.Signal == sig && f.Tier == tier {
			return true
		}
	}
	return false
}

func TestUnboundedListIsBlocking(t *testing.T) {
	r := ScanStatic(mk("Model.find({s:1}).sort({t:-1})"), Defaults())
	if r.SitesScanned != 1 {
		t.Fatalf("want 1 site, got %d", r.SitesScanned)
	}
	if !hasSignal(r, "unbounded-list", Blocking) {
		t.Fatalf("want unbounded-list BLOCKING: %+v", r.Findings)
	}
}

func TestSkipDeepIsBlocking(t *testing.T) {
	r := ScanStatic(mk("q.find(x).skip(5000).limit(20)"), Defaults())
	if !hasSignal(r, "skip-deep", Blocking) {
		t.Fatalf("want skip-deep BLOCKING: %+v", r.Findings)
	}
}

func TestSmallSkipNotFlagged(t *testing.T) {
	r := ScanStatic(mk("q.find(x).skip(20).limit(20)"), Defaults())
	if hasSignal(r, "skip-deep", Blocking) {
		t.Fatal("skip(20) must not be flagged")
	}
}

func TestRegexAndInAndNegationAreAdvisory(t *testing.T) {
	r := ScanStatic(mk("c.find({name:{$regex:'foo',$options:'i'},k:{$nin:[1,2]}})"), Defaults())
	if !hasSignal(r, "regex-unanchored", Advisory) || !hasSignal(r, "negation", Advisory) {
		t.Fatalf("want regex + negation ADVISORY: %+v", r.Findings)
	}
}

func TestSortWithLimitNotUnbounded(t *testing.T) {} // documents that .limit() suppresses unbounded-list; see TestSortWithLimitSuppressesUnbounded for the real assertion
func TestSortWithLimitSuppressesUnbounded(t *testing.T) {
	r := ScanStatic(mk("Model.find({s:1}).sort({t:-1}).limit(50)"), Defaults())
	if hasSignal(r, "unbounded-list", Blocking) {
		t.Fatal(".limit() present must suppress unbounded-list")
	}
}

func TestBareFindFlagsMissingProjection(t *testing.T) {
	r := ScanStatic(mk("c.find({s:1})"), Defaults())
	if !hasSignal(r, "missing-projection", Advisory) {
		t.Fatalf("want missing-projection ADVISORY on bare find: %+v", r.Findings)
	}
}

func TestFindWithProjectionNotMissingProjection(t *testing.T) {
	// find(filter, projection) has a projection arg; [^{}] must stop at the
	// filter's close brace so the chained .sort brace pair is not matched.
	r := ScanStatic(mk("c.find({s:1},{name:1}).sort({t:-1})"), Defaults())
	if hasSignal(r, "missing-projection", Advisory) {
		t.Fatalf("find with projection must not flag missing-projection: %+v", r.Findings)
	}
}

func TestUnscannedFilesListsNonJSStacksOnce(t *testing.T) {
	added := []AddedLine{
		{File: "app/a.py", Line: 1, Text: "x = 1"},
		{File: "app/a.py", Line: 2, Text: "y = 2"},
		{File: "web/b.js", Line: 1, Text: "const z = 1"},
		{File: "svc/C.JAVA", Line: 1, Text: "int x;"},
	}
	got := UnscannedFiles(added)
	want := []string{"app/a.py", "svc/C.JAVA"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("UnscannedFiles = %v, want %v", got, want)
	}
}

func TestUnscannedFilesNeverNil(t *testing.T) {
	if got := UnscannedFiles(nil); got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", got)
	}
}

// Python `str.find(` is not a query; a SQLAlchemy call is a site but fires no Mongo signal.
func TestPythonStrFindIsNotASite(t *testing.T) {
	added := []AddedLine{
		{File: "svc_comment_review/app/x.py", Line: 1, Text: `i = "abc".find("b")`},
		{File: "app/repo.py", Line: 2, Text: "rows = session.query(Item.owner_id).distinct()"},
		{File: "app/repo.py", Line: 3, Text: "q = db.query(Item).sort(1)"},
	}
	r := ScanStatic(added, Defaults())
	if r.SitesScanned != 2 || len(r.Findings) != 0 {
		t.Fatalf("want 2 SQLAlchemy sites, no findings: %+v", r)
	}
	if got := UnscannedFiles(added); len(got) != 1 || got[0] != "svc_comment_review/app/x.py" {
		t.Fatalf("UnscannedFiles = %v, want only the file with no site", got)
	}
}
