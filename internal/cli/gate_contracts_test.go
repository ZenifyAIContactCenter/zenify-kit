package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testRegistry = `version: 1
repo: svc
endpoints:
- method: POST
  path: /api/v1/bots/{bot_id}/run
  callers:
  - {repo: be, file: app/gw.js, line: 10}
  - {repo: web, file: src/x.ts, line: 3, called_as: "/api/v1/bots/${id}/run"}
- method: GET
  path: /api/v1/unused
  callers: []
redis:
- name: be-to-chat
  kind: pubsub
  redis: CHAT_REDIS_URL
  producer: {repo: svc, file: pub.py, line: "42,122"}
  consumers:
  - {repo: chatting, file: socket.js, line: "1065-1082"}
skills:
  action_enum: [update_ticket, custom]
  type_enum: [ticket]
  copies:
  - {repo: be, file: const.js, lines: "9-27"}
env:
- repo: be
  set: [SVC_TOKEN]
  source: {repo: be, file: gw.js, line: "221"}
`

func TestMatchContracts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.yaml")
	if err := os.WriteFile(path, []byte(testRegistry), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := readContractRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		term, kind string
		others     int
	}{
		{"/api/v1/bots/{}/run", "endpoint", 2}, // placeholder names are ignored
		{"post /api/v1/bots/", "endpoint", 2},
		{"/api/v1/unused", "endpoint", 0}, // registered with no caller is still a hit
		{"be-to-chat", "redis", 1},
		{"update_ticket", "skill", 1},
		{"SVC_TOKEN", "env", 1},
	}
	for _, c := range cases {
		hits := matchContracts("svc", reg, c.term)
		if len(hits) != 1 || hits[0].Kind != c.kind || len(hits[0].Others) != c.others {
			t.Errorf("%q: hits = %+v, want one %s hit with %d others", c.term, hits, c.kind, c.others)
		}
	}
	if hits := matchContracts("svc", reg, "/nope"); len(hits) != 0 {
		t.Errorf("unknown resource matched: %+v", hits)
	}
	if hits := matchContracts("svc", reg, "/api/v1/bots/42/run"); len(hits) != 0 {
		t.Errorf("literal path must not match a template: %+v", hits)
	}
	if hits := matchContracts("svc", reg, "/api/v1/bots/${id}/run"); len(hits) != 1 {
		t.Errorf("called_as lookup failed: %+v", hits)
	}
	if got := matchContracts("svc", reg, "/api/v1/bots")[0].Others[1]; !strings.Contains(got, "(as /api/v1/bots/${id}/run)") {
		t.Errorf("called_as lost: %q", got)
	}
}

func TestGateContractsUsesDeclaredRegistryAndFailsLoudlyWhenUnreadable(t *testing.T) {
	storeWithParticipants(t, "")
	ws := t.TempDir()
	mkRepo(t, ws, "svc", `{"abbrev":"s","gate":{"contracts":"contracts/registry.yaml"}}`)
	if err := os.MkdirAll(filepath.Join(ws, "svc", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	ps, err := gateParticipants(ws)
	if err != nil || len(ps) != 1 || ps[0].Name != "svc" || ps[0].Contracts != "contracts/registry.yaml" {
		t.Fatalf("a repo declaring gate.contracts must participate without sharedStore: %+v %v", ps, err)
	}
	if _, err := gateContracts(ws, "", "/api"); err == nil {
		t.Fatal("declared but missing registry must be an error, not an empty result")
	}
	if err := os.MkdirAll(filepath.Join(ws, "svc", "contracts"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "svc", "contracts", "registry.yaml"), []byte(testRegistry), 0o600); err != nil {
		t.Fatal(err)
	}
	hits, err := gateContracts(ws, "", "update_ticket")
	if err != nil || len(hits) != 1 || hits[0].Registry != "svc" {
		t.Fatalf("hits = %+v err = %v", hits, err)
	}
}

func TestGateContractsErrorsWhenNoRegistryRead(t *testing.T) {
	ws := t.TempDir()
	mkRepo(t, ws, "svc", `{"abbrev":"s"}`)
	if err := os.MkdirAll(filepath.Join(ws, "svc", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := gateContracts(ws, "", "/api"); err == nil {
		t.Fatal("no registry read must be an error, not an empty result")
	}
	bad := filepath.Join(ws, "empty.yaml")
	if err := os.WriteFile(bad, []byte("endpoint: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gateContracts(ws, bad, "/api"); err == nil {
		t.Fatal("mistyped registry must be an error")
	}
}

func TestGateParticipantsKeepsContractsOfStoreListedRepo(t *testing.T) {
	storeWithParticipants(t, `[{"name":"svc","accessPatterns":["x"],"dbAccessor":"db"}]`)
	ws := t.TempDir()
	mkRepo(t, ws, "svc", `{"abbrev":"s","gate":{"contracts":"c.yaml"}}`)
	ps, _ := gateParticipants(ws)
	if len(ps) != 1 || ps[0].Contracts != "c.yaml" || ps[0].DBAccessor != "db" {
		t.Fatalf("%+v", ps)
	}
}
