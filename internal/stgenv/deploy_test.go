package stgenv

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

var deployBao = manifest.OpenBao{AppNamespace: "staging", InstanceSuffix: "-staging"}

// deployRunner fakes kubectl; reply gets the argv after "--kubeconfig <f>".
type deployRunner struct {
	infra.BuildRunner // only Run is used
	calls             [][]string
	reply             func(args []string) ([]byte, error)
}

func (r *deployRunner) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.reply(args[2:])
}

func wantCalls(t *testing.T, got [][]string, want ...string) {
	t.Helper()
	lines := make([]string, len(got))
	for i, c := range got {
		lines[i] = strings.Join(c, " ")
	}
	for i := range want {
		want[i] = "kubectl --kubeconfig /k " + want[i]
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

// Deployments of two apps, one without the label and one whose label lacks the
// suffix, so it is not an app.
const deployList = `{"items":[
 {"metadata":{"name":"css","labels":{"app.kubernetes.io/instance":"css-staging"}}},
 {"metadata":{"name":"chat-a","labels":{"app.kubernetes.io/instance":"chatting-staging"}}},
 {"metadata":{"name":"chat-b","labels":{"app.kubernetes.io/instance":"chatting-staging"}}},
 {"metadata":{"name":"loose"}},
 {"metadata":{"name":"redis","labels":{"app.kubernetes.io/instance":"redis"}}}
]}`

const selectByApp = `get deploy -n staging -l app.kubernetes.io/instance=chatting-staging -o jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}`

func TestDeploymentsByInstanceLabel(t *testing.T) {
	r := &deployRunner{reply: func([]string) ([]byte, error) { return []byte("chat-a\nchat-b\n"), nil }}
	got, err := Deployments(context.Background(), Kube{R: r, Kubeconfig: "/k"}, deployBao, "chatting")
	if err != nil || !slices.Equal(got, []string{"chat-a", "chat-b"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	wantCalls(t, r.calls, selectByApp)
}

func TestDeploymentsUnknownAppListsAvailable(t *testing.T) {
	r := &deployRunner{reply: func(args []string) ([]byte, error) {
		if slices.Contains(args, "-l") {
			return nil, nil
		}
		return []byte(deployList), nil
	}}
	_, err := Deployments(context.Background(), Kube{R: r, Kubeconfig: "/k"}, deployBao, "nope")
	if err == nil || !strings.Contains(err.Error(), `"nope"`) || !strings.HasSuffix(err.Error(), "available apps: chatting, css") {
		t.Fatalf("got %v, want error listing apps", err)
	}
	wantCalls(t, r.calls,
		strings.Replace(selectByApp, "chatting-staging", "nope-staging", 1),
		"get deploy -n staging -o json")
}

func TestRestartRestartsAllBeforeWaiting(t *testing.T) {
	r := &deployRunner{reply: func(args []string) ([]byte, error) {
		if args[1] == "status" && args[2] == "deploy/b" {
			return nil, errors.New("timed out")
		}
		return nil, nil
	}}
	got := Restart(context.Background(), Kube{R: r, Kubeconfig: "/k"}, deployBao, []string{"a", "b", "c"}, 90*time.Second)
	if len(got) != 3 || got[0].Err != nil || got[1].Err == nil || got[2].Err != nil || got[1].Name != "b" {
		t.Fatalf("results %+v", got)
	}
	wantCalls(t, r.calls,
		"rollout restart deploy/a -n staging",
		"rollout restart deploy/b -n staging",
		"rollout restart deploy/c -n staging",
		"rollout status deploy/a -n staging --timeout 1m30s",
		"rollout status deploy/b -n staging --timeout 1m30s",
		"rollout status deploy/c -n staging --timeout 1m30s")
}

func TestRestartFailureSkipsOnlyItsWait(t *testing.T) {
	r := &deployRunner{reply: func(args []string) ([]byte, error) {
		if args[1] == "restart" && args[2] == "deploy/a" {
			return nil, errors.New("forbidden")
		}
		return nil, nil
	}}
	got := Restart(context.Background(), Kube{R: r, Kubeconfig: "/k"}, deployBao, []string{"a", "b"}, time.Minute)
	if len(got) != 2 || got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "forbidden") || got[1].Err != nil {
		t.Fatalf("results %+v", got)
	}
	wantCalls(t, r.calls,
		"rollout restart deploy/a -n staging",
		"rollout restart deploy/b -n staging",
		"rollout status deploy/b -n staging --timeout 1m0s")
}

func TestDeploymentsNoAppAtAll(t *testing.T) {
	r := &deployRunner{reply: func(args []string) ([]byte, error) {
		if slices.Contains(args, "-l") {
			return nil, nil
		}
		return []byte(`{"items":[]}`), nil
	}}
	_, err := Deployments(context.Background(), Kube{R: r, Kubeconfig: "/k"}, deployBao, "nope")
	if err == nil || !strings.HasSuffix(err.Error(), "available apps: none") {
		t.Fatalf("got %v, want none", err)
	}
}

// Without --tail a selector shows 10 lines per container, and following more
// than 5 pods fails without --max-log-requests.
func TestLogsArgs(t *testing.T) {
	const base = "logs -n staging -l app.kubernetes.io/instance=chatting-staging --all-containers --prefix --tail=200"
	for follow, want := range map[bool]string{false: base, true: base + " -f --max-log-requests=50"} {
		if got := strings.Join(LogsArgs(deployBao, "chatting", follow), " "); got != want {
			t.Errorf("follow=%v: got %q, want %q", follow, got, want)
		}
	}
}
