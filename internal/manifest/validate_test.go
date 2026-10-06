package manifest

import (
	"strings"
	"testing"
)

func lit(s string) EnvValue { return EnvValue{Literal: &s} }

// repoWith builds a repo with a single local block.
func repoWith(name string, l *Local) Repo { return Repo{Name: name, Local: l} }

func TestValidateLocal(t *testing.T) {
	secrets := []string{"JWT_SECRET"}
	services := []string{"mongodb", "mysql"}
	be := func() Repo {
		return repoWith("contact-center-be", &Local{
			Domains: []Domain{{Name: "api", Port: 3000}},
			Run:     []RunEntry{{Name: "be", Port: 3000}},
		})
	}

	cases := []struct {
		name  string
		repos []Repo
		want  []string // substrings that must all appear; empty = valid
	}{
		{"valid", []Repo{be(), repoWith("contact-center-web", &Local{
			Domains: []Domain{{Name: "web", Port: 5100, Routes: []Route{{Path: "/api", Port: 3000}}}},
			Env: &EnvSpec{Format: "dotenv", Set: map[string]EnvValue{
				"A": lit("x"),
				"B": {Local: "https://api.zenify.test", Peer: "contact-center-be"},
				"C": {Secret: "JWT_SECRET"},
				"D": {LANPort: 3000},
			}},
			Needs:   []string{"mongodb"},
			Migrate: []MigrateStep{{When: "always", Cmd: "x"}, {When: "no-table:users", Cmd: "y"}, {When: "has-table:t", Cmd: "z"}},
		})}, nil},
		{"no local", []Repo{{Name: "x"}}, nil},
		{"port zero is unset", []Repo{repoWith("a", &Local{Domains: []Domain{{Name: "a"}}})}, nil},
		{"port too high", []Repo{repoWith("a", &Local{Domains: []Domain{{Name: "a", Port: 70000}}})},
			[]string{"repo a: local.domains[0].port"}},
		{"negative run port", []Repo{repoWith("a", &Local{Run: []RunEntry{{Name: "r", Port: -1}}})},
			[]string{"repo a: local.run[0].port"}},
		{"peer unknown", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Local: "u", Peer: "not-a-repo"}}}})},
			[]string{"repo a: local.env.set.K", "not-a-repo"}},
		{"secret unknown", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Secret: "UNKNOWN"}}}})},
			[]string{"repo a: local.env.set.K", "UNKNOWN"}},
		{"needs unknown", []Repo{repoWith("a", &Local{Needs: []string{"nosuch"}})},
			[]string{"repo a: local.needs", "nosuch"}},
		{"duplicate domain names report both repos", []Repo{
			repoWith("a", &Local{Domains: []Domain{{Name: "web"}}}),
			repoWith("b", &Local{Domains: []Domain{{Name: "web"}}}),
		}, []string{"repo a: local.domains[0].name", "repo b: local.domains[0].name"}},
		{"duplicate port across repos (domain vs run)", []Repo{
			repoWith("a", &Local{Domains: []Domain{{Name: "a", Port: 4000}}}),
			repoWith("b", &Local{Run: []RunEntry{{Name: "r", Port: 4000}}}),
		}, []string{"repo a: local.domains[0].port", "repo b: local.run[0].port"}},
		{"same port in same repo is fine", []Repo{repoWith("a", &Local{
			Domains: []Domain{{Name: "a", Port: 4000}}, Run: []RunEntry{{Name: "r", Port: 4000}}})}, nil},
		{"route port is not counted", []Repo{
			repoWith("a", &Local{Domains: []Domain{{Name: "a", Port: 4000}}}),
			repoWith("b", &Local{Domains: []Domain{{Name: "b", Port: 5000, Routes: []Route{{Path: "/x", Port: 4000}}}}}),
		}, nil},
		{"env value with no kind", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{"K": {}}}})},
			[]string{"repo a: local.env.set.K"}},
		{"env value with two kinds", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Secret: "JWT_SECRET", LANPort: 3000}}}})},
			[]string{"repo a: local.env.set.K"}},
		{"literal plus secret", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Literal: strp("x"), Secret: "JWT_SECRET"}}}})},
			[]string{"repo a: local.env.set.K"}},
		{"local without peer", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Local: "u"}}}})},
			[]string{"repo a: local.env.set.K", "peer"}},
		{"peer without local", []Repo{repoWith("a", &Local{Env: &EnvSpec{Set: map[string]EnvValue{
			"K": {Peer: "a"}}}})},
			[]string{"repo a: local.env.set.K", "local"}},
		{"bad env format", []Repo{repoWith("a", &Local{Env: &EnvSpec{Format: "toml"}})},
			[]string{"repo a: local.env.format", "toml"}},
		{"bad migrate when", []Repo{repoWith("a", &Local{Migrate: []MigrateStep{{When: "sometimes"}}})},
			[]string{"repo a: local.migrate[0].when", "sometimes"}},
		{"migrate when with empty table", []Repo{repoWith("a", &Local{Migrate: []MigrateStep{{When: "no-table:"}}})},
			[]string{"repo a: local.migrate[0].when"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateLocal(&Manifest{Repos: c.repos}, secrets, services)
			if len(c.want) == 0 {
				if err != nil {
					t.Fatalf("want nil, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error containing %v, got nil", c.want)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q missing %q", err.Error(), w)
				}
			}
		})
	}
}

func strp(s string) *string { return &s }

// A non-numeric port never reaches ValidateLocal: the YAML decode rejects it.
func TestParse_NonNumericPortRejected(t *testing.T) {
	src := "org: acme\nrepos:\n  - name: a\n    local:\n      domains:\n        - {name: web, port: abc}\n"
	if _, err := Parse([]byte(src), "t"); err == nil {
		t.Fatal("want parse error for port: abc")
	}
}
