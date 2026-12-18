package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/events"
)

// TestMain lets the test binary act as a fake claude: with FAKE_CLAUDE set it
// answers every user line with an init and a result event echoing the text,
// handles /clear, and exits on "crash".
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_CLAUDE") == "1" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

func fakeClaude() {
	sc := bufio.NewScanner(os.Stdin)
	session := fmt.Sprintf("s-%d", os.Getpid())
	for sc.Scan() {
		var in struct {
			Type      string
			RequestID string `json:"request_id"`
			Request   struct{ Subtype string }
			Message   struct{ Content string }
		}
		json.Unmarshal(sc.Bytes(), &in)
		if in.Type == "control_request" && in.Request.Subtype == "interrupt" {
			fmt.Printf(`{"type":"control_response","response":{"subtype":"success","request_id":%q}}`+"\n", in.RequestID)
			fmt.Printf(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"","session_id":%q}`+"\n", session)
			continue
		}
		text := in.Message.Content
		switch text {
		case "crash":
			os.Exit(3)
		case "/clear":
			fmt.Printf(`{"type":"conversation_reset","session_id":%q}`+"\n", session)
		}
		fmt.Printf(`{"type":"system","subtype":"init","session_id":%q,"model":"m"}`+"\n", session)
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"session_id":%q}`+"\n", "echo: "+text, session)
	}
}

type rec struct {
	mu    sync.Mutex
	evs   []events.Event
	exits []error
	got   chan events.Event
	exit  chan error
}

func newRec() *rec { return &rec{got: make(chan events.Event, 100), exit: make(chan error, 10)} }

func (r *rec) Event(e events.Event) {
	r.mu.Lock()
	r.evs = append(r.evs, e)
	r.mu.Unlock()
	r.got <- e
}

func (r *rec) Exited(err error, _ time.Duration) { r.exit <- err }

func (r *rec) nextResult(t *testing.T) events.Event {
	t.Helper()
	for {
		select {
		case e := <-r.got:
			if e.Kind == events.Result {
				return e
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no result")
		}
	}
}

func start(t *testing.T) (*Runner, *rec) {
	exe, _ := os.Executable()
	h := newRec()
	r := New(Config{Bin: exe, Dir: t.TempDir(), Env: append(os.Environ(), "FAKE_CLAUDE=1")}, h, nil)
	r.minWait, r.maxWait = 10*time.Millisecond, 50*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	wctx, wc := context.WithTimeout(ctx, 10*time.Second)
	defer wc()
	if err := r.WaitReady(wctx); err != nil {
		t.Fatal(err)
	}
	return r, h
}

func TestSendAndResult(t *testing.T) {
	r, h := start(t)
	if err := r.Send("hello"); err != nil {
		t.Fatal(err)
	}
	if e := h.nextResult(t); e.Result.Text != "echo: hello" {
		t.Fatalf("result %q", e.Result.Text)
	}
}

func TestCrashRestarts(t *testing.T) {
	r, h := start(t)
	r.Send("crash")
	select {
	case err := <-h.exit:
		if err == nil || !strings.Contains(err.Error(), "exit status 3") {
			t.Fatalf("exit err %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no exit reported")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	r.Send("again")
	if e := h.nextResult(t); e.Result.Text != "echo: again" {
		t.Fatalf("after restart: %q", e.Result.Text)
	}
}

func TestNewSendsClear(t *testing.T) {
	r, h := start(t)
	r.New()
	for {
		select {
		case e := <-h.got:
			if e.Kind == events.Reset {
				return
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no conversation_reset")
		}
	}
}

func TestRestartIsAskedFor(t *testing.T) {
	r, h := start(t)
	r.Restart()
	select {
	case <-h.exit:
	case <-time.After(10 * time.Second):
		t.Fatal("no exit")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.WaitReady(ctx); err != nil {
		t.Fatal("not restarted")
	}
}

func TestInterrupt(t *testing.T) {
	r, h := start(t)
	if err := r.Interrupt(); err != nil {
		t.Fatal(err)
	}
	e := h.nextResult(t)
	if !e.Result.IsError || e.Subtype != "error_during_execution" {
		t.Fatalf("%+v", e)
	}
	r.Send("still here")
	if e := h.nextResult(t); e.Result.Text != "echo: still here" {
		t.Fatalf("after interrupt: %q", e.Result.Text)
	}
}
