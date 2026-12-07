package cli

import (
	"slices"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// FR-10.4: every seed account becomes an entry on the seed tenant and seed
// password; the roles the seed lacks are named so deploy can warn.
func TestEnvAccounts_SeedRolesAndMissing(t *testing.T) {
	w := infra.Workspace{Seed: infra.WorkspaceSeed{
		Tenant: "zenifytest", Password: "Seed-pass1!",
		Accounts: []infra.SeedAccount{
			{Role: "administrator", Email: "admin@zenifytest.example"},
			{Role: "agent", Email: "agent-01@zenifytest.example"},
			{Role: "agent", Email: "agent-02@zenifytest.example"},
			{Role: "sale", Email: "sale-01@zenifytest.example"},
		},
	}}
	got, missing := envAccounts(w)
	if len(got) != 3 {
		t.Fatalf("roles = %d, want administrator, agent, sale", len(got))
	}
	if got["agent"].Email != "agent-01@zenifytest.example" {
		t.Errorf("agent = %s, want the first agent account", got["agent"].Email)
	}
	for r, a := range got {
		if a.Domain != "zenifytest" || a.Password != "Seed-pass1!" {
			t.Errorf("%s: domain %q, has seed password %v", r, a.Domain, a.Password == "Seed-pass1!")
		}
	}
	if want := []string{"supervisor", "team_leader", "sale_team_leader"}; !slices.Equal(missing, want) {
		t.Errorf("missing = %v, want %v", missing, want)
	}
}
