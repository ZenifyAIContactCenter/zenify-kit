package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/api"
	bre2e "github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/e2e"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// account is one role's entry of the env accounts file, the format
// ZNF_E2E_ACCOUNTS_FILE (fileLookup) reads.
type account struct {
	Domain   string `json:"domain"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// tmpPasswordSuffix keeps a random temporary password inside be's
// PASSWORD_PATTERN (upper, lower, digit, symbol).
const tmpPasswordSuffix = "Aa1!"

const tmpPasswordAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// tmpPassword is 20 random alphanumerics plus tmpPasswordSuffix (24 characters).
func tmpPassword() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = tmpPasswordAlphabet[int(b[i])%len(tmpPasswordAlphabet)]
	}
	return string(b) + tmpPasswordSuffix, nil
}

// ensureRoleUser makes email log in with password: a login that works is
// left alone; only ErrBadPassword moves on to find-or-create, an admin reset
// to a temporary password and the user's own change to password. Errors name
// the step and never carry a password.
func ensureRoleUser(ctx context.Context, app bre2e.App, email, role, password string) error {
	_, err := app.Login(ctx, email, password)
	if err == nil {
		return nil
	}
	if !errors.Is(err, bre2e.ErrBadPassword) {
		return fmt.Errorf("login: %w", err)
	}
	id, found, err := app.FindUser(ctx, email)
	if err != nil {
		return fmt.Errorf("find user: %w", err)
	}
	if !found {
		if id, err = app.CreateUser(ctx, "E2E "+role, email, role); err != nil {
			return fmt.Errorf("create user: %w", err)
		}
	}
	tmp, err := tmpPassword()
	if err != nil {
		return fmt.Errorf("temporary password: %w", err)
	}
	if err := app.ResetPassword(ctx, id, tmp); err != nil {
		return fmt.Errorf("reset password: %w", err)
	}
	tok, err := app.Login(ctx, email, tmp)
	if err != nil {
		return fmt.Errorf("login after reset: %w", err)
	}
	if err := app.ChangePassword(ctx, tok, tmp, password); err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	return nil
}

// ensureEnvAccounts returns an account per role: the seed accounts as they
// are, and, when seed.tenantId/groupId are set, every other api.E2ERoles role
// as e2e-<role>@<tenant>.zenify.local on the seed password, created if needed.
func ensureEnvAccounts(ctx context.Context, app bre2e.App, w infra.Workspace) (map[string]account, error) {
	out := map[string]account{}
	for _, a := range w.Accounts() {
		if _, ok := out[a.Role]; !ok {
			out[a.Role] = account{Domain: a.Tenant, Email: a.Email, Password: a.Password}
		}
	}
	if w.Seed.TenantID == "" || w.Seed.GroupID == "" {
		return out, nil
	}
	for _, role := range api.E2ERoles {
		if _, ok := out[role]; ok {
			continue
		}
		email := "e2e-" + role + "@" + w.Seed.Tenant + ".zenify.local"
		if err := ensureRoleUser(ctx, app, email, role, w.Seed.Password); err != nil {
			return nil, fmt.Errorf("role %s: %w", role, err)
		}
		out[role] = account{Domain: w.Seed.Tenant, Email: email, Password: w.Seed.Password}
	}
	return out, nil
}
