package manifest

import (
	"strings"
	"testing"

	kit "github.com/ZenifyAIContactCenter/zenify-kit"
)

func TestParseOpenBao(t *testing.T) {
	const base = `org: o
repos:
  - name: a
`
	valid := map[string]string{
		"namespace": "bao-ns", "service": "bao-svc", "port": "8201", "appNamespace": "apps",
		"instanceSuffix": "-stg", "kvMount": "kv", "kvPrefix": "team/stg", "uiUser": "someone",
	}
	doc := func(field, value string) []byte {
		s := base + "openbao:\n"
		for k, v := range valid {
			if k == field {
				v = value
			}
			s += "  " + k + ": " + v + "\n"
		}
		return []byte(s)
	}

	t.Run("valid section", func(t *testing.T) {
		m, err := Parse(doc("", ""), "test")
		if err != nil {
			t.Fatal(err)
		}
		want := OpenBao{
			Namespace: "bao-ns", Service: "bao-svc", Port: 8201, AppNamespace: "apps",
			InstanceSuffix: "-stg", KVMount: "kv", KVPrefix: "team/stg", UIUser: "someone",
		}
		if m.OpenBao == nil || *m.OpenBao != want {
			t.Fatalf("OpenBao = %+v, want %+v", m.OpenBao, want)
		}
	})

	cases := []struct {
		name, field, value, wantErr string
	}{
		{"port zero", "port", "0", "openbao.port"},
		{"port too high", "port", "65536", "openbao.port"},
		{"bad namespace", "namespace", "Bad_NS", "openbao.namespace"},
		{"service with flag shape", "service", `"--all"`, "openbao.service"},
		{"bad app namespace", "appNamespace", `""`, "openbao.appNamespace"},
		{"bad suffix", "instanceSuffix", `"_X"`, "openbao.instanceSuffix"},
		{"empty suffix allowed", "instanceSuffix", `""`, ""},
		{"empty kvMount", "kvMount", `""`, "openbao.kvMount"},
		{"leading slash prefix", "kvPrefix", "/staging", "openbao.kvPrefix"},
		{"empty uiUser", "uiUser", `""`, "openbao.uiUser"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(doc(c.field, c.value), "test")
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}

	t.Run("no section", func(t *testing.T) {
		m, err := Parse([]byte(base), "test")
		if err != nil {
			t.Fatal(err)
		}
		if m.OpenBao != nil {
			t.Fatalf("OpenBao = %+v, want nil", m.OpenBao)
		}
	})
}

func TestEmbeddedManifestOpenBao(t *testing.T) {
	m, err := Parse(kit.DefaultRepos, "embedded")
	if err != nil {
		t.Fatal(err)
	}
	if m.OpenBao == nil || m.OpenBao.Namespace != "openbao" {
		t.Fatalf("embedded OpenBao = %+v, want namespace openbao", m.OpenBao)
	}
}
