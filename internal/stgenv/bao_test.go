package stgenv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	testPassword = "p4ss-never-shown"
	testToken    = "tok-fresh"
	readOK       = `{"data":{"data":{"DB_URL":"x","KEY":"y"},"metadata":{"version":7}}}`
)

// fakeBao accepts only testToken on KV routes and testPassword on login.
type fakeBao struct {
	logins  int
	tokens  []string // X-Vault-Token of each KV request
	urls    []string
	bodies  []string // bodies of KV writes
	deny    bool     // every KV request answers 403
	status  int
	payload string
}

func (f *fakeBao) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.urls = append(f.urls, r.URL.String())
	body, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodPost && r.URL.Path == "/v1/auth/userpass/login/dev1" {
		f.logins++
		var in struct{ Password string }
		if err := json.Unmarshal(body, &in); err != nil || in.Password != testPassword {
			w.WriteHeader(http.StatusBadRequest)
			// a hostile server echoing the input must not reach the error
			_, _ = io.WriteString(w, `{"errors":["invalid password `+in.Password+`"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"auth":{"client_token":"`+testToken+`"}}`)
		return
	}
	tok := r.Header.Get("X-Vault-Token")
	f.tokens = append(f.tokens, tok)
	if r.URL.Path != "/v1/env/data/staging/app" {
		w.WriteHeader(http.StatusTeapot)
		return
	}
	if f.deny || tok != testToken {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"errors":["permission denied"]}`)
		return
	}
	if r.Method == http.MethodPost {
		f.bodies = append(f.bodies, string(body))
	}
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.payload)
}

func newTestBao(t *testing.T, f *fakeBao, cached, password string) (*Bao, *int) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	file := filepath.Join(t.TempDir(), "state", "token")
	if cached != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(cached), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	asked := new(int)
	return &Bao{
		Base: srv.URL, TokenFile: file, User: "dev1",
		AskPassword: func(string) (string, error) { *asked++; return password, nil },
		IsTTY:       func() bool { return true },
	}, asked
}

func read(b *Bao) (map[string]string, int, error) {
	return b.Read(context.Background(), "env", "staging/app")
}

func TestBaoReadWithCachedTokenDoesNotAsk(t *testing.T) {
	f := &fakeBao{status: 200, payload: readOK}
	b, asked := newTestBao(t, f, testToken+"\n", testPassword)
	data, version, err := read(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"DB_URL": "x", "KEY": "y"}; !reflect.DeepEqual(data, want) || version != 7 {
		t.Fatalf("got %v v%d", data, version)
	}
	if *asked != 0 || f.logins != 0 {
		t.Fatalf("asked %d, logins %d", *asked, f.logins)
	}
}

func TestBaoExpiredTokenLogsInOnceAndCachesIt(t *testing.T) {
	for name, cached := range map[string]string{"expired": "tok-old", "missing": ""} {
		t.Run(name, func(t *testing.T) {
			f := &fakeBao{status: 200, payload: readOK}
			b, asked := newTestBao(t, f, cached, testPassword)
			if _, v, err := read(b); err != nil || v != 7 {
				t.Fatalf("v%d err %v", v, err)
			}
			if *asked != 1 || f.logins != 1 {
				t.Fatalf("asked %d, logins %d", *asked, f.logins)
			}
			got, err := os.ReadFile(b.TokenFile)
			if err != nil || string(got) != testToken {
				t.Fatalf("token file %q, %v", got, err)
			}
			st, err := os.Stat(b.TokenFile)
			if err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("token file mode %v, %v", st.Mode(), err)
			}
			if strings.Contains(strings.Join(f.urls, " "), testPassword) {
				t.Fatal("password in URL")
			}
		})
	}
}

func TestBaoFreshTokenStillForbidden(t *testing.T) {
	f := &fakeBao{deny: true}
	b, asked := newTestBao(t, f, "tok-old", testPassword)
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "user dev1 has no access to env/staging/app") {
		t.Fatalf("err %v", err)
	}
	if *asked != 1 || f.logins != 1 || len(f.tokens) != 2 {
		t.Fatalf("asked %d, logins %d, requests %d", *asked, f.logins, len(f.tokens))
	}
	if strings.Contains(err.Error(), testPassword) || strings.Contains(err.Error(), testToken) {
		t.Fatal("secret in error")
	}
}

func TestBaoWrongPassword(t *testing.T) {
	const wrong = "wrong-pw-never-shown"
	f := &fakeBao{}
	b, _ := newTestBao(t, f, "", wrong)
	_, _, err := read(b)
	if err == nil || strings.Contains(err.Error(), wrong) {
		t.Fatalf("err %v", err)
	}
	for _, want := range []string{"invalid password", "check the user name and password"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err %v lacks %q", err, want)
		}
	}
	if _, statErr := os.Stat(b.TokenFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("token file written: %v", statErr)
	}
}

func TestBaoLoginNeedsTerminal(t *testing.T) {
	f := &fakeBao{}
	b, asked := newTestBao(t, f, "", testPassword)
	b.IsTTY = func() bool { return false }
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "run it once in a terminal") {
		t.Fatalf("err %v", err)
	}
	if *asked != 0 || f.logins != 0 {
		t.Fatalf("asked %d, logins %d", *asked, f.logins)
	}
}

func TestBaoWriteSendsCASAndMapsConflict(t *testing.T) {
	f := &fakeBao{status: 400, payload: `{"errors":["check-and-set parameter did not match the current version"]}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	err := b.Write(context.Background(), "env", "staging/app", map[string]string{"KEY": "v"}, 4)
	if !errors.Is(err, ErrCAS) {
		t.Fatalf("err %v", err)
	}
	var sent, want any
	if err := json.Unmarshal([]byte(f.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(`{"options":{"cas":4},"data":{"KEY":"v"}}`), &want)
	if !reflect.DeepEqual(sent, want) {
		t.Fatalf("body %s", f.bodies[0])
	}
}

// cas 0 means "create only": it must be sent, not omitted.
func TestBaoWriteAfterLoginResendsBody(t *testing.T) {
	f := &fakeBao{status: 200, payload: `{"data":{"version":1}}`}
	b, _ := newTestBao(t, f, "tok-old", testPassword)
	if err := b.Write(context.Background(), "env", "staging/app", map[string]string{"KEY": "v"}, 0); err != nil {
		t.Fatal(err)
	}
	if len(f.bodies) != 1 || !strings.Contains(f.bodies[0], `"cas":0`) || !strings.Contains(f.bodies[0], `"KEY":"v"`) {
		t.Fatalf("bodies %v", f.bodies)
	}
}

func TestBaoReadNotFound(t *testing.T) {
	f := &fakeBao{status: 404, payload: `{"errors":["no handler for route"]}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	_, _, err := read(b)
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "no handler for route") {
		t.Fatalf("err %v", err)
	}
}

// A silently dropped or coerced field would be lost on the next write.
func TestBaoReadRejectsNonStringField(t *testing.T) {
	f := &fakeBao{status: 200, payload: `{"data":{"data":{"PORT":3000},"metadata":{"version":1}}}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "PORT") || strings.Contains(err.Error(), "3000") {
		t.Fatalf("err %v", err)
	}
}

// Following a redirect would carry the token to another host.
func TestBaoDoesNotFollowRedirects(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(other.Close)
	f := &fakeBao{status: http.StatusTemporaryRedirect}
	b, _ := newTestBao(t, f, testToken, testPassword)
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(srv.Close)
	b.Base = srv.URL
	_, _, err := read(b)
	if err == nil || hits != 0 {
		t.Fatalf("err %v, hits %d", err, hits)
	}
	host := strings.TrimPrefix(other.URL, "http://")
	if !strings.Contains(err.Error(), "redirects are not followed") || !strings.Contains(err.Error(), host) {
		t.Fatalf("err %v", err)
	}
}

func TestBaoReadFailureShowsServerMessageWithoutToken(t *testing.T) {
	f := &fakeBao{status: 500, payload: `{"errors":["internal error","bad token ` + testToken + `"]}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "internal error") {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("token in error")
	}
}

func TestBaoWriteFailureShowsServerMessageWithoutSecrets(t *testing.T) {
	// the short value is part of the long one: redacting it first would leak the rest
	const short, long = "s3cr3t", "s3cr3t-and-the-tail"
	f := &fakeBao{status: 400, payload: `{"errors":["invalid request: ` + long + ` ` + short + ` ` + testToken + `"]}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	err := b.Write(context.Background(), "env", "staging/app", map[string]string{"A": short, "B": long, "EMPTY": ""}, 1)
	if err == nil || errors.Is(err, ErrCAS) || !strings.Contains(err.Error(), "invalid request") {
		t.Fatalf("err %v", err)
	}
	for _, secret := range []string{short, "and-the-tail", testToken} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("secret %q in %v", secret, err)
		}
	}
}

// An echoed secret cut by truncation must not survive as a fragment.
func TestBaoServerMessageIsBoundedAndRedactedFirst(t *testing.T) {
	f := &fakeBao{status: 500, payload: `{"errors":["` + strings.Repeat("a", 295) + testToken + strings.Repeat("b", 5000) + `"]}`}
	b, _ := newTestBao(t, f, testToken, testPassword)
	_, _, err := read(b)
	if err == nil || len(err.Error()) > 400 || strings.Contains(err.Error(), "tok-") {
		t.Fatalf("err %v", err)
	}
}

// A sealed server is not a wrong password.
func TestBaoLoginServerErrorHasNoPasswordHint(t *testing.T) {
	b, _ := newTestBao(t, &fakeBao{}, "", testPassword)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"errors":["Vault is sealed"]}`)
	}))
	t.Cleanup(srv.Close)
	b.Base = srv.URL
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "Vault is sealed") || strings.Contains(err.Error(), "check the user name") {
		t.Fatalf("err %v", err)
	}
}

func TestBaoRefusedTokenWithoutTerminalSaysSo(t *testing.T) {
	b, _ := newTestBao(t, &fakeBao{}, "tok-old", testPassword)
	b.IsTTY = func() bool { return false }
	_, _, err := read(b)
	if err == nil || !strings.Contains(err.Error(), "cached token was refused") || !strings.Contains(err.Error(), "run it once in a terminal") {
		t.Fatalf("err %v", err)
	}
}
