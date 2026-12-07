package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// targetFixture is a devbox with feature infra on, a saved state for
// zenify.test, a healthy platform and a cwd inside the worktree of slug "x".
type targetFixture struct {
	d        infraDeps
	ws, home string
	env      map[string]string
	rep      infra.Report
	statusN  *int
}

func healthyReport() infra.Report {
	rep := infra.Report{K3s: "v1.33.1+k3s1", ArgoCD: "v3.0.6", Platform: infra.AppState{Sync: "Synced", Health: "Healthy"}}
	rep.DNS.Host = "web-base.zenify.test"
	rep.DNS.Resolves = true
	return rep
}

func newTargetFixture(t *testing.T) *targetFixture {
	t.Helper()
	d, _, _ := fakeInfra(t, true)
	home, err := d.home()
	if err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt := addWorktree(t, ws, "shop-api", "x")
	writeOverlay(t, ws, "features:\n  infra: true\n")
	if err := infra.SaveState(home, &infra.State{Domain: "zenify.test", Profile: infra.ProfileCore}); err != nil {
		t.Fatal(err)
	}
	f := &targetFixture{ws: ws, home: home, env: map[string]string{}, rep: healthyReport(), statusN: new(int)}
	d.workspace = func() (string, bool, error) { return ws, true, nil }
	d.cwd = func() (string, error) { return wt, nil }
	d.getenv = func(k string) string { return f.env[k] }
	d.status = func(_ context.Context, _ infra.Runner, _ infra.Workspace, _, domain string) (infra.Report, error) {
		*f.statusN++
		if domain != "zenify.test" {
			t.Errorf("status domain = %q, want zenify.test", domain)
		}
		return f.rep, nil
	}
	f.d = d
	return f
}

func writeOverlay(t *testing.T, ws, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func decodeTarget(t *testing.T, out string) map[string]string {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
	}
	return got
}

func TestInfraTarget_Table(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, f *targetFixture)
		want    map[string]string
	}{
		{
			name:    "autonomous wins over a healthy devbox",
			arrange: func(_ *testing.T, f *targetFixture) { f.env["ZNF_AUTONOMOUS"] = "1" },
			want:    map[string]string{"use": "host", "reason": "autonomous"},
		},
		{
			name:    "feature off",
			arrange: func(t *testing.T, f *targetFixture) { writeOverlay(t, f.ws, "features:\n  infra: false\n") },
			want:    map[string]string{"use": "host", "reason": "feature off"},
		},
		{
			name: "no state on this machine",
			arrange: func(t *testing.T, f *targetFixture) {
				if err := infra.RemoveState(f.home); err != nil {
					t.Fatal(err)
				}
			},
			want: map[string]string{"use": "host", "reason": "no local infra on this machine"},
		},
		{
			name:    "healthy devbox in a worktree",
			arrange: func(*testing.T, *targetFixture) {},
			want:    map[string]string{"use": "infra", "domain": "zenify.test", "slug": "x"},
		},
		{
			name: "healthy devbox outside a worktree",
			arrange: func(_ *testing.T, f *targetFixture) {
				f.d.cwd = func() (string, error) { return f.ws, nil }
			},
			want: map[string]string{"use": "infra", "domain": "zenify.test"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTargetFixture(t)
			tc.arrange(t, f)
			out, _, err := runInfra(f.d, "target", "--json")
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			got := decodeTarget(t, out)
			if len(got) != len(tc.want) {
				t.Errorf("object = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q (object %v)", k, got[k], v, got)
				}
			}
			if tc.want["use"] == "host" && *f.statusN != 0 {
				t.Errorf("use host must not probe the cluster, status called %d times", *f.statusN)
			}
		})
	}
}

func TestInfraTarget_UnhealthyNeverFallsBackToHost(t *testing.T) {
	f := newTargetFixture(t)
	f.rep.DNS.Resolves = false
	out, _, err := runInfra(f.d, "target", "--json")
	if exitcode.Code(err) == exitcode.OK {
		t.Fatalf("exit = 0, want non-zero; stdout %q", out)
	}
	if strings.Contains(out, `"host"`) {
		t.Errorf("stdout falls back to host: %q", out)
	}
	msg := err.Error() // main prints the returned error on stderr
	for _, want := range []string{"local infra unhealthy", "dns", "/znf:doctor --infra"} {
		if !strings.Contains(msg, want) {
			t.Errorf("stderr %q missing %q", msg, want)
		}
	}
}

func TestInfraTarget_UnhealthyComponents(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*infra.Report)
		want   string
	}{
		{"k3s missing", func(r *infra.Report) { r.K3s = infra.NotInstalled }, "k3s=not installed"},
		{"argocd missing", func(r *infra.Report) { r.ArgoCD = infra.NotInstalled }, "argocd=not installed"},
		{"platform degraded", func(r *infra.Report) { r.Platform.Health = "Degraded" }, "platform=Synced/Degraded"},
		{"platform out of sync", func(r *infra.Report) { r.Platform.Sync = "OutOfSync" }, "platform=OutOfSync/Healthy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTargetFixture(t)
			tc.mutate(&f.rep)
			out, _, err := runInfra(f.d, "target")
			if exitcode.Code(err) == exitcode.OK {
				t.Fatalf("exit = 0, want non-zero; stdout %q", out)
			}
			if out != "" {
				t.Errorf("stdout = %q, want empty", out)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to name %q", err, tc.want)
			}
		})
	}
}

func TestInfraTarget_StatusErrorIsUnhealthy(t *testing.T) {
	f := newTargetFixture(t)
	f.d.status = func(context.Context, infra.Runner, infra.Workspace, string, string) (infra.Report, error) {
		return infra.Report{}, errors.New("status: kubectl: connection refused")
	}
	out, _, err := runInfra(f.d, "target", "--json")
	if exitcode.Code(err) == exitcode.OK {
		t.Fatalf("exit = 0, want non-zero; stdout %q", out)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	for _, want := range []string{"connection refused", "/znf:doctor --infra"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, missing %q", err, want)
		}
	}
}

// SC-19: a laptop with feature infra on but no state.json uses the host.
func TestInfraTarget_LaptopFeatureOnNoState(t *testing.T) {
	f := newTargetFixture(t)
	if err := infra.RemoveState(f.home); err != nil {
		t.Fatal(err)
	}
	out, _, err := runInfra(f.d, "target", "--json")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	got := decodeTarget(t, out)
	if got["use"] != "host" || got["reason"] != "no local infra on this machine" {
		t.Errorf("object = %v, want use host / no local infra on this machine", got)
	}
}

func TestInfraTarget_OverlayReadErrorIsNotFeatureOff(t *testing.T) {
	f := newTargetFixture(t)
	p := filepath.Join(f.ws, ".zenify-overlay.yaml")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o755); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}
	out, _, err := runInfra(f.d, "target", "--json")
	if exitcode.Code(err) == exitcode.OK {
		t.Fatalf("exit = 0, want non-zero; stdout %q", out)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if !strings.Contains(err.Error(), "overlay") {
		t.Errorf("err = %q, want it to name the overlay", err)
	}
}

func TestInfraTarget_PlainLine(t *testing.T) {
	f := newTargetFixture(t)
	out, _, err := runInfra(f.d, "target")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if out != "infra zenify.test x\n" {
		t.Errorf("stdout = %q, want %q", out, "infra zenify.test x\n")
	}
	f.d.cwd = func() (string, error) { return f.ws, nil }
	if out, _, err = runInfra(f.d, "target"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if out != "infra zenify.test\n" {
		t.Errorf("stdout outside a worktree = %q, want %q", out, "infra zenify.test\n")
	}
	writeOverlay(t, f.ws, "features:\n  infra: false\n")
	if out, _, err = runInfra(f.d, "target"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if out != "host (feature off)\n" {
		t.Errorf("stdout = %q, want %q", out, "host (feature off)\n")
	}
}

// A hung cluster API must not hang znf:run: the status probe has a deadline
// and its expiry is reported as unhealthy, never as a host fallback.
func TestInfraTarget_StatusProbeHasDeadline(t *testing.T) {
	f := newTargetFixture(t)
	old := targetStatusTimeout
	targetStatusTimeout = 50 * time.Millisecond
	t.Cleanup(func() { targetStatusTimeout = old })
	f.d.status = func(ctx context.Context, _ infra.Runner, _ infra.Workspace, _, _ string) (infra.Report, error) {
		<-ctx.Done()
		return infra.Report{}, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := runInfra(f.d, "target", "--json")
		done <- err
	}()
	select {
	case err := <-done:
		if exitcode.Code(err) == exitcode.OK || !strings.Contains(err.Error(), "deadline exceeded") {
			t.Fatalf("err = %v, want a non-zero unhealthy exit naming the deadline", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("infra target did not return: the status probe has no deadline")
	}
}
