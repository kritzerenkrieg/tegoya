// Package events reads Claude Code's headless stream-json output (A5).
//
// Unknown event types and fields are ignored rather than rejected, because
// Claude Code updates itself (C3) and may add new ones.
package events

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// Kind is what an event means to tegoya.
type Kind int

const (
	// Other is any event tegoya does not act on (thinking token counts, unknown types).
	Other Kind = iota
	// Init starts a conversation: SessionID and Model are set.
	Init
	// Text is assistant text: Text is set.
	Text
	// ToolUse is the agent calling a tool: Tool and ToolInput are set.
	ToolUse
	// Retry is Claude Code retrying a failed API call: Retry is set.
	Retry
	// Result ends a turn: Result is set.
	Result
	// Reset means the conversation was cleared (/clear).
	Reset
)

// Event is one decoded stream-json line.
type Event struct {
	Kind      Kind
	Type      string // raw "type"
	Subtype   string // raw "subtype"
	SessionID string
	Model     string
	Text      string
	Tool      string
	ToolInput map[string]any
	Retry     *RetryInfo
	Result    *ResultInfo
	// MCP lists the MCP servers and their status, on Init.
	MCP []MCPServer
}

// MCPServer is one MCP server as Claude Code reports it at init.
type MCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// RetryInfo comes from a system/api_retry event.
type RetryInfo struct {
	Attempt     int    `json:"attempt"`
	MaxRetries  int    `json:"max_retries"`
	DelayMS     int    `json:"retry_delay_ms"`
	ErrorStatus int    `json:"error_status"`
	Error       string `json:"error"`
}

// ResultInfo comes from a result event.
type ResultInfo struct {
	// IsError is the only reliable failure flag: a failed turn can still
	// have subtype "success" (testdata/streamjson/bad-key.jsonl).
	IsError    bool   `json:"is_error"`
	Text       string `json:"result"`
	NumTurns   int    `json:"num_turns"`
	DurationMS int64  `json:"duration_ms"`
}

type raw struct {
	Type       string      `json:"type"`
	Subtype    string      `json:"subtype"`
	SessionID  string      `json:"session_id"`
	Model      string      `json:"model"`
	MCPServers []MCPServer `json:"mcp_servers"`
	Message    *struct {
		Content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content"`
	} `json:"message"`
	RetryInfo
	ResultInfo
}

// Parse decodes one line into zero or more events: an assistant message can
// hold several text and tool_use blocks. A line that is not JSON gives none.
func Parse(line []byte) []Event {
	s := strings.TrimSpace(string(line))
	if !strings.HasPrefix(s, "{") {
		return nil
	}
	var r raw
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil
	}
	base := Event{Type: r.Type, Subtype: r.Subtype, SessionID: r.SessionID}
	switch {
	case r.Type == "system" && r.Subtype == "init":
		base.Kind, base.Model, base.MCP = Init, r.Model, r.MCPServers
	case r.Type == "system" && r.Subtype == "api_retry":
		ri := r.RetryInfo
		base.Kind, base.Retry = Retry, &ri
	case r.Type == "result":
		res := r.ResultInfo
		base.Kind, base.Result = Result, &res
	case r.Type == "conversation_reset":
		base.Kind = Reset
	case r.Type == "assistant" && r.Message != nil:
		var out []Event
		for _, c := range r.Message.Content {
			e := base
			switch c.Type {
			case "text":
				if strings.TrimSpace(c.Text) == "" {
					continue
				}
				e.Kind, e.Text = Text, c.Text
			case "tool_use":
				e.Kind, e.Tool, e.ToolInput = ToolUse, c.Name, c.Input
			default:
				continue
			}
			out = append(out, e)
		}
		return out
	}
	return []Event{base}
}

// Read sends every event from r to fn until r ends or fn returns false.
// Lines may be long (a long answer is one line), so the buffer grows to 64 MiB.
func Read(r io.Reader, fn func(Event) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		for _, e := range Parse(sc.Bytes()) {
			if !fn(e) {
				return nil
			}
		}
	}
	return sc.Err()
}
