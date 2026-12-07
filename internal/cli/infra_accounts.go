package cli

import (
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/api"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// account is one role's entry of the env accounts file, the format
// ZNF_E2E_ACCOUNTS_FILE (fileLookup) reads.
type account struct {
	Domain   string `json:"domain"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// envAccounts maps each seed account's role to its login (the first account
// of a role wins) and lists the api.E2ERoles roles the seed has no account
// for, in api.E2ERoles order.
func envAccounts(w infra.Workspace) (map[string]account, []string) {
	out := map[string]account{}
	for _, a := range w.Accounts() {
		if _, ok := out[a.Role]; !ok {
			out[a.Role] = account{Domain: a.Tenant, Email: a.Email, Password: a.Password}
		}
	}
	var missing []string
	for _, role := range api.E2ERoles {
		if _, ok := out[role]; !ok {
			missing = append(missing, role)
		}
	}
	return out, missing
}
