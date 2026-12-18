package bridge

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/events"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

const owner = 42

type sent struct {
	kind    string // html, text, edit, delete, typing
	text    string
	replyTo int64
	id      int64
}

type fakeTG struct {
	mu         sync.Mutex
	out        []sent
	updates    chan []telegram.Update
	next       int64
	rejectHTML bool
}

func (f *fakeTG) rec(s sent) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	s.id = f.next
	f.out = append(f.out, s)
	return f.next
}

func (f *fakeTG) GetUpdates(ctx context.Context, _ int64, _ time.Duration) ([]telegram.Update, error) {
	select {
	case u := <-f.updates:
		return u, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (f *fakeTG) SendHTML(_ context.Context, _ int64, t string, r int64) (int64, error) {
	if f.rejectHTML {
		return 0, &telegram.APIError{Method: "sendMessage", Code: 400, Description: "can't parse entities"}
	}
	return f.rec(sent{kind: "html", text: t, replyTo: r}), nil
}
func (f *fakeTG) SendText(_ context.Context, _ int64, t string, r int64) (int64, error) {
	return f.rec(sent{kind: "text", text: t, replyTo: r}), nil
}
func (f *fakeTG) EditText(_ context.Context, _, id int64, t string) error {
	f.rec(sent{kind: "edit", text: t, replyTo: id})
	return nil
}
func (f *fakeTG) Delete(_ context.Context, _, id int64) error {
	f.rec(sent{kind: "delete", replyTo: id})
	return nil
}
func (f *fakeTG) Typing(context.Context, int64) error { f.rec(sent{kind: "typing"}); return nil }
func (f *fakeTG) Download(_ context.Context, id, dir, name string) (string, error) {
	return dir + "/" + id + ".jpg", nil
}

func (f *fakeTG) all() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.out...)
}

// fakeAgent answers each Send with the events script returns for it.
type fakeAgent struct {
	b        *Bridge
	mu       sync.Mutex
	got      []string
	restarts int
	script   func(text string) []events.Event
	// stuck: Interrupt gets no answer
	stuck bool
}

func (a *fakeAgent) Interrupt() error {
	if a.stuck {
		return nil
	}
	go a.b.Event(events.Event{Kind: events.Result, Subtype: "error_during_execution", Result: &events.ResultInfo{IsError: true}})
	return nil
}

func (a *fakeAgent) Send(t string) error {
	a.mu.Lock()
	a.got = append(a.got, t)
	a.mu.Unlock()
	evs := a.script(t)
	go func() {
		for _, e := range evs {
			time.Sleep(5 * time.Millisecond)
			a.b.Event(e)
		}
	}()
	return nil
}
func (a *fakeAgent) New() error { return a.Send("/clear") }
func (a *fakeAgent) Restart() {
	a.mu.Lock()
	a.restarts++
	a.mu.Unlock()
	go a.b.Exited(errors.New("signal: terminated"), time.Second)
}
func (a *fakeAgent) WaitReady(context.Context) error { return nil }

type memStore struct{ n int64 }

func (m *memStore) Offset() int64           { return m.n }
func (m *memStore) SetOffset(n int64) error { m.n = n; return nil }

func result(text string, isErr bool) events.Event {
	return events.Event{Kind: events.Result, Result: &events.ResultInfo{Text: text, IsError: isErr}}
}

type env struct {
	tg     *fakeTG
	ag     *fakeAgent
	b      *Bridge
	alerts chan string
	reload bool
	upd    int64
}

func setup(t *testing.T, script func(string) []events.Event) *env {
	e := &env{tg: &fakeTG{updates: make(chan []telegram.Update, 10)}, alerts: make(chan string, 10)}
	e.ag = &fakeAgent{script: script}
	e.b = New(Config{TG: e.tg, Agent: e.ag, Store: &memStore{}, Owner: owner, InboxDir: "/inbox",
		Reload: func() bool {
			if e.reload {
				go e.b.Exited(errors.New("signal: terminated"), time.Second)
			}
			return e.reload
		},
		Alert: func(topic, text string) { e.alerts <- topic + ": " + text }})
	e.b.typingEvery, e.b.statusEvery = 20*time.Millisecond, 20*time.Millisecond
	e.ag.b = e.b
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return e
}

func (e *env) send(from int64, text string) int64 {
	e.upd++
	m := &telegram.Message{MessageID: 100 + e.upd, Text: text}
	m.Chat.ID = from
	m.From = &struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}{ID: from}
	e.tg.updates <- []telegram.Update{{UpdateID: e.upd, Message: m}}
	return m.MessageID
}

// waitFor polls until ok returns true for the messages sent so far.
func (e *env) waitFor(t *testing.T, what string, ok func([]sent) bool) []sent {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out := e.tg.all(); ok(out) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; sent: %+v", what, e.tg.all())
	return nil
}

func has(kind, sub string) func([]sent) bool {
	return func(out []sent) bool {
		for _, s := range out {
			if s.kind == kind && strings.Contains(s.text, sub) {
				return true
			}
		}
		return false
	}
}

func TestAnswerIsFormattedReply(t *testing.T) {
	e := setup(t, func(string) []events.Event { return []events.Event{result("**done**", false)} })
	id := e.send(owner, "hello")
	out := e.waitFor(t, "answer", has("html", "<b>done</b>"))
	for _, s := range out {
		if s.kind == "html" && s.replyTo != id {
			t.Fatalf("answer not a reply to %d: %+v", id, s)
		}
	}
	if e.ag.got[0] != "hello" {
		t.Fatalf("agent got %q", e.ag.got)
	}
}

func TestHTMLRejectedFallsBackToPlain(t *testing.T) {
	e := setup(t, func(string) []events.Event { return []events.Event{result("a <b> c", false)} })
	e.tg.rejectHTML = true
	e.send(owner, "x")
	e.waitFor(t, "plain answer", has("text", "a <b> c"))
}

func TestStrangerIgnored(t *testing.T) {
	e := setup(t, func(string) []events.Event { return []events.Event{result("secret", false)} })
	e.send(999, "hi")
	e.send(owner, "real")
	e.waitFor(t, "owner answer", has("html", "secret"))
	e.ag.mu.Lock()
	defer e.ag.mu.Unlock()
	if len(e.ag.got) != 1 || e.ag.got[0] != "real" {
		t.Fatalf("agent got %q", e.ag.got)
	}
}

func TestQueueInOrder(t *testing.T) {
	e := setup(t, func(t string) []events.Event {
		return []events.Event{{Kind: events.ToolUse, Tool: "Bash", ToolInput: map[string]any{"command": "sleep 1"}}, result("re: "+t, false)}
	})
	e.send(owner, "one")
	e.send(owner, "two")
	e.send(owner, "three")
	out := e.waitFor(t, "three answers", has("html", "re: three"))
	var order []string
	for _, s := range out {
		if s.kind == "html" {
			order = append(order, s.text)
		}
	}
	if strings.Join(order, ",") != "re: one,re: two,re: three" {
		t.Fatalf("order %q", order)
	}
}

func TestStatusShownThenDeleted(t *testing.T) {
	e := setup(t, func(string) []events.Event {
		return []events.Event{
			{Kind: events.ToolUse, Tool: "Bash", ToolInput: map[string]any{"command": "ls -la\nmore"}},
			{Kind: events.ToolUse, Tool: "Read", ToolInput: map[string]any{"file_path": "/x/y/notes.md"}},
			result("ok", false),
		}
	})
	e.send(owner, "go")
	out := e.waitFor(t, "answer", has("html", "ok"))
	var status int64
	for _, s := range out {
		if s.kind == "text" && strings.HasPrefix(s.text, "⏳ Running: ls -la …") {
			status = s.id
		}
	}
	if status == 0 {
		t.Fatalf("no status message: %+v", out)
	}
	deleted := false
	for _, s := range out {
		if s.kind == "delete" && s.replyTo == status {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("status not deleted: %+v", out)
	}
}

func TestNewCommand(t *testing.T) {
	e := setup(t, func(string) []events.Event {
		return []events.Event{{Kind: events.Reset}, result("", false)}
	})
	e.send(owner, "/new")
	e.waitFor(t, "new note", has("text", "fresh conversation"))
	if e.ag.got[0] != "/clear" {
		t.Fatalf("agent got %q", e.ag.got)
	}
}

func TestBadKeyPausesAtFirstRetry(t *testing.T) {
	e := setup(t, func(string) []events.Event {
		return []events.Event{{Kind: events.Retry, Retry: &events.RetryInfo{Attempt: 1, ErrorStatus: 401, Error: "authentication_failed"}}}
	})
	e.send(owner, "hi")
	e.waitFor(t, "bad key note", has("text", "rejected the API key"))
	if e.ag.restarts != 1 {
		t.Fatalf("restarts %d", e.ag.restarts)
	}
	// while paused, messages get a note and do not reach the agent
	e.send(owner, "still there?")
	e.waitFor(t, "paused note", has("text", "⏸ The agent is paused"))
	e.ag.mu.Lock()
	n := len(e.ag.got)
	e.ag.mu.Unlock()
	if n != 1 {
		t.Fatalf("agent got %d messages while paused", n)
	}
	// a new key: the next message goes through
	e.ag.script = func(string) []events.Event { return []events.Event{result("back", false)} }
	e.reload = true
	e.send(owner, "and now?")
	e.waitFor(t, "answer after new key", has("html", "back"))
	select {
	case a := <-e.alerts:
		t.Fatalf("asked-for restarts must not alert: %s", a)
	default:
	}
}

func TestRateLimitRetryIsNotFatal(t *testing.T) {
	e := setup(t, func(string) []events.Event {
		return []events.Event{
			{Kind: events.Retry, Retry: &events.RetryInfo{Attempt: 1, ErrorStatus: 429}},
			result("fine", false),
		}
	})
	e.send(owner, "x")
	e.waitFor(t, "answer", has("html", "fine"))
	if e.ag.restarts != 0 {
		t.Fatal("429 must not restart")
	}
}

func TestErrorResult(t *testing.T) {
	e := setup(t, func(string) []events.Event { return []events.Event{result("API Error: 503", true)} })
	e.send(owner, "x")
	e.waitFor(t, "error note", has("text", "could not finish: API Error: 503"))
}

func TestCrashMidTurnAndIdle(t *testing.T) {
	e := setup(t, func(string) []events.Event { return nil })
	e.send(owner, "x")
	time.Sleep(50 * time.Millisecond)
	e.b.Exited(errors.New("exit status 1"), time.Minute)
	e.waitFor(t, "crash note", has("text", "stopped while working on this (exit status 1)"))
	// a crash between turns alerts through the rate-limited notifier
	e.b.Exited(errors.New("exit status 2"), time.Minute)
	select {
	case a := <-e.alerts:
		if !strings.HasPrefix(a, "agent-restart: ") {
			t.Fatalf("alert %q", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no idle alert")
	}
}

func TestPhotoPrompt(t *testing.T) {
	e := setup(t, func(string) []events.Event { return []events.Event{result("nice", false)} })
	e.upd++
	m := &telegram.Message{MessageID: 7, Caption: "what is this?", Photo: []telegram.PhotoSize{{FileID: "small"}, {FileID: "big"}}}
	m.Chat.ID = owner
	m.From = &struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}{ID: owner}
	e.tg.updates <- []telegram.Update{{UpdateID: e.upd, Message: m}}
	e.waitFor(t, "answer", has("html", "nice"))
	if want := "[The owner sent a photo, saved at /inbox/big.jpg]\nwhat is this?"; e.ag.got[0] != want {
		t.Fatalf("prompt %q", e.ag.got[0])
	}
}

// The recorded bad-key session (10 retries over about 3 minutes) pauses the
// bridge at the first retry.
func TestRecordedBadKey(t *testing.T) {
	f, err := os.Open("../../testdata/streamjson/bad-key.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recorded []events.Event
	events.Read(f, func(e events.Event) bool { recorded = append(recorded, e); return true })
	e := setup(t, func(string) []events.Event { return recorded })
	start := time.Now()
	e.send(owner, "say hi")
	e.waitFor(t, "bad key note", has("text", "rejected the API key (401)"))
	if e.ag.restarts != 1 {
		t.Fatalf("restarts %d", e.ag.restarts)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v; must not wait for the retries", d)
	}
}

func TestNoReply(t *testing.T) {
	e := setup(t, func(t string) []events.Event {
		if t == "react only" {
			return []events.Event{result(" NO_REPLY\n", false)}
		}
		return []events.Event{result("visible", false)}
	})
	e.send(owner, "react only")
	e.send(owner, "then talk")
	out := e.waitFor(t, "second answer", has("html", "visible"))
	for _, s := range out {
		if (s.kind == "html" || s.kind == "text") && s.text != "visible" {
			t.Fatalf("NO_REPLY turn sent %+v", s)
		}
	}
}

func TestAbortMidTurnDropsQueue(t *testing.T) {
	e := setup(t, func(t string) []events.Event { return nil }) // turns never finish by themselves
	e.send(owner, "long job")
	time.Sleep(50 * time.Millisecond)
	e.send(owner, "queued 1")
	e.send(owner, "queued 2")
	time.Sleep(50 * time.Millisecond)
	e.send(owner, "/abort")
	e.waitFor(t, "abort note", has("text", "Dropped 2 waiting messages"))
	e.waitFor(t, "stopped", has("text", "🛑 Stopped."))
	time.Sleep(100 * time.Millisecond)
	e.ag.mu.Lock()
	defer e.ag.mu.Unlock()
	if len(e.ag.got) != 1 || e.ag.restarts != 0 {
		t.Fatalf("agent got %q, restarts %d", e.ag.got, e.ag.restarts)
	}
}

func TestAbortStuckRestarts(t *testing.T) {
	e := setup(t, func(t string) []events.Event { return nil })
	e.b.abortWait = 50 * time.Millisecond
	e.ag.stuck = true
	e.send(owner, "long job")
	time.Sleep(50 * time.Millisecond)
	e.send(owner, "/abort")
	e.waitFor(t, "restart note", has("text", "did not stop within 10 seconds"))
	if e.ag.restarts != 1 {
		t.Fatalf("restarts %d", e.ag.restarts)
	}
	// the restart must not also report a crash
	time.Sleep(100 * time.Millisecond)
	for _, s := range e.tg.all() {
		if strings.Contains(s.text, "stopped while working") {
			t.Fatalf("crash note after abort: %+v", s)
		}
	}
	select {
	case a := <-e.alerts:
		t.Fatalf("alert after abort: %s", a)
	default:
	}
}

func TestAbortIdle(t *testing.T) {
	e := setup(t, func(string) []events.Event { return nil })
	e.send(owner, "/abort")
	e.waitFor(t, "idle note", has("text", "Nothing is running."))
}
