package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/api"
	bre2e "github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/e2e"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// fakeAccountApp is a hub/be stand-in: users maps email -> password, and
// every call is recorded as "Op arg…" (passwords are recorded too, so tests
// can check which password went where; they never leave the test).
type fakeAccountApp struct {
	users    map[string]string
	ids      map[string]string
	loginErr error // returned by every Login when set
	failOp   string
	calls    []string
}

func newFakeAccountApp() *fakeAccountApp {
	return &fakeAccountApp{users: map[string]string{}, ids: map[string]string{}}
}

func (f *fakeAccountApp) fail(op string) error {
	if f.failOp == op {
		return fmt.Errorf("be %s: status 500", op)
	}
	return nil
}

func (f *fakeAccountApp) Login(_ context.Context, email, password string) (string, error) {
	f.calls = append(f.calls, "Login "+email+" "+password)
	if f.loginErr != nil {
		return "", f.loginErr
	}
	if pw, ok := f.users[email]; !ok || pw != password {
		return "", bre2e.ErrBadPassword
	}
	return "tok-" + email, nil
}

func (f *fakeAccountApp) FindUser(_ context.Context, email string) (string, bool, error) {
	f.calls = append(f.calls, "FindUser "+email)
	id, ok := f.ids[email]
	return id, ok, nil
}

func (f *fakeAccountApp) CreateUser(_ context.Context, name, email, role string) (string, error) {
	f.calls = append(f.calls, "CreateUser "+name+" "+email+" "+role)
	if err := f.fail("CreateUser"); err != nil {
		return "", err
	}
	f.ids[email] = "id-" + email
	f.users[email] = ""
	return f.ids[email], nil
}

func (f *fakeAccountApp) ResetPassword(_ context.Context, id, password string) error {
	f.calls = append(f.calls, "ResetPassword "+id+" "+password)
	for email, uid := range f.ids {
		if uid == id {
			f.users[email] = password
		}
	}
	return nil
}

func (f *fakeAccountApp) ChangePassword(_ context.Context, tok, oldPassword, newPassword string) error {
	f.calls = append(f.calls, "ChangePassword "+tok+" "+oldPassword+" "+newPassword)
	email := strings.TrimPrefix(tok, "tok-")
	if f.users[email] != oldPassword {
		return errors.New("be change-password: error in reply")
	}
	f.users[email] = newPassword
	return nil
}

func (f *fakeAccountApp) ops() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = strings.Fields(c)[0]
	}
	return out
}

const testEmail = "e2e-sale@zenifytest.zenify.local"

// FR-10.4 / review focus 4: a role user that already logs in with the seed
// password is left alone, so a redeploy changes nothing.
func TestEnsureRoleUser_LoginOKDoesNothingElse(t *testing.T) {
	app := newFakeAccountApp()
	app.users[testEmail] = "Seed-pass1!"
	if err := ensureRoleUser(context.Background(), app, testEmail, "sale", "Seed-pass1!"); err != nil {
		t.Fatal(err)
	}
	if got := app.ops(); !slices.Equal(got, []string{"Login"}) {
		t.Errorf("calls = %v, want only Login", got)
	}
}

// A missing user is created with its role, reset to a temporary password,
// then moves itself to the seed password (be forces a change after a reset).
func TestEnsureRoleUser_MissingUserIsCreated(t *testing.T) {
	app := newFakeAccountApp()
	if err := ensureRoleUser(context.Background(), app, testEmail, "sale", "Seed-pass1!"); err != nil {
		t.Fatal(err)
	}
	want := []string{"Login", "FindUser", "CreateUser", "ResetPassword", "Login", "ChangePassword"}
	if got := app.ops(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if c := app.calls[2]; c != "CreateUser E2E sale "+testEmail+" sale" {
		t.Errorf("create = %q", c)
	}
	tmp := strings.Fields(app.calls[3])[2]
	if len(tmp) != 24 || tmp == "Seed-pass1!" {
		t.Errorf("temporary password %q: want 24 characters, not the seed password", tmp)
	}
	if c := app.calls[4]; c != "Login "+testEmail+" "+tmp {
		t.Errorf("login after reset = %q", c)
	}
	if c := app.calls[5]; c != "ChangePassword tok-"+testEmail+" "+tmp+" Seed-pass1!" {
		t.Errorf("change = %q", c)
	}
	if app.users[testEmail] != "Seed-pass1!" {
		t.Error("user does not end on the seed password")
	}
}

// A user that exists with another password is reset, never created twice.
func TestEnsureRoleUser_ExistingUserIsNotCreated(t *testing.T) {
	app := newFakeAccountApp()
	app.users[testEmail], app.ids[testEmail] = "old", "u1"
	if err := ensureRoleUser(context.Background(), app, testEmail, "sale", "Seed-pass1!"); err != nil {
		t.Fatal(err)
	}
	want := []string{"Login", "FindUser", "ResetPassword", "Login", "ChangePassword"}
	if got := app.ops(); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

// Review focus 5: a hub failure other than a wrong password (here 429) never
// leads to a reset; the error goes back to the caller.
func TestEnsureRoleUser_OtherLoginErrorStops(t *testing.T) {
	app := newFakeAccountApp()
	app.loginErr = errors.New("hub login: 429 too many requests")
	err := ensureRoleUser(context.Background(), app, testEmail, "sale", "Seed-pass1!")
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v, want the 429", err)
	}
	if got := app.ops(); !slices.Equal(got, []string{"Login"}) {
		t.Errorf("calls = %v, want no FindUser/ResetPassword", got)
	}
}

func accountsWorkspace(tenantID, groupID string) infra.Workspace {
	return infra.Workspace{Seed: infra.WorkspaceSeed{
		Tenant: "zenifytest", Password: "Seed-pass1!", TenantID: tenantID, GroupID: groupID,
		Accounts: []infra.SeedAccount{
			{Role: "administrator", Email: "admin@zenifytest.example"},
			{Role: "agent", Email: "agent-01@zenifytest.example"},
		},
	}}
}

// FR-10.4: every E2E role gets an account; seed roles come from the seed,
// the other four are created as e2e-<role>@<tenant>.zenify.local.
func TestEnsureEnvAccounts_AllRoles(t *testing.T) {
	app := newFakeAccountApp()
	got, err := ensureEnvAccounts(context.Background(), app, accountsWorkspace("aaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbb"))
	if err != nil {
		t.Fatal(err)
	}
	roles := make([]string, 0, len(got))
	for r := range got {
		roles = append(roles, r)
	}
	sort.Strings(roles)
	want := slices.Clone(api.E2ERoles)
	sort.Strings(want)
	if !slices.Equal(roles, want) {
		t.Fatalf("roles = %v, want %v", roles, want)
	}
	if got["sale"].Email != testEmail {
		t.Errorf("sale email = %s", got["sale"].Email)
	}
	if got["administrator"].Email != "admin@zenifytest.example" {
		t.Errorf("administrator email = %s", got["administrator"].Email)
	}
	for r, a := range got {
		if a.Password != "Seed-pass1!" || a.Domain != "zenifytest" {
			t.Errorf("%s: domain %q, password is the seed password: %v", r, a.Domain, a.Password == "Seed-pass1!")
		}
	}
	for _, c := range app.calls {
		if strings.HasPrefix(c, "CreateUser") && (strings.HasSuffix(c, " administrator") || strings.HasSuffix(c, " agent")) {
			t.Errorf("seed role created: %s", c)
		}
	}
}

// Without tenantId/groupId no user can be created: only the seed roles come back.
func TestEnsureEnvAccounts_NoTenantIDOnlySeedRoles(t *testing.T) {
	app := newFakeAccountApp()
	got, err := ensureEnvAccounts(context.Background(), app, accountsWorkspace("", ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["administrator"].Email == "" || got["agent"].Email == "" {
		t.Errorf("accounts = %v roles", len(got))
	}
	if len(app.calls) != 0 {
		t.Errorf("calls = %v, want none", app.ops())
	}
}

// The error names the role and the step, and the password never shows.
func TestEnsureEnvAccounts_ErrorNamesRoleAndStep(t *testing.T) {
	app := newFakeAccountApp()
	app.failOp = "CreateUser"
	_, err := ensureEnvAccounts(context.Background(), app, accountsWorkspace("aaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbb"))
	if err == nil {
		t.Fatal("want an error")
	}
	if msg := err.Error(); !strings.Contains(msg, "supervisor") || !strings.Contains(msg, "create user") || strings.Contains(msg, "Seed-pass1!") {
		t.Errorf("err = %v", err)
	}
}
