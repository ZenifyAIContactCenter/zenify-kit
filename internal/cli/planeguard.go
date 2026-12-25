package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// planeToolPrefix is the Claude Code tool-name prefix of the zenify-plane MCP
// server registered by `zenify up`.
const planeToolPrefix = "mcp__zenify-plane__"

// planeReadActions are the Plane MCP `action` values that only read, taken
// from the tool table in the Plane MCP README. Every other action (and an
// unknown or missing one) writes or might, so it asks.
var planeReadActions = map[string]bool{
	"list": true, "list_archived": true, "retrieve": true, "retrieve_by_identifier": true,
	"search": true, "count": true, "me": true, "list_workspace": true, "list_project": true,
	"list_roles": true, "retrieve_role": true, "list_workitems": true, "list_pages": true,
	"search_pages": true, "list_members": true, "list_projects": true, "list_points": true,
	"list_options": true, "retrieve_option": true, "list_definitions": true,
	"list_workitem_pages": true, "get_values": true, "get_value": true, "get_features": true,
	"get_changelog": true, "worklog_summary": true, "read": true, "download_url": true,
}

// planeGuardDecision returns "allow" for a read-only Plane MCP call. In
// readOnly mode every other call is denied. In the default mode a workitem
// create/update carrying a non-empty state is denied when its project is one
// Zenie moves, or cannot be determined (fail closed); everything else asks.
// The second result is the deny reason, empty for any other decision. lookup
// maps a project id to its identifier. get_pql_reference takes no action and
// only reads.
func planeGuardDecision(tool, action string, hasAction bool, input map[string]json.RawMessage, readOnly bool, lookup func(projectID string) (string, error)) (string, string) {
	isRead := planeReadActions[action] && hasAction
	if !hasAction && tool == planeToolPrefix+"get_pql_reference" {
		isRead = true
	}
	if isRead {
		return "allow", ""
	}
	if readOnly {
		return "deny", planeReadOnlyReason
	}
	if hasAction && tool == planeToolPrefix+"workitem" && (action == "create" || action == "update") {
		// Any state value other than null or "" counts, whatever its JSON type.
		if raw, ok := input["state"]; ok {
			if v := strings.TrimSpace(string(raw)); v != "null" && v != `""` {
				if reason := planeStateDenyReason(input["project_id"], lookup); reason != "" {
					return "deny", reason
				}
			}
		}
	}
	return "ask", ""
}

// planeUUIDRe is the only project_id shape put into a request URL.
var planeUUIDRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// planeStateDenyReason says why a state write on the project rawID is denied,
// or "" when Zenie does not move that project's state.
func planeStateDenyReason(rawID json.RawMessage, lookup func(string) (string, error)) string {
	var id string
	if json.Unmarshal(rawID, &id) != nil || !planeUUIDRe.MatchString(id) {
		return planeProjectUnknownReason
	}
	identifier, err := lookup(id)
	if err != nil || identifier == "" {
		return planeProjectUnknownReason
	}
	if slices.ContainsFunc(planeKeys(nil), func(k string) bool { return strings.EqualFold(k, identifier) }) {
		return planeStateReason
	}
	return ""
}

// planeLookupTimeout bounds the project lookup; a var so tests can shorten it.
var planeLookupTimeout = 5 * time.Second

// planeProjectIdentifier is the hook's project lookup; a var so tests can stub it.
var planeProjectIdentifier = lookupPlaneProjectIdentifier

// lookupPlaneProjectIdentifier asks Plane, with the developer's PAT, for the
// identifier of one project. The workspace is resolved like plane-mcp does.
func lookupPlaneProjectIdentifier(projectID string) (string, error) {
	cwd, _ := os.Getwd()
	ws, _, ok := resolveWorkspace(cwd, "", os.Getenv, os.UserHomeDir)
	if !ok {
		return "", errors.New("no workspace")
	}
	conn, err := planeConnect(ws)
	if err != nil {
		return "", err
	}
	if conn == nil {
		return "", errors.New("no Plane in the manifest or no PAT")
	}
	ctx, cancel := context.WithTimeout(context.Background(), planeLookupTimeout)
	defer cancel()
	var project struct {
		Identifier string `json:"identifier"`
	}
	path := "/workspaces/" + url.PathEscape(conn.ws) + "/projects/" + url.PathEscape(projectID) + "/"
	if err := conn.api(ctx).do(http.MethodGet, path, nil, &project); err != nil {
		return "", err
	}
	return project.Identifier, nil
}

type planeGuardPayload struct {
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}

// planeAskOut is the ask decision printed when a Plane tool's input cannot be read.
const planeAskOut = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"Plane: không đọc được tham số, hỏi bạn trước"}}` + "\n" //znf:allow-lang

// planeDenyReadOut is the deny decision printed in read mode when a Plane
// tool's input cannot be read.
const planeDenyReadOut = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Plane: chế độ chỉ đọc, không đọc được tham số. Cần ghi thì chạy zenify await handoff hoặc gắn nhãn needs-human"}}` + "\n" //znf:allow-lang

// The deny reasons for a blocked write: read mode, a state Zenie moves, and a
// state whose project could not be determined.
const (
	planeReadOnlyReason       = "Plane: chế độ chỉ đọc, không được ghi. Cần ghi thì chạy zenify await handoff hoặc gắn nhãn needs-human"                                                                                    //znf:allow-lang
	planeStateReason          = "Plane: state do Zenie chuyển, không đặt state qua MCP Plane. Dùng mcp__zenify-zenie__item_move (key, to) nếu Zenie đã bật: Zenie kiểm tra trạng thái rồi đồng bộ Plane"                    //znf:allow-lang
	planeProjectUnknownReason = "Plane: không xác định được project của việc này (thiếu project_id hoặc không gọi được Plane) nên không đặt state. Bạn thử lại sau; với việc ZEN/OPS thì dùng mcp__zenify-zenie__item_move" //znf:allow-lang
)

// runPlaneGuard is the plane-guard PreToolUse hook. It always returns 0: a
// decision is printed as hookSpecificOutput JSON. Input whose tool_name cannot
// be read, or a non-Plane tool, prints nothing (the harness's normal prompt).
// Once the tool is known to be Plane, every later failure (undecodable
// tool_input, a panic) prints ask, so bypassPermissions never runs it unprompted.
func runPlaneGuard(stdin io.Reader, stdout io.Writer) (code int) {
	isPlane := false
	mode := strings.TrimSpace(os.Getenv("ZENIFY_PLANE_GUARD"))
	readOnly := strings.EqualFold(mode, "read")
	// write mode is a personal opt-in (set in the user's own settings env): a
	// write that would ask runs without the prompt. A denied state write stays
	// denied and an unreadable input still asks.
	writeMode := strings.EqualFold(mode, "write")
	failOut := planeAskOut
	if readOnly {
		failOut = planeDenyReadOut
	}
	defer func() {
		if r := recover(); r != nil {
			if isPlane {
				_, _ = io.WriteString(stdout, failOut)
			}
			code = 0
		}
	}()
	raw, err := io.ReadAll(stdin)
	var p planeGuardPayload
	if err != nil || json.Unmarshal(raw, &p) != nil {
		if readOnly {
			_, _ = io.WriteString(stdout, failOut)
		}
		return 0
	}
	if !strings.HasPrefix(p.ToolName, planeToolPrefix) {
		return 0
	}
	isPlane = true
	var input map[string]json.RawMessage
	if len(p.ToolInput) > 0 && json.Unmarshal(p.ToolInput, &input) != nil {
		_, _ = io.WriteString(stdout, failOut)
		return 0
	}
	var action string
	rawAction, hasAction := input["action"]
	if hasAction && json.Unmarshal(rawAction, &action) != nil {
		action, hasAction = "", true // non-string action: unknown, asks
	}
	decision, denyReason := planeGuardDecision(p.ToolName, action, hasAction, input, readOnly, planeProjectIdentifier)
	reason := "Plane: chỉ đọc" //znf:allow-lang
	switch {
	case decision == "ask" && writeMode:
		decision = "allow"
		reason = "Plane: ZENIFY_PLANE_GUARD=write, ghi không hỏi" //znf:allow-lang
	case decision == "ask":
		reason = strings.Join(strings.Fields("Plane: "+p.ToolName+" "+action), " ") + " ghi bằng tài khoản của bạn" //znf:allow-lang
	case decision == "deny":
		reason = denyReason
	}
	out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       decision,
		"permissionDecisionReason": reason,
	}})
	if err != nil {
		_, _ = io.WriteString(stdout, failOut)
		return 0
	}
	_, _ = stdout.Write(append(out, '\n'))
	return 0
}
