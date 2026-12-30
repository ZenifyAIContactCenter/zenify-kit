package stgenv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// ErrNotFound means the secret does not exist; ErrCAS means it changed since
// the version the write was based on.
var (
	ErrNotFound = errors.New("secret not found")
	ErrCAS      = errors.New("secret changed since it was read (check-and-set mismatch)")
)

const (
	maxResponse    = 4 << 20
	requestTimeout = 30 * time.Second
	maxDetail      = 300 // bytes of server messages kept in an error
)

// Bao is a client for the KV v2 engine of the staging OpenBao. It logs in with
// userpass when the cached token is missing or refused.
type Bao struct {
	Base        string
	HTTP        *http.Client
	TokenFile   string
	User        string
	AskPassword func(prompt string) (string, error)
	IsTTY       func() bool
}

type baoResponse struct {
	status  int
	body    []byte
	secrets []string // what was sent and must not be echoed into an error
}

// Read returns the fields of mount/path and the version they belong to.
func (b *Bao) Read(ctx context.Context, mount, path string) (data map[string]string, version int, err error) {
	res, err := b.call(ctx, http.MethodGet, mount, path, nil)
	if err != nil {
		return nil, 0, err
	}
	if res.status == http.StatusNotFound {
		return nil, 0, exitcode.New(exitcode.Fail, fmt.Errorf("%s/%s: %w%s", mount, path, ErrNotFound, res.detail()))
	}
	if res.status != http.StatusOK {
		return nil, 0, statusError("read "+mount+"/"+path, res)
	}
	var out struct {
		Data struct {
			Data     map[string]any `json:"data"`
			Metadata struct {
				Version int `json:"version"`
			} `json:"metadata"`
		} `json:"data"`
	}
	// the decode error is dropped on purpose: it can quote secret values
	if json.Unmarshal(res.body, &out) != nil || out.Data.Data == nil || out.Data.Metadata.Version < 1 {
		return nil, 0, exitcode.New(exitcode.Fail, fmt.Errorf("read %s/%s: unexpected response from OpenBao", mount, path))
	}
	data = make(map[string]string, len(out.Data.Data))
	for name, v := range out.Data.Data {
		s, ok := v.(string)
		if !ok {
			return nil, 0, exitcode.New(exitcode.Fail, fmt.Errorf("read %s/%s: field %s is not a string", mount, path, name))
		}
		data[name] = s
	}
	return data, out.Data.Metadata.Version, nil
}

// Write replaces the fields of mount/path if its current version is cas; cas 0
// writes only when the secret does not exist.
func (b *Bao) Write(ctx context.Context, mount, path string, data map[string]string, cas int) error {
	body, err := json.Marshal(map[string]any{"options": map[string]int{"cas": cas}, "data": data})
	if err != nil {
		return exitcode.New(exitcode.Fail, fmt.Errorf("write %s/%s: encode: %w", mount, path, err))
	}
	res, err := b.call(ctx, http.MethodPost, mount, path, body)
	if err != nil {
		return err
	}
	if res.status == http.StatusOK || res.status == http.StatusNoContent {
		return nil
	}
	for _, msg := range serverErrors(res.body) {
		if strings.Contains(msg, "check-and-set") {
			return exitcode.New(exitcode.Fail, fmt.Errorf("write %s/%s: %w", mount, path, ErrCAS))
		}
	}
	for _, v := range data {
		res.secrets = append(res.secrets, v)
	}
	return statusError("write "+mount+"/"+path, res)
}

// call sends a KV request with the cached token, logging in at most once.
func (b *Bao) call(ctx context.Context, method, mount, path string, body []byte) (baoResponse, error) {
	target := "/v1/" + mount + "/data/" + path
	token, err := b.cachedToken()
	if err != nil {
		return baoResponse{}, err
	}
	refused := token != ""
	if token != "" {
		res, err := b.send(ctx, method, target, token, body)
		if err != nil || res.status != http.StatusForbidden {
			return res, err
		}
	}
	if token, err = b.login(ctx, refused); err != nil {
		return baoResponse{}, err
	}
	res, err := b.send(ctx, method, target, token, body)
	if err == nil && res.status == http.StatusForbidden {
		err = exitcode.New(exitcode.Fail, fmt.Errorf("user %s has no access to %s/%s", b.User, mount, path))
	}
	return res, err
}

func (b *Bao) cachedToken() (string, error) {
	raw, err := os.ReadFile(b.TokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("read OpenBao token cache: %w", err))
	}
	return strings.TrimSpace(string(raw)), nil
}

// login exchanges the password for a token and caches it. refused says a cached
// token was turned down.
func (b *Bao) login(ctx context.Context, refused bool) (string, error) {
	if b.IsTTY == nil || !b.IsTTY() || b.AskPassword == nil {
		why := ""
		if refused {
			why = " (the cached token was refused)"
		}
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("OpenBao login needed for user %s%s: run it once in a terminal", b.User, why))
	}
	password, err := b.AskPassword(fmt.Sprintf("OpenBao password for %s: ", b.User))
	if err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("read OpenBao password: %w", err))
	}
	body, err := json.Marshal(map[string]string{"password": password})
	if err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao login: encode: %w", err))
	}
	res, err := b.send(ctx, http.MethodPost, "/v1/auth/userpass/login/"+url.PathEscape(b.User), "", body)
	if err != nil {
		return "", err
	}
	if res.status != http.StatusOK {
		res.secrets = []string{password}
		hint := ""
		if res.status == http.StatusBadRequest || res.status == http.StatusForbidden {
			hint = ", check the user name and password"
		}
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao login failed for user %s: HTTP %d%s%s", b.User, res.status, res.detail(), hint))
	}
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if json.Unmarshal(res.body, &out) != nil || out.Auth.ClientToken == "" {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao login for user %s: response carries no token", b.User))
	}
	if err := writeToken(b.TokenFile, out.Auth.ClientToken); err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("cache OpenBao token: %w", err))
	}
	return out.Auth.ClientToken, nil
}

// writeToken replaces file through a temp file, so the token is never in a file
// with a wider mode than 0600.
func writeToken(file, token string) (err error) {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".token-*") // created 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rmErr := os.Remove(tmp.Name()); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				err = errors.Join(err, rmErr)
			}
		}
	}()
	_, werr := tmp.WriteString(token)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func (b *Bao) send(ctx context.Context, method, target, token string, body []byte) (baoResponse, error) {
	req, err := http.NewRequestWithContext(ctx, method, b.Base+target, bytes.NewReader(body))
	if err != nil {
		return baoResponse{}, exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao request: %w", err))
	}
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	client := http.Client{Timeout: requestTimeout}
	if b.HTTP != nil {
		client = *b.HTTP
	}
	// a redirect would carry the token or password to another host
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return baoResponse{}, exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao request: %w", err))
	}
	defer func() { _ = resp.Body.Close() }() // read-only body, fully consumed below
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		to := "an unnamed location"
		if u, err := resp.Location(); err == nil {
			to = u.Host // host only: the rest of the URL is not needed
		}
		return baoResponse{}, exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao redirected to %s (HTTP %d): redirects are not followed", to, resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return baoResponse{}, exitcode.New(exitcode.Fail, fmt.Errorf("read OpenBao response: %w", err))
	}
	if len(raw) > maxResponse {
		return baoResponse{}, exitcode.New(exitcode.Fail, fmt.Errorf("OpenBao response larger than %d bytes", maxResponse))
	}
	return baoResponse{status: resp.StatusCode, body: raw, secrets: []string{token}}, nil
}

// serverErrors returns the errors array of an OpenBao reply, nil if the body is
// not one.
func serverErrors(body []byte) []string {
	var out struct {
		Errors []string `json:"errors"`
	}
	if json.Unmarshal(body, &out) != nil {
		return nil
	}
	return out.Errors
}

// detail returns the server messages as an error suffix, with the secrets
// removed and then truncated; empty if there are none.
func (r baoResponse) detail() string {
	msg := strings.Join(serverErrors(r.body), "; ")
	// longest first, so a secret inside another cannot leave a fragment of it
	secrets := slices.SortedFunc(slices.Values(r.secrets), func(a, b string) int { return len(b) - len(a) })
	for _, secret := range secrets {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "[redacted]")
		}
	}
	if len(msg) > maxDetail {
		msg = strings.ToValidUTF8(msg[:maxDetail], "") + "..."
	}
	if msg == "" {
		return ""
	}
	return ": " + msg
}

// statusError reports an unexpected status with what the server said.
func statusError(what string, res baoResponse) error {
	return exitcode.New(exitcode.Fail, fmt.Errorf("%s: OpenBao returned HTTP %d%s", what, res.status, res.detail()))
}
