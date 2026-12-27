// internal/e2e/harness_test.go
package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteHarness_MaterializesFixtures(t *testing.T) {
	dir := t.TempDir()
	if err := WriteHarness(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"fixtures.ts", "playwright.config.ts", "package.json", "auth.setup.ts"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s must exist: %v", f, err)
		}
	}
}

func TestHarness_AuthSetupAssertsLeftLogin(t *testing.T) {
	dir := t.TempDir()
	if err := WriteHarness(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "auth.setup.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "not.toHaveURL") {
		t.Fatal("auth.setup.ts must assert it left /login")
	}
}

// A failed login leaves error-context.md (an aria snapshot that prints input values)
// and, with tracing on, a trace that records fill() text: neither may carry the password.
func TestHarness_LoginFailureLeaksNoPassword(t *testing.T) {
	dir := t.TempDir()
	if err := WriteHarness(dir); err != nil {
		t.Fatal(err)
	}
	setup, _ := os.ReadFile(filepath.Join(dir, "auth.setup.ts"))
	src := string(setup)
	// The snapshot is taken when the browser context closes, also after a timeout:
	// the page fixture's teardown (after use) empties the field before that close.
	use, clear, body := strings.Index(src, "await use(page);"), strings.Index(src, "set.call(el, '')"), strings.Index(src, "setup('authenticate'")
	if !strings.Contains(src, "base.extend(") || use < 0 || clear < use || clear > body {
		t.Error("auth.setup.ts must empty the password in the page fixture teardown")
	}
	// A failed fill() prints the value it was filling (measured on 1.64.1).
	if !strings.Contains(src, "(value withheld)") {
		t.Error("auth.setup.ts must rethrow a failed password fill without its value")
	}
	// process.env set in a test file reaches the journey workers too (measured on 1.64.1).
	if strings.Contains(src, "PLAYWRIGHT_NO_COPY_PROMPT") {
		t.Error("auth.setup.ts must not turn snapshots off by env: it leaks into journeys")
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "playwright.config.ts"))
	if !strings.Contains(string(cfg), `name: 'setup', testDir: '.', testMatch: /auth\.setup\.ts/, use: { trace: 'off' }`) {
		t.Error("the setup project must run with trace off")
	}
}

// A post-login overlay covers every journey unless setup closes it before saving
// storageState; the selectors come from the repo's e2e.config.json.
func TestHarness_AuthSetupDismissesDeclaredOverlays(t *testing.T) {
	dir := t.TempDir()
	if err := WriteHarness(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "auth.setup.ts"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "process.env.ZNF_DISMISS_CONFIG") || !strings.Contains(src, ".dismissAfterLogin") {
		t.Error("auth.setup.ts must read dismissAfterLogin from the file ZNF_DISMISS_CONFIG names")
	}
	if !strings.Contains(src, "errors.TimeoutError") || !strings.Contains(src, "setTimeout(") {
		t.Error("auth.setup.ts must skip only timeouts and grow the setup budget per selector")
	}
	left, dismiss, save := strings.Index(src, "not.toHaveURL"), strings.Index(src, "await dismissOverlays(page);"), strings.Index(src, "storageState({ path")
	if left < 0 || dismiss < left || save < dismiss {
		t.Error("auth.setup.ts must dismiss overlays after leaving /login and before saving storageState")
	}
}
