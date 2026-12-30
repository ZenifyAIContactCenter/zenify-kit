package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/stgenv"
)

// stgKube fakes kubectl on staging: deploys maps an instance label value to
// its Deployments; rollout status of a name in failRollout fails.
type stgKube struct {
	deploys     map[string][]string
	failRollout map[string]bool
	calls       []string
}

func (k *stgKube) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	k.calls = append(k.calls, line)
	switch {
	case strings.Contains(line, "get deploy -n staging -l app.kubernetes.io/instance="):
		label := line[strings.Index(line, "instance=")+len("instance="):]
		label = strings.Fields(label)[0]
		return []byte(strings.Join(k.deploys[label], "\n")), nil
	case strings.Contains(line, "get deploy -n staging -o json"):
		return []byte(`{"items":[{"metadata":{"labels":{"app.kubernetes.io/instance":"chatting-staging"}}}]}`), nil
	case strings.Contains(line, "rollout status"):
		for n := range k.failRollout {
			if strings.Contains(line, "deploy/"+n+" ") {
				return nil, errors.New("timed out")
			}
		}
	}
	return nil, nil
}

func (k *stgKube) RunEnv(ctx context.Context, _ []string, name string, args ...string) ([]byte, error) {
	return k.Run(ctx, nil, name, args...)
}

func (k *stgKube) Start(context.Context, string, ...string) (func() error, error) {
	return func() error { return nil }, nil
}

func (k *stgKube) has(part string) bool {
	for _, c := range k.calls {
		if strings.Contains(c, part) {
			return true
		}
	}
	return false
}

// stgBao fakes the OpenBao KV v2 API on env/data/staging/<kv>.
type stgBao struct {
	data    map[string]map[string]string // by kv name
	version int
	casErr  bool
	gets    []string
	posts   []map[string]any
}

func (b *stgBao) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	kv, ok := strings.CutPrefix(r.URL.Path, "/v1/env/data/staging/")
	if !ok || r.Header.Get("X-Vault-Token") != "tok" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		b.gets = append(b.gets, kv)
		d, ok := b.data[kv]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": d, "metadata": map[string]int{"version": b.version}}})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	b.posts = append(b.posts, body)
	if b.casErr {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":["check-and-set parameter did not match the current version"]}`))
		return
	}
	w.WriteHeader(http.StatusOK)
}

type stgFixture struct {
	d        infraDeps
	kube     *stgKube
	bao      *stgBao
	forwards *int
	stops    *int
	home     string
	stdin    *strings.Reader
	tty      *bool
}

func testOpenBao() *manifest.OpenBao {
	return &manifest.OpenBao{Namespace: "openbao", Service: "openbao", Port: 8200, AppNamespace: "staging",
		InstanceSuffix: "-staging", KVMount: "env", KVPrefix: "staging", UIUser: "dev"}
}

// newStgFixture is fakeInfra with the context set to staging, a cached
// OpenBao token, app x on a .env field with Deployments x-api and x-worker.
func newStgFixture(t *testing.T) *stgFixture {
	t.Helper()
	d, _, _ := fakeInfra(t, true)
	home, err := d.home()
	if err != nil {
		t.Fatal(err)
	}
	zh := filepath.Join(home, ".zenify")
	if err := os.MkdirAll(zh, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{infraContextFile: "staging\n", baoTokenFile: "tok"} {
		if err := os.WriteFile(filepath.Join(zh, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := &stgFixture{
		kube:     &stgKube{deploys: map[string][]string{"x-staging": {"x-api", "x-worker"}}},
		bao:      &stgBao{data: map[string]map[string]string{"x": {".env": "A=1\n# c\nB='x'\n"}}, version: 7},
		forwards: new(int), stops: new(int), home: home,
		stdin: strings.NewReader(""), tty: new(bool),
	}
	srv := httptest.NewServer(f.bao)
	t.Cleanup(srv.Close)
	d.valueInput = valueInput{isTTY: func() bool { return *f.tty }, stdin: f.stdin,
		ask: func(string) (string, error) { return "", errors.New("no prompt in this test") }}
	d.stg = stgDeps{
		openbao: func(string) (*manifest.OpenBao, error) { return testOpenBao(), nil },
		stat:    func(string) error { return nil },
		kube: func(kc string) stgenv.Kube {
			return stgenv.Kube{R: f.kube, Kubeconfig: kc, LookPath: func(string) (string, error) { return "/bin/kubectl", nil }}
		},
		forward: func(context.Context, stgenv.Kube, manifest.OpenBao) (string, func() error, error) {
			*f.forwards++
			return srv.URL, func() error { *f.stops++; return nil }, nil
		},
	}
	f.d = d
	return f
}

func (f *stgFixture) answer(s string) {
	*f.tty = true
	f.stdin.Reset(s)
}

func (f *stgFixture) restarted() bool { return f.kube.has("rollout restart") }

// The diff names each key without its value, and "n" leaves staging as it was.
func TestInfraEnvStg_SetAnsweredNoWritesNothing(t *testing.T) {
	f := newStgFixture(t)
	f.answer("n\n")
	out, errOut, err := runInfra(f.d, "env", "set", "--app", "x", "B=secret-y")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "context: staging") || !strings.Contains(errOut, "Apply to staging? [y/N]") {
		t.Errorf("stderr = %q", errOut)
	}
	if !strings.Contains(out, "change B = ***") || !strings.Contains(out, "env/staging/x") || !strings.Contains(out, "x-api, x-worker") {
		t.Errorf("diff = %q", out)
	}
	if strings.Contains(out+errOut, "secret-y") {
		t.Error("value printed")
	}
	if len(f.bao.posts) != 0 || f.restarted() {
		t.Errorf("posts = %v, restarted = %v", f.bao.posts, f.restarted())
	}
	if *f.stops != 1 {
		t.Errorf("port-forward stopped %d times", *f.stops)
	}
}

// "y" writes the whole field with cas = the version read, then restarts.
func TestInfraEnvStg_SetAnsweredYesWritesWithCASThenRestarts(t *testing.T) {
	f := newStgFixture(t)
	f.answer("yes\n")
	out, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=y", "C=z")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.bao.posts) != 1 {
		t.Fatalf("posts = %v", f.bao.posts)
	}
	p := f.bao.posts[0]
	if cas := p["options"].(map[string]any)["cas"]; cas != float64(7) {
		t.Errorf("cas = %v, want the version read", cas)
	}
	if got := p["data"].(map[string]any)[".env"]; got != "A=1\n# c\nB='y'\nC='z'\n" {
		t.Errorf(".env written = %q", got)
	}
	for _, n := range []string{"x-api", "x-worker"} {
		if !f.kube.has("rollout restart deploy/"+n+" -n staging") || !strings.Contains(out, n+" rolled out") {
			t.Errorf("%s not restarted: %v\n%s", n, f.kube.calls, out)
		}
	}
	if !strings.Contains(out, "add C = ***") {
		t.Errorf("out = %q", out)
	}
	if !strings.HasPrefix(f.kube.calls[0], "kubectl --kubeconfig ") {
		t.Errorf("kubectl without --kubeconfig first: %q", f.kube.calls[0])
	}
}

// A per-key path keeps its other fields; --yes needs no terminal.
func TestInfraEnvStg_PerKeySetWithYes(t *testing.T) {
	f := newStgFixture(t)
	f.bao.data["x"] = map[string]string{"A": "1", "B": "2", "x.xml": "<a/>"}
	if _, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=3", "--yes"); err != nil {
		t.Fatal(err)
	}
	got := f.bao.posts[0]["data"].(map[string]any)
	if len(got) != 3 || got["A"] != "1" || got["B"] != "3" || got["x.xml"] != "<a/>" {
		t.Errorf("data = %v", got)
	}
}

func TestInfraEnvStg_NoTerminalWithoutYesRefuses(t *testing.T) {
	f := newStgFixture(t)
	_, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=y")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v", err)
	}
	if len(f.bao.posts) != 0 || f.restarted() {
		t.Error("wrote or restarted without a confirmation")
	}
}

// A value piped on stdin leaves nothing to answer with: refused before stdin is read.
func TestInfraEnvStg_StdinValueNeedsYes(t *testing.T) {
	f := newStgFixture(t)
	f.stdin.Reset("s3cret\n")
	_, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=-")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v", err)
	}
	if f.stdin.Len() == 0 || *f.forwards != 0 || len(f.kube.calls) != 0 {
		t.Error("read stdin or reached the cluster")
	}
}

func TestInfraEnvStg_NothingToChange(t *testing.T) {
	f := newStgFixture(t)
	out, _, err := runInfra(f.d, "env", "unset", "--app", "x", "NOPE", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nothing to change") || len(f.bao.posts) != 0 || f.restarted() {
		t.Errorf("out = %q, posts = %v", out, f.bao.posts)
	}
}

// No Deployment: fail with the apps there are, before OpenBao is touched.
func TestInfraEnvStg_NoDeploymentFailsBeforeAsking(t *testing.T) {
	f := newStgFixture(t)
	f.answer("y\n")
	_, errOut, err := runInfra(f.d, "env", "set", "--app", "nope", "B=y")
	if err == nil || !strings.Contains(err.Error(), "chatting") {
		t.Fatalf("err = %v", err)
	}
	if *f.forwards != 0 || strings.Contains(errOut, "Apply to staging") {
		t.Error("forwarded or asked before checking the Deployments")
	}
}

func TestInfraEnvStg_ConfigPathPointsToUI(t *testing.T) {
	f := newStgFixture(t)
	f.bao.data["x"] = map[string]string{"default.yaml": "a: 1"}
	_, _, err := runInfra(f.d, "env", "set", "--app", "x", "K=v", "--yes")
	if err == nil || !strings.Contains(err.Error(), "zenify infra ui") || len(f.bao.posts) != 0 {
		t.Fatalf("err = %v, posts = %v", err, f.bao.posts)
	}
}

// --kv picks a path named apart from the app; the restart still follows --app.
func TestInfraEnvStg_KVNameApartFromApp(t *testing.T) {
	f := newStgFixture(t)
	f.kube.deploys["email-gateway-staging"] = []string{"email-gateway"}
	f.bao.data["email-gateway-env"] = map[string]string{"A": "1"}
	if _, _, err := runInfra(f.d, "env", "set", "--app", "email-gateway", "--kv", "email-gateway-env", "A=2", "--yes"); err != nil {
		t.Fatal(err)
	}
	if len(f.bao.gets) != 1 || f.bao.gets[0] != "email-gateway-env" || len(f.bao.posts) != 1 {
		t.Errorf("gets = %v, posts = %v", f.bao.gets, f.bao.posts)
	}
	if !f.kube.has("-l app.kubernetes.io/instance=email-gateway-staging") || !f.kube.has("rollout restart deploy/email-gateway ") {
		t.Errorf("calls = %v", f.kube.calls)
	}
}

// One failed rollout of three: all are awaited, exit non-zero, and the user
// learns the values are already written and how to restart by hand.
func TestInfraEnvStg_FailedRolloutSaysValuesAreWritten(t *testing.T) {
	f := newStgFixture(t)
	f.kube.deploys["x-staging"] = []string{"a", "b", "c"}
	f.kube.failRollout = map[string]bool{"b": true}
	out, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=y", "--yes")
	if exitcode.Code(err) == 0 {
		t.Fatal("want a non-zero exit")
	}
	if !strings.Contains(err.Error(), "written to env/staging/x") || !strings.Contains(err.Error(), "rollout restart deploy/b") {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out, "a rolled out") || !strings.Contains(out, "b failed: ") || !strings.Contains(out, "c rolled out") {
		t.Errorf("out = %q", out)
	}
}

// A path that does not exist is never created.
func TestInfraEnvStg_MissingPathIsNotCreated(t *testing.T) {
	f := newStgFixture(t)
	f.kube.deploys["y-staging"] = []string{"y"}
	_, _, err := runInfra(f.d, "env", "set", "--app", "y", "A=1", "--yes")
	if err == nil || !strings.Contains(err.Error(), "env/staging/y") || len(f.bao.posts) != 0 {
		t.Fatalf("err = %v, posts = %v", err, f.bao.posts)
	}
}

func TestInfraEnvStg_CASConflictDoesNotRestart(t *testing.T) {
	f := newStgFixture(t)
	f.bao.casErr = true
	_, _, err := runInfra(f.d, "env", "set", "--app", "x", "B=y", "--yes")
	if err == nil || !strings.Contains(err.Error(), "run the command again") || f.restarted() {
		t.Fatalf("err = %v, restarted = %v", err, f.restarted())
	}
}

func TestInfraEnvStg_LsJSONMasksUnlessReveal(t *testing.T) {
	f := newStgFixture(t)
	out, _, err := runInfra(f.d, "env", "ls", "--app", "x", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"context": "staging", "app": "x", "path": "env/staging/x", "kind": "dotenv", "keys": map[string]any{"A": "***", "B": "***"}}
	if b1, b2 := mustJSON(t, got), mustJSON(t, want); b1 != b2 {
		t.Errorf("got %s, want %s", b1, b2)
	}
	out, _, err = runInfra(f.d, "env", "ls", "--app", "x", "--reveal")
	if err != nil || out != "A=1\nB=x\n" {
		t.Errorf("reveal = %q, %v", out, err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInfraEnvStg_ManifestWithoutOpenBao(t *testing.T) {
	f := newStgFixture(t)
	f.d.stg.openbao = func(string) (*manifest.OpenBao, error) { return nil, nil }
	_, _, err := runInfra(f.d, "env", "ls", "--app", "x")
	if err == nil || !strings.Contains(err.Error(), "declares no openbao section") {
		t.Fatalf("err = %v", err)
	}
}

// An --app outside the name pattern never reaches a label selector.
func TestInfraEnvStg_InvalidAppRefusedBeforeCluster(t *testing.T) {
	f := newStgFixture(t)
	_, _, err := runInfra(f.d, "env", "ls", "--app", "x,y")
	if exitcode.Code(err) != exitcode.BadArgs || len(f.kube.calls) != 0 {
		t.Fatalf("err = %v, calls = %v", err, f.kube.calls)
	}
}

func TestInfraLogsStg_StreamsLogsArgsWithKubeconfig(t *testing.T) {
	f := newStgFixture(t)
	f.kube.deploys["chatting-staging"] = []string{"chatting"}
	var got []string
	f.d.stream = func(_ context.Context, name string, args ...string) error {
		got = append([]string{name}, args...)
		return nil
	}
	if _, _, err := runInfra(f.d, "logs", "chatting", "-f", "--kubeconfig", "/k/stg"); err != nil {
		t.Fatal(err)
	}
	want := strings.Join(append([]string{"kubectl", "--kubeconfig", "/k/stg"}, stgenv.LogsArgs(*testOpenBao(), "chatting", true)...), " ")
	if line := strings.Join(got, " "); line != want {
		t.Errorf("argv = %s\nwant   %s", line, want)
	}
}
