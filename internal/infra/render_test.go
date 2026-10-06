package infra

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/managed"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from rendered output (run with -update to refresh)", name)
	}
}

func mustCatalog(t *testing.T) Catalog {
	t.Helper()
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRenderCompose_Golden(t *testing.T) {
	c := mustCatalog(t)
	for name, host := range map[string]bool{"linux": true, "darwin": false} {
		got, err := RenderCompose(DefaultSelection(c), c, host)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, "compose-default-"+name+".golden.yml", got)
	}
}

func TestRenderCompose_Deterministic(t *testing.T) {
	c := mustCatalog(t)
	a, _ := RenderCompose(DefaultSelection(c), c, true)
	b, _ := RenderCompose(DefaultSelection(c), c, true)
	if !bytes.Equal(a, b) {
		t.Error("render is not deterministic")
	}
}

func TestRenderCompose_EveryServiceHasABlock(t *testing.T) {
	c := mustCatalog(t)
	all := Selection{Services: c.Names()}
	out, err := RenderCompose(all, c, true)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, svc := range c.Services {
		if !strings.Contains(s, "\n  "+svc.Name+":\n") {
			t.Errorf("service %q has no block", svc.Name)
		}
	}
	if !strings.Contains(s, "rwynn/monstache:6.7.21") || !strings.Contains(s, "./proxy/monstache.toml:") {
		t.Error("monstache block missing pinned image or toml mount")
	}
	if strings.Contains(s, "clickhouse") {
		t.Error("clickhouse must not appear")
	}
}

func TestRenderCompose_OnlySelectedAndNoInlineSecrets(t *testing.T) {
	c := mustCatalog(t)
	out, err := RenderCompose(DefaultSelection(c), c, false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, n := range []string{"postgres", "kafka", "kibana", "sftp", "monstache"} {
		if strings.Contains(s, "\n  "+n+":\n") {
			t.Errorf("unselected service %q rendered", n)
		}
	}
	if !strings.Contains(s, "${MONGO_ROOT_PASSWORD}") {
		t.Error("secrets must come from .env via ${VAR}")
	}
	if strings.Contains(s, "network_mode: host") {
		t.Error("darwin must not use host networking")
	}
}

func TestRenderCompose_UnknownService(t *testing.T) {
	c := mustCatalog(t)
	if _, err := RenderCompose(Selection{Services: []string{"nope"}}, c, true); err == nil {
		t.Error("expected error for unknown service")
	}
}

func testWriter(t *testing.T, dir string) *managed.Writer {
	t.Helper()
	return &managed.Writer{
		Root:         dir,
		ManifestPath: filepath.Join(dir, ".manifest.json"),
		Apply:        true,
		BackupDir:    filepath.Join(dir, ".backup"),
	}
}

func TestEnsureEnvFile_KeepsValues(t *testing.T) {
	c := mustCatalog(t)
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	orig := "# mine\nMONGO_ROOT_PASSWORD=x\n"
	if err := os.WriteFile(p, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	rnd := bytes.NewReader(bytes.Repeat([]byte{0xab}, 4096))
	added, err := EnsureEnvFile(testWriter(t, dir), p, DefaultSelection(c), c, rnd)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(b), orig) {
		t.Errorf("existing content not preserved byte-for-byte:\n%s", b)
	}
	if !strings.Contains(string(b), "\nREDIS_PORT=6379\n") {
		t.Error("REDIS_PORT not added")
	}
	has := func(k string) bool {
		for _, a := range added {
			if a == k {
				return true
			}
		}
		return false
	}
	if has("MONGO_ROOT_PASSWORD") || !has("REDIS_PORT") || !has("JWT_SECRET") || !has("MYSQL_ROOT_PASSWORD") {
		t.Errorf("added = %v", added)
	}
	for _, a := range added {
		if strings.Contains(a, "=") || strings.Contains(a, "abab") {
			t.Errorf("added entry leaks a value: %q", a)
		}
	}
	if !strings.Contains(string(b), "JWT_SECRET="+strings.Repeat("ab", 24)+"\n") {
		t.Error("secret is not 24 random bytes hex")
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", st.Mode().Perm())
	}
	// second run adds nothing and does not touch the file
	added2, err := EnsureEnvFile(testWriter(t, dir), p, DefaultSelection(c), c, rnd)
	if err != nil || len(added2) != 0 {
		t.Errorf("second run added %v err %v", added2, err)
	}
}

func TestEnsureEnvFile_NewFileAndSelectionScoped(t *testing.T) {
	c := mustCatalog(t)
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	rnd := bytes.NewReader(bytes.Repeat([]byte{1}, 4096))
	if _, err := EnsureEnvFile(testWriter(t, dir), p, DefaultSelection(c), c, rnd); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "POSTGRES_") || strings.Contains(string(b), "SFTP_") {
		t.Error("keys of unselected services must not be added")
	}
	if !strings.Contains(string(b), "MINIO_ROOT_PASSWORD=") || !strings.Contains(string(b), "LUMI_MYSQL_PASSWORD=") {
		t.Error("expected minio and lumi secrets")
	}
}

func TestEnsureEnvFile_RandFailure(t *testing.T) {
	c := mustCatalog(t)
	dir := t.TempDir()
	_, err := EnsureEnvFile(testWriter(t, dir), filepath.Join(dir, ".env"), DefaultSelection(c), c, bytes.NewReader(nil))
	if err == nil {
		t.Error("expected error when the random source is exhausted")
	}
}

func TestEnsureKeys(t *testing.T) {
	dir := t.TempDir()
	x := &execx.Fake{}
	sel := Selection{Services: []string{"mongodb", "sftp"}}
	if err := EnsureKeys(dir, sel, x, bytes.NewReader(bytes.Repeat([]byte{7}, 1024))); err != nil {
		t.Fatal(err)
	}
	kf := filepath.Join(dir, "secrets", "mongo-keyfile")
	st, err := os.Stat(kf)
	if err != nil || st.Mode().Perm() != 0o400 {
		t.Fatalf("keyfile: %v %v", st, err)
	}
	first, _ := os.ReadFile(kf)
	if len(x.Calls) != 1 || x.Calls[0].Name != "ssh-keygen" {
		t.Fatalf("calls = %+v", x.Calls)
	}
	joined := strings.Join(x.Calls[0].Args, " ")
	if !strings.Contains(joined, "-t ed25519") || !strings.Contains(joined, filepath.Join(dir, "secrets", "sftp", "id_ed25519")) {
		t.Errorf("ssh-keygen args = %s", joined)
	}
	// second run never overwrites
	if err := EnsureKeys(dir, sel, x, bytes.NewReader(bytes.Repeat([]byte{9}, 1024))); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(kf)
	if !bytes.Equal(first, again) {
		t.Error("keyfile was overwritten")
	}
}

func TestEnsureKeys_SkipsSFTPWhenNotSelected(t *testing.T) {
	dir := t.TempDir()
	x := &execx.Fake{}
	if err := EnsureKeys(dir, Selection{Services: []string{"mongodb"}}, x, bytes.NewReader(bytes.Repeat([]byte{7}, 1024))); err != nil {
		t.Fatal(err)
	}
	if len(x.Calls) != 0 {
		t.Errorf("unexpected calls %+v", x.Calls)
	}
}

func envFileWith(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte("MONGO_ROOT_USER=root\nMONGO_ROOT_PASSWORD=s3cret-pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func rsFake(status string, err error) *execx.Fake {
	return &execx.Fake{Handler: func(c execx.Cmd) ([]byte, []byte, error) {
		if strings.Contains(strings.Join(c.Args, " "), "rs.status()") {
			return []byte(status), nil, err
		}
		return nil, nil, nil
	}}
}

func countInitiate(f *execx.Fake) int {
	n := 0
	for _, c := range f.Calls {
		if strings.Contains(strings.Join(c.Args, " "), "rs.initiate") {
			n++
		}
	}
	return n
}

func assertNoPassword(t *testing.T, f *execx.Fake) {
	t.Helper()
	for _, c := range f.Calls {
		if strings.Contains(strings.Join(c.Args, " "), "s3cret-pw") {
			t.Errorf("password leaked into Args: %v", c.Args)
		}
		if c.Name == "sudo" {
			t.Error("sudo must never run")
		}
	}
}

func TestInitReplicaSet_Idempotent(t *testing.T) {
	f := rsFake(`{"ok":1}`, nil)
	if err := InitReplicaSet(f, envFileWith(t)); err != nil {
		t.Fatal(err)
	}
	if countInitiate(f) != 0 {
		t.Error("rs.initiate must not run when the set is healthy")
	}
	assertNoPassword(t, f)
	env := strings.Join(f.Calls[0].Env, "\n")
	if !strings.Contains(env, "MONGO_ROOT_PASSWORD=s3cret-pw") {
		t.Error("credentials must travel via Cmd.Env")
	}
}

func TestInitReplicaSet_InitiatesWhenNotInitialized(t *testing.T) {
	for _, code := range []string{"NotYetInitialized", "NoReplicationEnabled"} {
		f := rsFake(`{"ok":0,"codeName":"`+code+`"}`, errors.New("exit 1"))
		if err := InitReplicaSet(f, envFileWith(t)); err != nil {
			t.Fatal(err)
		}
		if countInitiate(f) != 1 {
			t.Errorf("%s: initiate calls = %d", code, countInitiate(f))
		}
		assertNoPassword(t, f)
	}
}

func TestInitReplicaSet_OtherFailureIsAnError(t *testing.T) {
	f := rsFake(`{"ok":0,"codeName":"Unauthorized"}`, errors.New("exit 1"))
	if err := InitReplicaSet(f, envFileWith(t)); err == nil {
		t.Error("expected error")
	}
	if countInitiate(f) != 0 {
		t.Error("must not initiate on unrelated failure")
	}
}

func TestComposeUp(t *testing.T) {
	f := &execx.Fake{}
	if err := ComposeUp(f, "/lab", []string{"mongodb", "redis"}); err != nil {
		t.Fatal(err)
	}
	c := f.Calls[0]
	if c.Name != "docker" || strings.Join(c.Args, " ") != "compose up -d mongodb redis" || c.Dir != "/lab" {
		t.Errorf("call = %+v", c)
	}
}
