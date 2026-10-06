package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

const localManifest = `org: acme
repos:
  - name: contact-center-web
    url: u
    local:
      domains:
        - name: web
          port: 5100
          vite: true
          prefix: /app
          routes:
            - {path: /api, port: 3000}
      env:
        file: .env
        from: .env.example
        format: dotenv
        set:
          A: "x"
          B: {local: "https://api.zenify.test", peer: contact-center-be}
          C: {secret: JWT_SECRET}
          D: {lanIP: 3000}
      needs: [mongodb]
      requires: [node]
      install: [npm ci]
      rebuild: [npm rebuild]
      installEnv: [TASKFORCE_NPM_TOKEN]
      migrate:
        - {when: "no-table:users", cmd: "npm run migrate"}
      run:
        - name: web
          cmd: npx vite --port 5100
          cwd: .
          port: 5100
          env: {K: V}
          manual: true
          risk: [writes-db]
  - name: other
    url: u2
`

func TestParseLocal_AllForms(t *testing.T) {
	m, err := Parse([]byte(localManifest), "t")
	if err != nil {
		t.Fatal(err)
	}
	l := m.Repos[0].Local
	if l == nil {
		t.Fatal("Local nil")
	}
	d := l.Domains[0]
	if d.Name != "web" || d.Port != 5100 || !d.Vite || d.Prefix != "/app" || len(d.Routes) != 1 || d.Routes[0] != (Route{Path: "/api", Port: 3000}) {
		t.Fatalf("domain: %+v", d)
	}
	e := l.Env
	if e == nil || e.File != ".env" || e.From != ".env.example" || e.Format != "dotenv" {
		t.Fatalf("env: %+v", e)
	}
	if a := e.Set["A"]; a.Literal == nil || *a.Literal != "x" {
		t.Fatalf("A: %+v", a)
	}
	if b := e.Set["B"]; b.Local != "https://api.zenify.test" || b.Peer != "contact-center-be" || b.Literal != nil {
		t.Fatalf("B: %+v", b)
	}
	if c := e.Set["C"]; c.Secret != "JWT_SECRET" {
		t.Fatalf("C: %+v", c)
	}
	if dd := e.Set["D"]; dd.LANPort != 3000 {
		t.Fatalf("D: %+v", dd)
	}
	if len(l.Needs) != 1 || len(l.Requires) != 1 || len(l.Install) != 1 || len(l.Rebuild) != 1 || l.InstallEnv[0] != "TASKFORCE_NPM_TOKEN" {
		t.Fatalf("lists: %+v", l)
	}
	if l.Migrate[0] != (MigrateStep{When: "no-table:users", Cmd: "npm run migrate"}) {
		t.Fatalf("migrate: %+v", l.Migrate)
	}
	r := l.Run[0]
	if r.Name != "web" || r.Cmd != "npx vite --port 5100" || r.Cwd != "." || r.Port != 5100 || r.Env["K"] != "V" || !r.Manual || r.Risk[0] != "writes-db" {
		t.Fatalf("run: %+v", r)
	}
}

func TestParseLocal_Absent(t *testing.T) {
	m, err := Parse([]byte(localManifest), "t")
	if err != nil {
		t.Fatal(err)
	}
	if m.Repos[1].Local != nil {
		t.Fatal("expected nil Local")
	}
}

func TestOverlay_LocalPortAndCmd(t *testing.T) {
	ov := filepath.Join(t.TempDir(), "ov.yaml")
	body := `repos:
  - name: contact-center-web
    local:
      domains:
        - {name: web, port: 5101}
      run:
        - {name: web, cmd: "npx vite --port 5101", port: 5101}
      env:
        set:
          A: "y"
          E: "new"
`
	if err := os.WriteFile(ov, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ParseWithOverlay([]byte(localManifest), "t", ov)
	if err != nil {
		t.Fatal(err)
	}
	l := m.Repos[0].Local
	if l.Domains[0].Port != 5101 || !l.Domains[0].Vite || l.Domains[0].Prefix != "/app" || len(l.Domains[0].Routes) != 1 {
		t.Fatalf("domain: %+v", l.Domains[0])
	}
	if l.Run[0].Cmd != "npx vite --port 5101" || l.Run[0].Port != 5101 || l.Run[0].Cwd != "." || !l.Run[0].Manual {
		t.Fatalf("run: %+v", l.Run[0])
	}
	if *l.Env.Set["A"].Literal != "y" || *l.Env.Set["E"].Literal != "new" || l.Env.Set["C"].Secret != "JWT_SECRET" || l.Env.File != ".env" {
		t.Fatalf("env: %+v", l.Env)
	}
}
