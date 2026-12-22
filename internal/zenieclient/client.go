// Package zenieclient calls zenie's MCP tools through the credential broker
// (<broker url>/mcp/zenie). zenie's endpoint is stateless Streamable HTTP: one
// JSON-RPC request per POST, no initialize handshake and no session id. A call
// that runs long answers as text/event-stream (": keepalive" comments, then one
// "event: message"), so a 900 s job_wait stays alive through the proxies.
package zenieclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/brokerclient"
)

// maxEventBytes caps one SSE event or JSON reply.
const maxEventBytes = 16 << 20

// Client is one zenie MCP endpoint behind a broker.
type Client struct {
	Broker *brokerclient.Client
	// BaseURL is the broker's URL; the endpoint is BaseURL + "/mcp/zenie".
	BaseURL string
	// HTTP has no Timeout: a long poll is bounded by the ctx of the call.
	HTTP *http.Client
}

// New returns a client for the broker b.
func New(b *brokerclient.Client) *Client {
	return &Client{Broker: b, BaseURL: strings.TrimRight(b.URL, "/"), HTTP: brokerclient.NewHTTPClient(0)}
}

// ToolError is a tool result with isError: set. Code is the lowercase prefix
// before the first ": " of the text (stale_run, machine_auth, seat_limit,
// bad_report, unknown_login), "" when the text has none.
type ToolError struct {
	Code    string
	Message string
}

func (e *ToolError) Error() string { return e.Message }

var codeRE = regexp.MustCompile(`^([a-z][a-z_]*): `)

type rpcReply struct {
	Result *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Call runs the MCP tool and decodes the JSON text it returns into out (nil
// ignores it). A tool that refuses returns *ToolError.
func (c *Client) Call(ctx context.Context, tool string, args any, out any) error {
	tok, err := c.Broker.Token(ctx)
	if err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/mcp/zenie", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if task, ok := brokerclient.TaskHeader(); ok {
		req.Header.Set(brokerclient.TaskHeaderName, task)
	}
	hc := c.HTTP
	if hc == nil {
		hc = brokerclient.NewHTTPClient(0)
	}
	resp, err := hc.Do(req) //nolint:gosec // G704 -- the broker URL comes from the trusted manifest
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("zenie %s: HTTP %d %s", tool, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var raw []byte
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, err = lastMessage(resp.Body)
	} else {
		raw, err = io.ReadAll(io.LimitReader(resp.Body, maxEventBytes))
	}
	if err != nil {
		return fmt.Errorf("zenie %s: %w", tool, err)
	}
	var r rpcReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("zenie %s: reply is not JSON-RPC: %w", tool, err)
	}
	if r.Error != nil {
		return fmt.Errorf("zenie %s: %s (code %d)", tool, r.Error.Message, r.Error.Code)
	}
	if r.Result == nil {
		return fmt.Errorf("zenie %s: reply has no result", tool)
	}
	var text string
	for _, ct := range r.Result.Content {
		if ct.Type == "text" {
			text += ct.Text
		}
	}
	if r.Result.IsError {
		te := &ToolError{Message: text}
		if m := codeRE.FindStringSubmatch(text); m != nil {
			te.Code = m[1]
		}
		return te
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("zenie %s: result is not the expected JSON: %w", tool, err)
	}
	return nil
}

// lastMessage reads an SSE stream and returns the data of its last event whose
// type is "message" (the default). Comment lines (": …") are keepalives.
func lastMessage(r io.Reader) ([]byte, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var last []byte
	var data []string
	event, size := "", 0
	flush := func() {
		if len(data) > 0 && (event == "" || event == "message") {
			last = []byte(strings.Join(data, "\n"))
		}
		data, event = nil, ""
	}
	for {
		line, err := br.ReadString('\n')
		if size += len(line); size > maxEventBytes {
			return nil, errors.New("event stream too large")
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[len("data:"):], " "))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				flush()
				break
			}
			return nil, err
		}
	}
	if last == nil {
		return nil, errors.New("event stream ended without a message")
	}
	return last, nil
}
