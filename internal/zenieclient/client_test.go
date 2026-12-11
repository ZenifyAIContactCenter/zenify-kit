package zenieclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/brokerclient"
)

func newTest(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"jwt-1","expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `","login":"octo","role":"dev"}`))
	})
	mux.HandleFunc("POST /mcp/zenie", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	b := &brokerclient.Client{URL: srv.URL, Home: t.TempDir(), GHToken: func(context.Context) (string, error) { return "gh", nil }}
	return New(b)
}

func result(text string, isErr bool) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}})
	return string(b)
}

func TestCallJSON(t *testing.T) {
	var gotAuth string
	var req struct {
		Method string `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(result(`{"machine_id":"m_1"}`, false)))
	})
	var out struct {
		MachineID string `json:"machine_id"`
	}
	if err := c.Call(context.Background(), "seat_register", map[string]any{"name": "box"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.MachineID != "m_1" || gotAuth != "Bearer jwt-1" {
		t.Fatalf("out=%+v auth=%q", out, gotAuth)
	}
	if req.Method != "tools/call" || req.Params.Name != "seat_register" || req.Params.Arguments["name"] != "box" {
		t.Fatalf("request = %+v", req)
	}
}

func TestCallSSE(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(": zenie is working\n\n: keepalive\n\n: keepalive\n\n: keepalive\n\n"))
		_, _ = w.Write([]byte("event: message\ndata: " + result(`{"job":null}`, false) + "\n\n"))
	})
	var out struct {
		Job any `json:"job"`
	}
	if err := c.Call(context.Background(), "job_wait", map[string]any{"timeout_s": 900}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Job != nil {
		t.Fatalf("job = %v", out.Job)
	}
}

func TestCallToolError(t *testing.T) {
	cases := map[string]string{
		"stale_run: job đã fallback":   "stale_run",
		"machine_auth: secret sai":     "machine_auth",
		"seat_limit: đủ 3 máy":         "seat_limit",
		"bad_report: report quá lớn":   "bad_report",
		"name phải có 1 tới 60 ký tự.": "",
	}
	for text, code := range cases {
		c := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(result(text, true)))
		})
		err := c.Call(context.Background(), "x", nil, nil)
		var te *ToolError
		if !errors.As(err, &te) {
			t.Fatalf("%q: err = %v", text, err)
		}
		if te.Code != code || te.Message != text {
			t.Errorf("%q: code=%q message=%q", text, te.Code, te.Message)
		}
	}
}

func TestCallHTTPErrorAndRPCError(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "nope", http.StatusBadGateway) })
	err := c.Call(context.Background(), "x", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v", err)
	}
	c = newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Unknown tool: x"}}`))
	})
	err = c.Call(context.Background(), "x", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Unknown tool") {
		t.Fatalf("err = %v", err)
	}
}

func TestCallHonoursContext(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(": keepalive\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, "job_wait", nil, nil); err == nil {
		t.Fatal("want a context error")
	}
	if c.HTTP.Timeout != 0 {
		t.Fatalf("Client.Timeout = %v, a long poll must rely on ctx", c.HTTP.Timeout)
	}
}
