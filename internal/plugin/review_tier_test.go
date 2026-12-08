package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runTier(t *testing.T, loc, shared, critical string) string {
	t.Helper()
	script := filepath.Join("assets", "znf", "skills", "review", "scripts", "select-tier")
	out, err := exec.Command("bash", script, loc, shared, critical).Output()
	if err != nil {
		t.Fatalf("select-tier %s %s %s: %v", loc, shared, critical, err)
	}
	return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
}

func TestSelectTier(t *testing.T) {
	cases := []struct {
		loc, shared, critical, want string
	}{
		{"50", "0", "0", "T1"},
		{"200", "0", "0", "T1"},
		{"350", "0", "0", "T2"},
		{"600", "0", "0", "T2"},
		{"900", "0", "0", "T2"},
		{"700", "0", "0", "T2"},
		{"150", "0", "0", "T1"},
		{"150", "1", "0", "T2"},
		{"50", "1", "0", "T2"},  // W3: shared floors at T2 (was forced T3)
		{"300", "1", "0", "T2"}, // shared + medium -> T2
		{"700", "1", "0", "T2"}, // shared + large -> T2: size never forces T3
		{"5000", "1", "1", "T3"},
		{"50", "0", "1", "T3"}, // critical forces T3 regardless of size
		{"700", "0", "1", "T3"},
	}
	for _, c := range cases {
		if got := runTier(t, c.loc, c.shared, c.critical); got != c.want {
			t.Errorf("select-tier(%s,%s,%s)=%s, want %s", c.loc, c.shared, c.critical, got, c.want)
		}
	}
}

// A size threshold no longer rescues a sensitive diff, so the caller's CRITICAL must survive step 1.
func TestReviewKeepsCallerCritical(t *testing.T) {
	skill := syncedAsset(t, "skills/review/SKILL.md")
	if !strings.Contains(skill, `[ "${CRITICAL:-}" = 1 ] || CRITICAL=$(`) {
		t.Error("review SKILL.md step 1 must keep a caller's CRITICAL=1 and derive it otherwise")
	}
	bundling := syncedAsset(t, "skills/review/references/bundling.md")
	if !strings.Contains(bundling, `"$CRITICAL_b"`) {
		t.Error("bundling.md must select each bundle's tier from its own CRITICAL_b")
	}
	if strings.Contains(skill, "\nCRITICAL=0 ") {
		t.Error("review SKILL.md must not reset CRITICAL to 0")
	}
}

// No caller sets CRITICAL, so step 1 derives it from the changed paths: exact directory or file-stem names only.
func TestReviewDerivesCriticalFromPaths(t *testing.T) {
	skill := syncedAsset(t, "skills/review/SKILL.md")
	m := regexp.MustCompile(`rg -qi '([^']+)' && echo 1 \|\| echo 0\)`).FindStringSubmatch(skill)
	if m == nil || !strings.Contains(skill, "--no-renames") || !strings.Contains(skill, `grep -vE '\.(md|json|lock|snap)$'`) {
		t.Fatal("review SKILL.md step 1 must derive CRITICAL from code paths (no renames, docs excluded) with an rg -qi pattern")
	}
	re := regexp.MustCompile("(?i)" + m[1])
	for _, p := range []string{
		"migration/20261101-add-index.js", "apps/auth/src/auth.service.ts", "app/services/iam/role.js",
		"src/modules/permissions/permissions.service.ts", "app/migrations/001.js", "src/Tenant/x.go",
		"app/middleware/permission.js", "src/modules/mcp/oauth/token.ts", "apps/auth/src/security/jwt.ts",
		"alembic/versions/a28e7c1d4f90_add_col.py", "svc_qa/alembic/versions/abc.py", "alembic/env.py",
	} {
		if !re.MatchString(p) {
			t.Errorf("%s must be a sensitive area", p)
		}
	}
	for _, p := range []string{
		"src/routes/_auth/settings/index.tsx", "app/services/campaign/authorizeCampaignDelete.js",
		"src/models/oauth-client.model.ts", "scripts/clone-tenant/lib/run.js", "src/author/list.tsx",
		"src/auth.mock/widget.ts", "src/tenant.assets/icon.svg",
	} {
		if re.MatchString(p) {
			t.Errorf("%s must not be a sensitive area", p)
		}
	}
}

const lumiRiskPaths = `{
  "auth": ["app/core/security.py", "app/main.py"],
  "billing": [],
  "migration": ["alembic/versions/**", "scripts/backfill_*", "svc_vector/app/scripts/migrate_*"],
  "schema": ["app/models/**", "svc_comment_review/app/models.py", "web/[id]/**"],
  "extra": ["after/bracket.py"]
}`

func runRiskPaths(t *testing.T, riskJSON string, paths ...string) string {
	t.Helper()
	dir, base := gitInit(t)
	if riskJSON != "" {
		if err := os.MkdirAll(filepath.Join(dir, ".github"), 0o750); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, ".github/risk-paths.json", riskJSON)
		gitCommitAll(t, dir)
		base = strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	}
	script, err := filepath.Abs(filepath.Join("assets", "znf", "skills", "review", "scripts", "risk-paths-match"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script, base}, paths...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("risk-paths-match: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// The repo's own `.github/risk-paths.json` (lumi-agent's shape) forces CRITICAL for its risky paths.
func TestRiskPathsMatch(t *testing.T) {
	for _, p := range []string{
		"alembic/versions/abc.py", "app/models/user.py", "app/models/sub/y.py", "app/main.py",
		"scripts/backfill_botfood.py", "svc_comment_review/app/models.py",
		"web/[id]/page.py", "after/bracket.py", // a `]` inside a glob must not drop later globs
	} {
		if got := runRiskPaths(t, lumiRiskPaths, p); got != "1" {
			t.Errorf("%s: got %s, want 1", p, got)
		}
	}
	for _, p := range []string{
		"svc_comment_review/app/x.py", "app/services/srv_chat/x.py", "app/main_other.py", "app/models.py",
		"scripts/other.py", "xalembic/versions/a.py",
	} {
		if got := runRiskPaths(t, lumiRiskPaths, p); got != "0" {
			t.Errorf("%s: got %s, want 0", p, got)
		}
	}
}

// No file at BASE, or a broken one, never forces CRITICAL (the built-in regex stays the floor).
func TestRiskPathsMatchAbsentOrMalformedIsZero(t *testing.T) {
	if got := runRiskPaths(t, "", "alembic/versions/abc.py"); got != "0" {
		t.Errorf("no risk-paths.json: got %s, want 0", got)
	}
	if got := runRiskPaths(t, "{not json", "alembic/versions/abc.py"); got != "0" {
		t.Errorf("malformed risk-paths.json: got %s, want 0", got)
	}
}

// Step 1 of review must call the matcher after the built-in regex, and only when CRITICAL is still 0.
func TestReviewStep1ReadsRiskPaths(t *testing.T) {
	skill := syncedAsset(t, "skills/review/SKILL.md")
	assertContainsAll(t, "review/SKILL.md", skill, []string{
		`[ "$CRITICAL" = 1 ] || CRITICAL=$(bash`, "scripts/risk-paths-match", ".github/risk-paths.json",
	})
}

// Python SQL must route to sql-data-safety, which must say it covers SQLAlchemy.
func TestSQLRoutingCoversSQLAlchemy(t *testing.T) {
	assertContainsAll(t, "skill-routing.md", syncedAsset(t, "skills/_shared/skill-routing.md"),
		[]string{"sqlalchemy", "session.execute(", "op.execute(", "znf:sql-data-safety"})
	assertContainsAll(t, "sql-data-safety/SKILL.md", syncedAsset(t, "skills/sql-data-safety/SKILL.md"),
		[]string{"SQLAlchemy", "session.execute()"})
}
