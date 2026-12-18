package events

import (
	"os"
	"strings"
	"testing"
)

func load(t *testing.T, name string) []Event {
	t.Helper()
	f, err := os.Open("../../testdata/streamjson/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var evs []Event
	if err := Read(f, func(e Event) bool { evs = append(evs, e); return true }); err != nil {
		t.Fatal(err)
	}
	return evs
}

func kinds(evs []Event, k Kind) []Event {
	var out []Event
	for _, e := range evs {
		if e.Kind == k {
			out = append(out, e)
		}
	}
	return out
}

func TestTwoTurns(t *testing.T) {
	evs := load(t, "normal-two-turns.jsonl")
	res := kinds(evs, Result)
	if len(res) != 2 || res[0].Result.Text != "ok" || res[1].Result.Text != "pelican" {
		t.Fatalf("results %+v", res)
	}
	for _, r := range res {
		if r.Result.IsError {
			t.Fatal("unexpected error result")
		}
	}
	inits := kinds(evs, Init)
	if len(inits) != 2 || inits[0].SessionID == "" || inits[0].SessionID != inits[1].SessionID {
		t.Fatalf("inits %+v", inits)
	}
	if !strings.HasPrefix(inits[0].Model, "deepseek/") {
		t.Fatalf("model %q", inits[0].Model)
	}
}

func TestToolUse(t *testing.T) {
	evs := load(t, "tool-use.jsonl")
	tools := kinds(evs, ToolUse)
	if len(tools) != 1 || tools[0].Tool != "Bash" {
		t.Fatalf("tools %+v", tools)
	}
	if cmd, _ := tools[0].ToolInput["command"].(string); !strings.Contains(cmd, "tegoya-fixture") {
		t.Fatalf("command %q", cmd)
	}
	if res := kinds(evs, Result); len(res) != 1 || res[0].Result.Text != "tegoya-fixture" {
		t.Fatalf("results %+v", res)
	}
}

func TestBadKey(t *testing.T) {
	evs := load(t, "bad-key.jsonl")
	retries := kinds(evs, Retry)
	if len(retries) != 10 {
		t.Fatalf("%d retries", len(retries))
	}
	r := retries[0].Retry
	if r.Attempt != 1 || r.ErrorStatus != 401 || r.Error != "authentication_failed" {
		t.Fatalf("retry %+v", r)
	}
	res := kinds(evs, Result)
	if len(res) != 1 || !res[0].Result.IsError || res[0].Subtype != "success" {
		t.Fatalf("result %+v (a failed turn still says success)", res)
	}
}

func TestLongAnswer(t *testing.T) {
	res := kinds(load(t, "long-answer.jsonl"), Result)
	if len(res) != 1 || len(res[0].Result.Text) < 4096 {
		t.Fatalf("want one result over 4096 bytes, got %d results", len(res))
	}
}

func TestClear(t *testing.T) {
	evs := load(t, "clear-mid-session.jsonl")
	if n := len(kinds(evs, Reset)); n != 1 {
		t.Fatalf("%d resets", n)
	}
	if n := len(kinds(evs, Result)); n != 3 {
		t.Fatalf("%d results", n)
	}
}

func TestIgnoresJunk(t *testing.T) {
	for _, l := range []string{"", "[claude-code:unrecognized_model] {}", "{not json", `{"type":"future_event","x":1}`} {
		evs := Parse([]byte(l))
		for _, e := range evs {
			if e.Kind != Other {
				t.Errorf("%q gave kind %v", l, e.Kind)
			}
		}
	}
}

func TestInitMCPServers(t *testing.T) {
	evs := Parse([]byte(`{"type":"system","subtype":"init","session_id":"s","model":"m","mcp_servers":[{"name":"tegoya","status":"connected"},{"name":"x","status":"failed"}]}`))
	if len(evs) != 1 || len(evs[0].MCP) != 2 || evs[0].MCP[0].Name != "tegoya" || evs[0].MCP[1].Status != "failed" {
		t.Fatalf("%+v", evs)
	}
}
