package infra

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/managed"
)

var composeTemplates = template.Must(template.New("compose").Parse(composeTmpl))

type composeData struct{ HostNetwork bool }

// RenderCompose renders docker-compose.yml for sel: one block per selected
// service, in catalog order. hostNetwork selects Linux host networking for
// dns and caddy; otherwise (macOS) they publish ports. Secrets are never
// inlined: the output references them as ${VAR} from .env.
func RenderCompose(sel Selection, c Catalog, hostNetwork bool) ([]byte, error) {
	for _, n := range sel.Services {
		if _, ok := c.service(n); !ok {
			return nil, fmt.Errorf("render compose: unknown service %q", n)
		}
	}
	chosen := map[string]bool{}
	for _, n := range sel.Services {
		chosen[n] = true
	}
	data := composeData{HostNetwork: hostNetwork}
	var b bytes.Buffer
	if err := composeTemplates.ExecuteTemplate(&b, "header", data); err != nil {
		return nil, fmt.Errorf("render compose: %w", err)
	}
	for _, svc := range c.Services {
		if !chosen[svc.Name] {
			continue
		}
		if composeTemplates.Lookup(svc.Name) == nil {
			return nil, fmt.Errorf("render compose: catalog service %q has no compose block", svc.Name)
		}
		if err := composeTemplates.ExecuteTemplate(&b, svc.Name, data); err != nil {
			return nil, fmt.Errorf("render compose: %s: %w", svc.Name, err)
		}
	}
	return b.Bytes(), nil
}

// envKey is one .env entry the kit manages. A secret has no default: it is
// generated. service "" means always present.
type envKey struct {
	service string
	name    string
	value   string
	secret  bool
}

// envKeys lists the keys per service in file order. Non-secret defaults mirror
// the hand-built localenv/.env.
var envKeys = []envKey{
	{"", "COMPOSE_PROJECT_NAME", "localenv", false},
	{"mongodb", "MONGO_PORT", "27017", false},
	{"mongodb", "MONGO_ROOT_USER", "root", false},
	{"mongodb", "MONGO_ROOT_PASSWORD", "", true},
	{"mysql", "MYSQL_PORT", "3306", false},
	{"mysql", "MYSQL_DATABASE", "app", false},
	{"mysql", "MYSQL_USER", "app", false},
	{"mysql", "MYSQL_ROOT_PASSWORD", "", true},
	{"mysql", "MYSQL_PASSWORD", "", true},
	{"mysql", "LUMI_MYSQL_DATABASE", "lumi_local", false},
	{"mysql", "LUMI_MYSQL_USER", "lumi", false},
	{"mysql", "LUMI_MYSQL_PASSWORD", "", true},
	{"redis", "REDIS_PORT", "6379", false},
	{"elasticsearch", "ES_PORT", "9200", false},
	{"elasticsearch", "ES_JAVA_OPTS", `"-Xms1g -Xmx1g"`, false},
	{"minio", "MINIO_PORT", "9000", false},
	{"minio", "MINIO_CONSOLE_PORT", "9001", false},
	{"minio", "MINIO_ROOT_USER", "minioadmin", false},
	{"minio", "MINIO_ROOT_PASSWORD", "", true},
	{"minio", "MINIO_BUCKET", "zenify-local", false},
	{"postgres", "POSTGRES_PORT", "5432", false},
	{"postgres", "POSTGRES_USER", "postgres", false},
	{"postgres", "POSTGRES_DB", "app", false},
	{"postgres", "POSTGRES_PASSWORD", "", true},
	{"kafka", "KAFKA_PORT", "9092", false},
	{"kafka-ui", "KAFKA_UI_PORT", "8080", false},
	{"kibana", "KIBANA_PORT", "5601", false},
	{"sftp", "SFTP_PORT", "2222", false},
	{"sftp", "SFTP_USER", "cdn", false},
}

var envLine = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=`)

// EnsureEnvFile appends the keys sel needs that path does not define yet.
// Existing lines are never touched. Secrets are 24 random bytes (hex) read
// from rnd. It returns the names of the added keys, never their values, and
// writes nothing when there is nothing to add.
func EnsureEnvFile(w *managed.Writer, path string, sel Selection, c Catalog, rnd io.Reader) ([]string, error) {
	existing, err := os.ReadFile(path) //nolint:gosec // G304 -- path is the kit's own localenv/.env
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	have := map[string]bool{}
	for _, line := range strings.Split(string(existing), "\n") {
		if m := envLine.FindStringSubmatch(line); m != nil {
			have[m[1]] = true
		}
	}
	chosen := map[string]bool{}
	for _, n := range sel.Services {
		chosen[n] = true
	}

	var added []string
	var add bytes.Buffer
	emit := func(name, value string, secret bool) error {
		if have[name] {
			return nil
		}
		have[name] = true
		if secret {
			buf := make([]byte, 24)
			if _, err := io.ReadFull(rnd, buf); err != nil {
				return fmt.Errorf("generate secret for %s: %w", name, err)
			}
			value = hex.EncodeToString(buf)
		}
		fmt.Fprintf(&add, "%s=%s\n", name, value)
		added = append(added, name)
		return nil
	}
	for _, k := range envKeys {
		if k.service != "" && !chosen[k.service] {
			continue
		}
		if err := emit(k.name, k.value, k.secret); err != nil {
			return nil, err
		}
	}
	for _, name := range c.Secrets {
		if err := emit(name, "", true); err != nil {
			return nil, err
		}
	}
	if len(added) == 0 {
		return nil, nil
	}

	var out bytes.Buffer
	out.Write(existing)
	if len(existing) > 0 {
		if !bytes.HasSuffix(existing, []byte("\n")) {
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
	}
	out.WriteString("# Added by `zenify local` — existing keys above are never modified.\n")
	out.Write(add.Bytes())
	if _, err := w.Write(path, out.Bytes(), 0o600, managed.PolicyBackupThenWrite); err != nil {
		return nil, err
	}
	return added, nil
}

// EnsureKeys creates the secret files sel needs under dir/secrets: the mongo
// replica-set keyfile (base64 of 756 random bytes, mode 0400) and, when sftp
// is selected, an ed25519 key pair via ssh-keygen. Existing files are never
// overwritten.
func EnsureKeys(dir string, sel Selection, x execx.Runner, rnd io.Reader) error {
	secrets := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", secrets, err)
	}
	keyfile := filepath.Join(secrets, "mongo-keyfile")
	if _, err := os.Stat(keyfile); errors.Is(err, os.ErrNotExist) {
		raw := make([]byte, 756)
		if _, err := io.ReadFull(rnd, raw); err != nil {
			return fmt.Errorf("generate mongo keyfile: %w", err)
		}
		content := []byte(base64.StdEncoding.EncodeToString(raw) + "\n")
		f, err := os.OpenFile(keyfile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400) //nolint:gosec // G304 -- kit-owned path
		if err != nil {
			return fmt.Errorf("create %s: %w", keyfile, err)
		}
		if _, err := f.Write(content); err != nil {
			_ = f.Close()
			return fmt.Errorf("write %s: %w", keyfile, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("write %s: %w", keyfile, err)
		}
	} else if err != nil {
		return fmt.Errorf("stat %s: %w", keyfile, err)
	}

	if !contains(sel.Services, "sftp") {
		return nil
	}
	sftpDir := filepath.Join(secrets, "sftp")
	if err := os.MkdirAll(sftpDir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", sftpDir, err)
	}
	key := filepath.Join(sftpDir, "id_ed25519")
	if _, err := os.Stat(key); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", key, err)
	}
	if _, stderr, err := x.Run(execx.Cmd{Name: "ssh-keygen", Args: []string{"-q", "-t", "ed25519", "-N", "", "-C", "zenify-local", "-f", key}}); err != nil {
		return fmt.Errorf("ssh-keygen: %w: %s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// mongoShell runs js in mongosh inside the mongodb container as the root user.
// The credentials travel through the environment of `docker exec` (values in
// Cmd.Env), and js reads them from process.env, so they never appear in Args.
func mongoShell(x execx.Runner, env []string, js string) (stdout, stderr []byte, err error) {
	return x.Run(execx.Cmd{
		Name: "docker",
		Args: []string{"exec", "-e", "MONGO_ROOT_USER", "-e", "MONGO_ROOT_PASSWORD", "mongodb", "mongosh", "--quiet", "--eval", js},
		Env:  env,
	})
}

const rsAuth = `db.getSiblingDB('admin').auth(process.env.MONGO_ROOT_USER, process.env.MONGO_ROOT_PASSWORD);`

const rsStatusJS = rsAuth + `
try { const s = rs.status(); print(JSON.stringify({ok: s.ok})); }
catch (e) { print(JSON.stringify({ok: 0, codeName: e.codeName || ''})); quit(1); }`

const rsInitiateJS = rsAuth + `
printjson(rs.initiate({_id: "rs0", members: [{_id: 0, host: "localhost:27017"}]}));`

// InitReplicaSet makes the single-node replica set rs0 exist: it checks
// rs.status() first and initiates only when the set was never initiated.
func InitReplicaSet(x execx.Runner, envFile string) error {
	vals, err := readDotenv(envFile)
	if err != nil {
		return err
	}
	for _, k := range []string{"MONGO_ROOT_USER", "MONGO_ROOT_PASSWORD"} {
		if vals[k] == "" {
			return fmt.Errorf("%s is not set in %s", k, envFile)
		}
	}
	env := []string{"MONGO_ROOT_USER=" + vals["MONGO_ROOT_USER"], "MONGO_ROOT_PASSWORD=" + vals["MONGO_ROOT_PASSWORD"]}

	out, stderr, runErr := mongoShell(x, env, rsStatusJS)
	var st struct {
		OK       float64 `json:"ok"`
		CodeName string  `json:"codeName"`
	}
	parsed := json.Unmarshal(bytes.TrimSpace(lastLine(out)), &st) == nil
	switch {
	case parsed && st.OK == 1:
		return nil
	case parsed && (st.CodeName == "NotYetInitialized" || st.CodeName == "NoReplicationEnabled"):
		if _, stderr, err := mongoShell(x, env, rsInitiateJS); err != nil {
			return fmt.Errorf("rs.initiate: %w: %s", err, strings.TrimSpace(string(stderr)))
		}
		return nil
	}
	if runErr == nil {
		runErr = errors.New("unexpected rs.status() output")
	}
	return fmt.Errorf("rs.status(): %w: %s%s", runErr, strings.TrimSpace(string(out)), strings.TrimSpace(string(stderr)))
}

func lastLine(b []byte) []byte {
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	return lines[len(lines)-1]
}

// readDotenv parses KEY=VALUE lines, ignoring comments and stripping one
// level of surrounding quotes.
func readDotenv(path string) (map[string]string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- the kit's own localenv/.env
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		m := envLine.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		v := strings.TrimSpace(line[m[1]:])
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[line[m[2]:m[3]]] = v
	}
	return out, nil
}

// ComposeUp starts services (all of the compose file's when empty) detached.
func ComposeUp(x execx.Runner, dir string, services []string) error {
	args := append([]string{"compose", "up", "-d"}, services...)
	if _, stderr, err := x.Run(execx.Cmd{Name: "docker", Args: args, Dir: dir}); err != nil {
		return fmt.Errorf("docker compose up: %w: %s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}
