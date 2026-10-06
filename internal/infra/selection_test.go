package infra

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

func testCatalog(t *testing.T) Catalog {
	t.Helper()
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func testManifest() *manifest.Manifest {
	return &manifest.Manifest{Org: "acme", Repos: []manifest.Repo{
		{Name: "contact-center-be", Local: &manifest.Local{Needs: []string{"mongodb", "mysql", "redis", "elasticsearch", "monstache"}}},
		{Name: "contact-center-web"},
		{Name: "sftp", Local: &manifest.Local{}},
	}}
}

func TestLoadCatalog(t *testing.T) {
	c := testCatalog(t)
	if want := []string{"JWT_SECRET", "LUMI_INTERNAL_TOKEN", "CCU_METRICS_TOKEN"}; !reflect.DeepEqual(c.Secrets, want) {
		t.Errorf("secrets = %v", c.Secrets)
	}
	s, _ := c.service("elasticsearch")
	if len(s.Domains) != 1 || s.Domains[0].Name != "es" || s.Domains[0].Port != 9200 {
		t.Errorf("es domain = %+v", s.Domains)
	}
}

func TestResolve(t *testing.T) {
	c := testCatalog(t)
	m := testManifest()
	def := []string{"caddy", "dns", "elasticsearch", "minio", "mongodb", "mysql", "redis"}
	tests := []struct {
		name       string
		want       Selection
		wantSvc    []string
		wantReason []Reason // must all be present
	}{
		{"default", DefaultSelection(c), def, nil},
		{"kafka-ui pulls kafka", Selection{Services: append(append([]string{}, def...), "kafka-ui")},
			append(append([]string{}, def...), "kafka", "kafka-ui"), []Reason{{"kafka", "kafka-ui"}}},
		{"repo be", Selection{Services: []string{"mongodb"}, Repos: []string{"contact-center-be"}},
			[]string{"caddy", "dns", "elasticsearch", "mongodb", "monstache", "mysql", "redis"},
			[]Reason{{"elasticsearch", "contact-center-be"}, {"monstache", "contact-center-be"}}},
		{"monstache two levels", Selection{Services: []string{"monstache"}},
			[]string{"caddy", "dns", "elasticsearch", "mongodb", "monstache", "mysql", "redis"},
			[]Reason{{"elasticsearch", "monstache"}, {"caddy", "required"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reasons, err := Resolve(c, m, tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Services, sortedUnique(tc.wantSvc)) {
				t.Errorf("services = %v, want %v", got.Services, sortedUnique(tc.wantSvc))
			}
			for _, r := range tc.wantReason {
				found := false
				for _, g := range reasons {
					found = found || g == r
				}
				if !found {
					t.Errorf("missing reason %+v in %+v", r, reasons)
				}
			}
		})
	}
	if got, _, _ := Resolve(c, m, DefaultSelection(c)); len(got.Services) != 7 {
		t.Errorf("default has %d services, want 7", len(got.Services))
	}
	if _, _, err := Resolve(c, m, Selection{Services: []string{"nosuch"}}); exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("unknown service: code=%d err=%v", exitcode.Code(err), err)
	}
	if _, _, err := Resolve(c, m, Selection{Repos: []string{"nosuch"}}); exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("unknown repo: code=%d err=%v", exitcode.Code(err), err)
	}
	bad := &manifest.Manifest{Org: "a", Repos: []manifest.Repo{{Name: "x", Local: &manifest.Local{Needs: []string{"nosuch"}}}}}
	if _, _, err := Resolve(c, bad, Selection{Repos: []string{"x"}}); err == nil || !strings.Contains(err.Error(), "nosuch") {
		t.Errorf("repo needing unknown service: %v", err)
	}
}

func TestResolve_DropsRepoWithoutLocal(t *testing.T) {
	c := testCatalog(t)
	got, reasons, err := Resolve(c, testManifest(), Selection{Repos: []string{"contact-center-web", "contact-center-be"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Repos, []string{"contact-center-be"}) {
		t.Errorf("repos = %v", got.Repos)
	}
	found := false
	for _, r := range reasons {
		found = found || r == Reason{Item: "contact-center-web", Because: "no local: block"}
	}
	if !found {
		t.Errorf("missing drop reason in %+v", reasons)
	}
}

func TestApplyFlags(t *testing.T) {
	c := testCatalog(t)
	got, err := ApplyFlags(DefaultSelection(c), []string{"kafka-ui"}, []string{"minio"}, c)
	if err != nil {
		t.Fatal(err)
	}
	has := func(n string) bool {
		for _, s := range got.Services {
			if s == n {
				return true
			}
		}
		return false
	}
	if !has("kafka-ui") || has("minio") || !has("elasticsearch") {
		t.Errorf("services = %v", got.Services)
	}
	_, err = ApplyFlags(DefaultSelection(c), nil, []string{"mongodb"}, c)
	if err == nil || exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("--without mongodb: err=%v code=%d", err, exitcode.Code(err))
	}
	_, err = ApplyFlags(DefaultSelection(c), []string{"nosuch"}, nil, c)
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("--with nosuch: code=%d", exitcode.Code(err))
	}
}

func TestParseAddArgs(t *testing.T) {
	c := testCatalog(t)
	m := testManifest()
	got, err := ParseAddArgs([]string{"kafka", "contact-center-be"}, c, m)
	if err != nil || !reflect.DeepEqual(got, Selection{Services: []string{"kafka"}, Repos: []string{"contact-center-be"}}) {
		t.Errorf("got %+v err %v", got, err)
	}
	for _, a := range []string{"contact-center-web", "repo:contact-center-web"} {
		_, err = ParseAddArgs([]string{a}, c, m)
		if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "repo contact-center-web has no local: block (nothing to set up locally)") {
			t.Errorf("%s without local: %v", a, err)
		}
	}
	for _, a := range []string{"svc:nosuch", "repo:nosuch"} {
		if _, err = ParseAddArgs([]string{a}, c, m); exitcode.Code(err) != exitcode.BadArgs {
			t.Errorf("%s: code=%d err=%v", a, exitcode.Code(err), err)
		}
	}
	if _, err := ParseAddArgs([]string{"sftp"}, c, m); err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "svc:sftp") {
		t.Errorf("ambiguous: %v", err)
	}
	got, err = ParseAddArgs([]string{"svc:sftp", "repo:sftp"}, c, m)
	if err != nil || !reflect.DeepEqual(got, Selection{Services: []string{"sftp"}, Repos: []string{"sftp"}}) {
		t.Errorf("prefixed: %+v %v", got, err)
	}
	_, err = ParseAddArgs([]string{"kafak"}, c, m)
	if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), `"kafka"`) {
		t.Errorf("typo: %v", err)
	}
	_, err = ParseAddArgs([]string{"nosuch"}, c, m)
	if err == nil || strings.Contains(err.Error(), "did you mean") {
		t.Errorf("far name must not suggest: %v", err)
	}
}

func TestState_RoundTrip_Mode0600(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := LoadState(dir); ok || err != nil {
		t.Fatalf("empty dir: ok=%v err=%v", ok, err)
	}
	want := Selection{Services: []string{"redis", "mongodb", "redis"}, Repos: []string{"contact-center-be"}}
	if err := SaveState(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadState(dir)
	if err != nil || !ok || !reflect.DeepEqual(got, Selection{Services: []string{"mongodb", "redis"}, Repos: []string{"contact-center-be"}}) {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	fi, err := os.Stat(filepath.Join(dir, "zenify-local.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
}
