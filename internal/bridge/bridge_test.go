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
	"github.com/kritzerenkrieg/tegoya/internal/openrouter"
	"github.com/kritzerenkrieg/tegoya/internal/setup"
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
func (a *fakeAgent) Running() bool                   { return true }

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

func newEnv(t *testing.T, script func(string) []events.Event) *env {
	e := &env{tg: &fakeTG{updates: make(chan []telegram.Update, 10)}, alerts: make(chan string, 10)}
	e.ag = &fakeAgent{script: script}
	e.b = New(Config{TG: e.tg, Agent: e.ag, Store: &memStore{}, Owner: owner, InboxDir: "/inbox",
		Reload: func() (bool, bool) {
			if e.reload {
				go e.b.Exited(errors.New("signal: terminated"), time.Second)
			}
			return e.reload, e.reload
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
	e := newEnv(t, func(string) []events.Event { return []events.Event{result("**done**", false)} })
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
	e := newEnv(t, func(string) []events.Event { return []events.Event{result("a <b> c", false)} })
	e.tg.rejectHTML = true
	e.send(owner, "x")
	e.waitFor(t, "plain answer", has("text", "a <b> c"))
}

func TestStrangerIgnored(t *testing.T) {
	e := newEnv(t, func(string) []events.Event { return []events.Event{result("secret", false)} })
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
	e := newEnv(t, func(t string) []events.Event {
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
	e := newEnv(t, func(string) []events.Event {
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
	e := newEnv(t, func(string) []events.Event {
		return []events.Event{{Kind: events.Reset}, result("", false)}
	})
	e.send(owner, "/new")
	e.waitFor(t, "new note", has("text", "fresh conversation"))
	if e.ag.got[0] != "/clear" {
		t.Fatalf("agent got %q", e.ag.got)
	}
}

func TestBadKeyPausesAtFirstRetry(t *testing.T) {
	e := newEnv(t, func(string) []events.Event {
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
	e := newEnv(t, func(string) []events.Event {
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
	e := newEnv(t, func(string) []events.Event { return []events.Event{result("API Error: 503", true)} })
	e.send(owner, "x")
	e.waitFor(t, "error note", has("text", "could not finish: API Error: 503"))
}

func TestCrashMidTurnAndIdle(t *testing.T) {
	e := newEnv(t, func(string) []events.Event { return nil })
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
	e := newEnv(t, func(string) []events.Event { return []events.Event{result("nice", false)} })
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
	e := newEnv(t, func(string) []events.Event { return recorded })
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
	e := newEnv(t, func(t string) []events.Event {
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
	e := newEnv(t, func(t string) []events.Event { return nil }) // turns never finish by themselves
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
	e := newEnv(t, func(t string) []events.Event { return nil })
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
	e := newEnv(t, func(string) []events.Event { return nil })
	e.send(owner, "/abort")
	e.waitFor(t, "idle note", has("text", "Nothing is running."))
}

// fakeSetup stands in for internal/setup.
type fakeSetup struct {
	mu         sync.Mutex
	armed      bool
	key        string // the right claim key
	provider   bool
	model      string
	keys       []string
	claudeOn   bool
	claudeWait bool
}

func (f *fakeSetup) Armed() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.armed }
func (f *fakeSetup) Claim(_ int64, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.armed && key == f.key {
		f.armed = false
		return true, nil
	}
	return false, nil
}
func (f *fakeSetup) HasProvider() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.provider }
func (f *fakeSetup) SetKey(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	if strings.Contains(key, "bad") {
		return "", openrouter.ErrRejected
	}
	f.provider = true
	return "$5.00 of a $5.00 limit left", nil
}
func (f *fakeSetup) Model() string       { return f.model }
func (f *fakeSetup) ClaudeEnabled() bool { return f.claudeOn }
func (f *fakeSetup) PendingClaude() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.claudeWait }
func (f *fakeSetup) StartClaude(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claudeWait = true
	return "https://claude.ai/oauth/authorize?x=1", nil
}
func (f *fakeSetup) FinishClaude(_ context.Context, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claudeWait = false
	if code != "good-code" {
		return errors.New("OAuth error: Invalid code")
	}
	f.provider = true
	return nil
}
func (f *fakeSetup) SetModel(_ context.Context, id string) error {
	if id == "nope/x" {
		return setup.ErrUnknownModel
	}
	f.model = id
	return nil
}

// test keys are built, so no literal in the source looks like a real key
var goodKey = "sk-or-v1-" + strings.Repeat("a1", 15)

// setupEnv starts a bridge with no owner and no provider.
func setupEnv(t *testing.T, fs *fakeSetup) *env {
	e := &env{tg: &fakeTG{updates: make(chan []telegram.Update, 10)}, alerts: make(chan string, 10)}
	e.ag = &fakeAgent{script: func(t string) []events.Event { return []events.Event{result("hi from agent", false)} }}
	e.b = New(Config{TG: e.tg, Agent: e.ag, Store: &memStore{}, Owner: 0, InboxDir: "/inbox", Setup: fs,
		Reload: func() (bool, bool) { return true, false }})
	e.b.typingEvery, e.b.statusEvery = 20*time.Millisecond, 20*time.Millisecond
	e.ag.b = e.b
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return e
}

func deleted(out []sent, id int64) bool {
	for _, s := range out {
		if s.kind == "delete" && s.replyTo == id {
			return true
		}
	}
	return false
}

func TestClaimThenKeyThenChat(t *testing.T) {
	fs := &fakeSetup{armed: true, key: "apple banana cherry dog"}
	e := setupEnv(t, fs)
	// a stranger without the key: nothing
	e.send(555, "hello?")
	// a wrong key: deleted, no answer
	wrong := e.send(owner, "/login pear plum fig kiwi")
	e.waitFor(t, "wrong key deleted", func(o []sent) bool { return deleted(o, wrong) })
	// the right key
	right := e.send(owner, "/login apple banana cherry dog")
	out := e.waitFor(t, "claimed", has("text", "You are now the owner"))
	if !deleted(out, right) {
		t.Fatal("claim message not deleted")
	}
	// chatting before a key: asked for the key, the agent gets nothing
	e.send(owner, "what can you do?")
	e.waitFor(t, "asked for key", has("text", "Send your OpenRouter API key first"))
	// a rejected key
	bad := e.send(owner, "sk-or-v1-bad"+strings.Repeat("b2", 12))
	e.waitFor(t, "rejected", has("text", "OpenRouter rejected that key"))
	// the good key
	k := e.send(owner, goodKey)
	out = e.waitFor(t, "ready", has("text", "The agent is ready"))
	if !deleted(out, k) || !deleted(out, bad) {
		t.Fatal("key messages not deleted")
	}
	for _, s := range out {
		if strings.Contains(s.text, goodKey) || strings.Contains(s.text, strings.Repeat("b2", 12)) || strings.Contains(s.text, "banana") {
			t.Fatalf("a secret was echoed: %+v", s)
		}
	}
	e.send(owner, "hello agent")
	e.waitFor(t, "answer", has("html", "hi from agent"))
	e.ag.mu.Lock()
	defer e.ag.mu.Unlock()
	for _, g := range e.ag.got {
		if strings.Contains(g, "sk-or-") || strings.Contains(g, "apple") {
			t.Fatalf("a secret reached the agent: %q", g)
		}
	}
}

func TestKeyNeverReachesAgent(t *testing.T) {
	fs := &fakeSetup{provider: true}
	e := setupEnv(t, fs)
	e.b.ownerID = owner
	e.send(owner, "/login "+goodKey)
	e.waitFor(t, "saved", has("text", "Key saved"))
	e.send(owner, "  "+goodKey+"  ")
	e.waitFor(t, "second ready", func(o []sent) bool {
		n := 0
		for _, s := range o {
			if strings.Contains(s.text, "Key saved") {
				n++
			}
		}
		return n == 2
	})
	if len(fs.keys) != 2 {
		t.Fatalf("keys %v", fs.keys)
	}
	e.ag.mu.Lock()
	defer e.ag.mu.Unlock()
	if len(e.ag.got) != 0 {
		t.Fatalf("agent got %q", e.ag.got)
	}
}

func TestModelCommand(t *testing.T) {
	fs := &fakeSetup{provider: true}
	e := setupEnv(t, fs)
	e.b.ownerID = owner
	e.send(owner, "/model")
	e.waitFor(t, "shows default", has("text", "Model: Claude Code's default"))
	e.send(owner, "/model nope/x")
	e.waitFor(t, "unknown", has("text", "OpenRouter has no model nope/x"))
	e.send(owner, "/model deepseek/x")
	e.waitFor(t, "set", has("text", "Model set to deepseek/x"))
	e.waitFor(t, "ready", has("text", "The agent is ready"))
	if fs.model != "deepseek/x" {
		t.Fatalf("model %q", fs.model)
	}
}

func TestStrangerCannotClaimWhenNotArmed(t *testing.T) {
	fs := &fakeSetup{provider: true}
	e := setupEnv(t, fs)
	e.b.ownerID = owner
	e.send(777, "/login apple banana cherry dog")
	e.send(owner, "/help")
	out := e.waitFor(t, "help", has("text", "/abort"))
	for _, s := range out {
		if s.kind == "delete" {
			t.Fatalf("deleted a stranger's message while not armed: %+v", s)
		}
	}
	if e.b.owner() != owner {
		t.Fatal("owner changed")
	}
}

func TestClaudeLoginHiddenByDefault(t *testing.T) {
	fs := &fakeSetup{}
	e := setupEnv(t, fs)
	e.b.ownerID = owner
	e.send(owner, "/login claude")
	e.waitFor(t, "not a key", has("text", "That is not an OpenRouter key"))
}

func TestClaudeLogin(t *testing.T) {
	fs := &fakeSetup{claudeOn: true}
	e := setupEnv(t, fs)
	e.b.ownerID = owner
	e.send(owner, "/login")
	e.waitFor(t, "offer", has("text", "/login claude"))
	e.send(owner, "/login claude")
	e.waitFor(t, "link", has("text", "https://claude.ai/oauth/authorize?x=1"))
	e.send(owner, "wrong-code")
	e.waitFor(t, "failed", has("text", "Claude login failed: OAuth error: Invalid code"))
	e.send(owner, "/login claude")
	time.Sleep(50 * time.Millisecond)
	c := e.send(owner, "good-code")
	out := e.waitFor(t, "ready", has("text", "The agent is ready"))
	if !deleted(out, c) {
		t.Fatal("code message not deleted")
	}
	e.ag.mu.Lock()
	defer e.ag.mu.Unlock()
	if len(e.ag.got) != 0 {
		t.Fatalf("the agent got %q", e.ag.got)
	}
}
