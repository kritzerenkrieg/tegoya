// Package bridge connects the owner's Telegram chat to the agent (A4, A21):
// messages go in one turn at a time (A30), answers come back formatted (C5),
// with a typing indicator and a status line while the agent works (C6).
package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kritzerenkrieg/tegoya/internal/events"
	"github.com/kritzerenkrieg/tegoya/internal/format"
	"github.com/kritzerenkrieg/tegoya/internal/openrouter"
	"github.com/kritzerenkrieg/tegoya/internal/setup"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// Telegram is the part of the Bot API client the bridge uses.
type Telegram interface {
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]telegram.Update, error)
	SendHTML(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error)
	SendText(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error)
	EditText(ctx context.Context, chatID, messageID int64, text string) error
	Delete(ctx context.Context, chatID, messageID int64) error
	Typing(ctx context.Context, chatID int64) error
	Download(ctx context.Context, fileID, dir, name string) (string, error)
}

// Agent is the part of the runner the bridge uses.
type Agent interface {
	Send(text string) error
	New() error
	Interrupt() error
	Restart()
	Running() bool
	WaitReady(ctx context.Context) error
}

// Setup is the part of internal/setup the bridge uses.
type Setup interface {
	Armed() bool
	Claim(sender int64, key string) (bool, error)
	HasProvider() bool
	SetKey(ctx context.Context, key string) (string, error)
	Model() string
	SetModel(ctx context.Context, id string) error
	ClaudeEnabled() bool
	StartClaude(ctx context.Context) (string, error)
	PendingClaude() bool
	FinishClaude(ctx context.Context, code string) error
}

// Store keeps the Telegram offset across restarts.
type Store interface {
	Offset() int64
	SetOffset(int64) error
}

// Config wires a bridge.
type Config struct {
	TG       Telegram
	Agent    Agent
	Store    Store
	Owner    int64
	InboxDir string // where files the owner sends are saved
	// Reload loads the stored provider if it changed: changed says whether
	// it did, restarted whether a running agent was restarted for it (a
	// stopped one is started).
	Reload func() (changed, restarted bool)
	// Setup claims the owner and stores the provider (D1–D5).
	Setup Setup
	// Alert messages the owner about something outside a turn, rate-limited
	// per topic (A9).
	Alert func(topic, text string)
	Log   *slog.Logger
}

// Bridge runs the chat. Create with New, start with Run.
type Bridge struct {
	Config
	jobs chan job
	evs  chan agentEvent

	ownerMu sync.RWMutex
	ownerID int64

	mu       sync.Mutex
	current  int64 // message being worked on, for the react tool
	turnSeq  int   // counts turns, so a late abort timer can tell they changed
	aborting bool  // /abort was sent during the current turn (C7)
	paused   string
	restart  bool // a restart we asked for is under way

	// timings, shortened in tests
	typingEvery, statusEvery, readyWait, abortWait time.Duration
}

type job struct {
	msg     *telegram.Message
	prompt  string
	isNew   bool
	reload  bool // load a new provider or model, restart the agent with it
	restart bool // restart the agent (a new owner): a fresh conversation
}

type agentEvent struct {
	e      events.Event
	exited bool
	err    error
}

// New makes a bridge.
func New(c Config) *Bridge {
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.Alert == nil {
		c.Alert = func(string, string) {}
	}
	if c.Reload == nil {
		c.Reload = func() (bool, bool) { return false, false }
	}
	return &Bridge{Config: c, ownerID: c.Owner, jobs: make(chan job, 100), evs: make(chan agentEvent, 1000),
		typingEvery: 4500 * time.Millisecond, statusEvery: 3 * time.Second, readyWait: 2 * time.Minute, abortWait: 10 * time.Second}
}

// Event and Exited make the bridge the runner's handler.
func (b *Bridge) Event(e events.Event) {
	if e.Kind == events.Other || e.Kind == events.Init {
		return // token counts and the like: hundreds per turn, nothing to do
	}
	b.evs <- agentEvent{e: e}
}

// Exited reports that the agent process ended.
func (b *Bridge) Exited(err error, up time.Duration) { b.evs <- agentEvent{exited: true, err: err} }

// OwnerID is the current owner, 0 before the bot is claimed.
func (b *Bridge) OwnerID() int64 { return b.owner() }

func (b *Bridge) owner() int64 {
	b.ownerMu.RLock()
	defer b.ownerMu.RUnlock()
	return b.ownerID
}

// Pause holds every message with a note until Reload reports a new provider.
func (b *Bridge) Pause(reason string) { b.setPaused(reason) }

// Current is the owner's message the agent is working on (0 if none).
func (b *Bridge) Current() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.current
}

// Run polls Telegram and works through the queue until ctx ends.
func (b *Bridge) Run(ctx context.Context) {
	go b.worker(ctx)
	b.poll(ctx)
}

func (b *Bridge) poll(ctx context.Context) {
	offset := b.Store.Offset()
	for ctx.Err() == nil {
		ups, err := b.TG.GetUpdates(ctx, offset, 50*time.Second)
		if err != nil {
			if ctx.Err() == nil {
				b.Log.Warn("telegram getUpdates", "err", err)
				sleep(ctx, 5*time.Second)
			}
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			if u.Message != nil {
				b.handle(ctx, u.Message)
			}
		}
		if len(ups) > 0 {
			if err := b.Store.SetOffset(offset); err != nil {
				b.Log.Warn("saving offset", "err", err)
			}
		}
	}
}

// handle checks the sender and queues the message.
func (b *Bridge) handle(ctx context.Context, m *telegram.Message) {
	if m.From == nil {
		return
	}
	owner := b.owner()
	text := strings.TrimSpace(m.Text)
	cmd, arg := command(text)
	if m.From.ID != owner || m.Chat.ID != owner {
		// someone else: only a claim in a private chat (D1, D2)
		if cmd == "/login" && arg != "" && m.Chat.ID == m.From.ID && b.Setup != nil && b.Setup.Armed() {
			b.claim(ctx, m, arg)
			return
		}
		b.Log.Info("ignored a message from someone who is not the owner", "chat", m.Chat.ID)
		return
	}
	switch cmd {
	case "/start", "/help":
		b.TG.SendText(ctx, owner, helpText, m.MessageID)
		return
	case "/abort", "/stop":
		b.abort(ctx, m)
		return
	case "/new":
		b.enqueue(ctx, job{msg: m, isNew: true})
		return
	case "/login":
		switch {
		case arg == "":
			msg := "Send your new OpenRouter API key (it starts with sk-or-). I delete the message as soon as I have read it."
			if b.Setup != nil && b.Setup.ClaudeEnabled() {
				msg += "\n\nOr send /login claude to use a Claude subscription instead."
			}
			b.TG.SendText(ctx, owner, msg, m.MessageID)
		case strings.EqualFold(arg, "claude") && b.Setup != nil && b.Setup.ClaudeEnabled():
			b.startClaude(ctx, m)
		case setup.LooksLikeKey(arg):
			b.takeKey(ctx, m, arg)
		case b.Setup != nil && b.Setup.Armed():
			b.claim(ctx, m, arg)
		default:
			b.TG.SendText(ctx, owner, "That is not an OpenRouter key (they start with sk-or-).", m.MessageID)
		}
		return
	case "/model":
		b.model(ctx, m, arg)
		return
	}
	// a key is never passed to the agent, whatever the state (D4)
	if setup.LooksLikeKey(text) {
		b.takeKey(ctx, m, text)
		return
	}
	if b.Setup != nil && b.Setup.PendingClaude() && cmd == "" {
		b.finishClaude(ctx, m, text)
		return
	}
	if b.Setup != nil && !b.Setup.HasProvider() {
		b.TG.SendText(ctx, owner, "Send your OpenRouter API key first (it starts with sk-or-). I delete the message as soon as I have read it.", m.MessageID)
		return
	}
	prompt, err := b.prompt(ctx, m)
	if err != nil {
		b.TG.SendText(ctx, owner, "⚠️ "+err.Error(), m.MessageID)
		return
	}
	if prompt == "" {
		return
	}
	b.enqueue(ctx, job{msg: m, prompt: prompt})
}

// command splits "/cmd@bot rest" into "/cmd" and "rest".
func command(text string) (string, string) {
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	cmd, arg, _ := strings.Cut(text, " ")
	if i := strings.IndexByte(cmd, '@'); i > 0 {
		cmd = cmd[:i]
	}
	return strings.ToLower(cmd), strings.TrimSpace(arg)
}

// deleteSecret deletes a message that holds a key (A24).
func (b *Bridge) deleteSecret(ctx context.Context, m *telegram.Message) {
	if err := b.TG.Delete(ctx, m.Chat.ID, m.MessageID); err != nil {
		b.Log.Warn("could not delete a message with a key", "err", err)
		b.TG.SendText(ctx, m.Chat.ID, "⚠️ I could not delete your message with the key. Please delete it yourself.", 0)
	}
}

// claim tries a one-time key (D1, D2). A wrong key gets no answer.
func (b *Bridge) claim(ctx context.Context, m *telegram.Message, key string) {
	b.deleteSecret(ctx, m)
	ok, err := b.Setup.Claim(m.From.ID, key)
	if err != nil {
		b.Log.Error("claim", "err", err)
		return
	}
	if !ok {
		b.Log.Info("wrong or expired claim key", "sender", m.From.ID)
		return
	}
	old := b.owner()
	b.ownerMu.Lock()
	b.ownerID = m.From.ID
	b.ownerMu.Unlock()
	b.Log.Info("new owner", "id", m.From.ID)
	if b.Setup.HasProvider() {
		b.TG.SendText(ctx, m.From.ID, "✅ You are now the owner of this bot. The agent is ready: send it a message.", 0)
		if old != 0 && old != m.From.ID {
			b.enqueue(ctx, job{msg: m, restart: true}) // the old owner's conversation goes
		}
		return
	}
	b.TG.SendText(ctx, m.From.ID, "✅ You are now the owner of this bot.\n\nNext, send your OpenRouter API key (it starts with sk-or-; create one at openrouter.ai/keys). I delete the message as soon as I have read it.", 0)
}

// takeKey checks and stores a provider key (A18, D4, D5).
func (b *Bridge) takeKey(ctx context.Context, m *telegram.Message, key string) {
	b.deleteSecret(ctx, m)
	if b.Setup == nil {
		return
	}
	sum, err := b.Setup.SetKey(ctx, key)
	switch {
	case errors.Is(err, openrouter.ErrRejected):
		b.TG.SendText(ctx, b.owner(), "⚠️ OpenRouter rejected that key. Nothing was changed; check it and send it again.", 0)
		return
	case err != nil:
		b.TG.SendText(ctx, b.owner(), "⚠️ Could not check the key: "+err.Error()+". Nothing was changed; try again in a minute.", 0)
		return
	}
	b.TG.SendText(ctx, b.owner(), "🔑 Key saved ("+sum+"). Starting the agent with it…", 0)
	b.enqueue(ctx, job{msg: m, reload: true})
}

// startClaude runs `claude setup-token` and relays its link (A33, D6).
func (b *Bridge) startClaude(ctx context.Context, m *telegram.Message) {
	u, err := b.Setup.StartClaude(ctx)
	if err != nil {
		b.TG.SendText(ctx, b.owner(), "⚠️ Could not start the Claude login: "+err.Error(), m.MessageID)
		return
	}
	b.TG.SendText(ctx, b.owner(), "Open this link, sign in with your Claude account, and send me the code it shows (within 10 minutes):\n\n"+u, m.MessageID)
}

// finishClaude passes the owner's code to setup-token.
func (b *Bridge) finishClaude(ctx context.Context, m *telegram.Message, code string) {
	b.deleteSecret(ctx, m)
	if err := b.Setup.FinishClaude(ctx, code); err != nil {
		b.TG.SendText(ctx, b.owner(), "⚠️ The Claude login failed: "+err.Error()+". Send /login claude to try again.", 0)
		return
	}
	b.TG.SendText(ctx, b.owner(), "🔑 Signed in to Claude (the token lasts a year). Starting the agent with it…", 0)
	b.enqueue(ctx, job{msg: m, reload: true})
}

// model shows or changes the model (D3).
func (b *Bridge) model(ctx context.Context, m *telegram.Message, id string) {
	owner := b.owner()
	if b.Setup == nil || !b.Setup.HasProvider() {
		b.TG.SendText(ctx, owner, "Send your OpenRouter API key first.", m.MessageID)
		return
	}
	if id == "" {
		cur := b.Setup.Model()
		if cur == "" {
			cur = "Claude Code's default"
		}
		b.TG.SendText(ctx, owner, "Model: "+cur+"\n\n/model <id> changes it (any OpenRouter model ID, e.g. anthropic/claude-sonnet-4.5); /model default goes back to Claude Code's default.", m.MessageID)
		return
	}
	err := b.Setup.SetModel(ctx, id)
	switch {
	case errors.Is(err, setup.ErrUnknownModel):
		b.TG.SendText(ctx, owner, "⚠️ OpenRouter has no model "+id+". See openrouter.ai/models for the IDs.", m.MessageID)
		return
	case err != nil:
		b.TG.SendText(ctx, owner, "⚠️ Could not change the model: "+err.Error(), m.MessageID)
		return
	}
	shown := id
	if strings.EqualFold(id, "default") {
		shown = "Claude Code's default"
	}
	b.TG.SendText(ctx, owner, "Model set to "+shown+". The agent restarts with a fresh conversation…", m.MessageID)
	b.enqueue(ctx, job{msg: m, reload: true})
}

const helpText = `This chat talks to your agent. Send a message, a photo or a file and it works on it; messages sent while it is busy wait their turn.

/new    start a fresh conversation (the agent keeps its memory files)
/model  show or change the model
/login  change the OpenRouter key
/abort  stop what the agent is doing now and drop the messages waiting their turn`

func (b *Bridge) enqueue(ctx context.Context, j job) {
	select {
	case b.jobs <- j:
	default:
		b.TG.SendText(ctx, b.owner(), "⚠️ Too many messages are waiting; this one was dropped. Send it again later.", j.msg.MessageID)
	}
}

// prompt turns a Telegram message into the text the agent gets. Files are
// saved to the inbox and passed as paths.
func (b *Bridge) prompt(ctx context.Context, m *telegram.Message) (string, error) {
	var parts []string
	if r := m.ReplyTo; r != nil {
		q := r.Text
		if q == "" {
			q = r.Caption
		}
		if q != "" {
			parts = append(parts, "[Replying to: "+truncate(q, 500)+"]")
		}
	}
	type file struct {
		id, name, what string
		size           int64
	}
	var f *file
	switch {
	case len(m.Photo) > 0:
		p := m.Photo[len(m.Photo)-1]
		f = &file{p.FileID, "", "a photo", p.FileSize}
	case m.Document != nil:
		f = &file{m.Document.FileID, m.Document.FileName, "a file", m.Document.FileSize}
	case m.Voice != nil:
		f = &file{m.Voice.FileID, "", "a voice message", m.Voice.FileSize}
	case m.Audio != nil:
		f = &file{m.Audio.FileID, m.Audio.FileName, "an audio file", m.Audio.FileSize}
	case m.Video != nil:
		f = &file{m.Video.FileID, m.Video.FileName, "a video", m.Video.FileSize}
	}
	if f != nil {
		if f.size > 20<<20 {
			return "", errors.New("that file is over 20 MB, the most a Telegram bot can download")
		}
		path, err := b.TG.Download(ctx, f.id, b.InboxDir, f.name)
		if err != nil {
			b.Log.Warn("download", "err", err)
			return "", errors.New("could not download that file; try sending it again")
		}
		parts = append(parts, fmt.Sprintf("[The owner sent %s, saved at %s]", f.what, path))
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.Caption)
	}
	if text != "" {
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n"), nil
}

func (b *Bridge) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-b.jobs:
			b.turn(ctx, j)
		case ev := <-b.evs:
			b.idleEvent(ev)
		}
	}
}

// idleEvent handles agent events that arrive between turns.
func (b *Bridge) idleEvent(ev agentEvent) {
	if !ev.exited {
		return
	}
	b.mu.Lock()
	asked := b.restart
	b.restart = false
	b.mu.Unlock()
	if !asked {
		b.Alert("agent-restart", fmt.Sprintf("⚠️ The agent stopped (%s) and was started again with a fresh conversation.", describeExit(ev.err)))
	}
}

func describeExit(err error) string {
	if err == nil {
		return "it exited"
	}
	return err.Error()
}

// turn sends one job to the agent and waits for its result.
func (b *Bridge) turn(ctx context.Context, j job) {
	msgID := j.msg.MessageID
	switch {
	case j.reload:
		if b.reload(ctx) {
			b.TG.SendText(ctx, b.owner(), "✅ The agent is ready.", 0)
		}
		return
	case j.restart:
		if b.Agent.Running() {
			b.mu.Lock()
			b.restart = true
			b.mu.Unlock()
			b.Agent.Restart()
			b.waitExit(ctx)
		}
		return
	}
	if reason := b.pausedReason(); reason != "" {
		if !b.reload(ctx) {
			b.TG.SendText(ctx, b.owner(), "⏸ The agent is paused: "+reason, msgID)
			return
		}
	}
	rctx, cancel := context.WithTimeout(ctx, b.readyWait)
	err := b.Agent.WaitReady(rctx)
	cancel()
	if err != nil {
		b.TG.SendText(ctx, b.owner(), "⚠️ The agent is not running right now; send your message again in a minute.", msgID)
		return
	}
	b.mu.Lock()
	b.current = msgID
	b.turnSeq++
	b.aborting = false
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.current = 0
		b.aborting = false
		b.mu.Unlock()
	}()
	if j.isNew {
		err = b.Agent.New()
	} else {
		err = b.Agent.Send(j.prompt)
	}
	if err != nil {
		b.TG.SendText(ctx, b.owner(), "⚠️ Could not pass your message to the agent; send it again.", msgID)
		return
	}

	st := &status{b: b, ctx: ctx}
	defer st.done()
	typing := time.NewTicker(b.typingEvery)
	defer typing.Stop()
	flush := time.NewTicker(b.statusEvery)
	defer flush.Stop()
	if !j.isNew {
		b.TG.Typing(ctx, b.owner())
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-typing.C:
			if !j.isNew {
				b.TG.Typing(ctx, b.owner())
			}
		case <-flush.C:
			st.flush()
		case ev := <-b.evs:
			if ev.exited {
				b.mu.Lock()
				asked := b.restart || b.aborting
				b.restart = false
				b.mu.Unlock()
				if !asked {
					b.TG.SendText(ctx, b.owner(), fmt.Sprintf("⚠️ The agent stopped while working on this (%s). It was started again with a fresh conversation; send your message again.", describeExit(ev.err)), msgID)
				}
				return
			}
			e := ev.e
			switch e.Kind {
			case events.ToolUse:
				st.set(describeTool(e.Tool, e.ToolInput))
			case events.Retry:
				if reason := fatalRetry(e.Retry); reason != "" { // C1
					b.setPaused(reason)
					b.mu.Lock()
					b.restart = true
					b.mu.Unlock()
					b.Agent.Restart()
					b.TG.SendText(ctx, b.owner(), "⚠️ "+reason+" The agent is paused until a new key is set; then send your message again.", msgID)
					b.waitExit(ctx)
					return
				}
			case events.Result:
				b.mu.Lock()
				aborted := b.aborting
				b.mu.Unlock()
				if aborted {
					b.TG.SendText(ctx, b.owner(), "🛑 Stopped.", msgID)
					return
				}
				if j.isNew {
					b.TG.SendText(ctx, b.owner(), "🆕 Started a fresh conversation. The agent's memory files are kept.", msgID)
					return
				}
				if e.Result.IsError {
					b.TG.SendText(ctx, b.owner(), "⚠️ The agent could not finish: "+truncate(e.Result.Text, 1000), msgID)
					return
				}
				st.done()
				if strings.TrimSpace(e.Result.Text) == NoReply { // C8
					return
				}
				b.answer(ctx, e.Result.Text, msgID)
				return
			}
		}
	}
}

// NoReply as the whole final answer means: send nothing (C8).
const NoReply = "NO_REPLY"

// abort stops the current turn and drops the queue (C7). It runs on the
// polling goroutine, so it works while a turn is busy.
func (b *Bridge) abort(ctx context.Context, m *telegram.Message) {
	dropped := 0
	for {
		select {
		case <-b.jobs:
			dropped++
			continue
		default:
		}
		break
	}
	note := ""
	switch dropped {
	case 0:
	case 1:
		note = " Dropped 1 waiting message."
	default:
		note = fmt.Sprintf(" Dropped %d waiting messages.", dropped)
	}
	b.mu.Lock()
	running := b.current != 0
	seq := b.turnSeq
	if running {
		b.aborting = true
	}
	b.mu.Unlock()
	if !running {
		b.TG.SendText(ctx, b.owner(), "Nothing is running."+note, m.MessageID)
		return
	}
	b.TG.SendText(ctx, b.owner(), "🛑 Stopping the current task…"+note, m.MessageID)
	if err := b.Agent.Interrupt(); err != nil {
		b.Log.Warn("interrupt", "err", err)
	}
	go func() { // no answer to the interrupt: restart
		sleep(ctx, b.abortWait)
		b.mu.Lock()
		stuck := b.current != 0 && b.turnSeq == seq && b.aborting
		if stuck {
			b.restart = true
		}
		b.mu.Unlock()
		if stuck {
			b.Log.Warn("interrupt not answered, restarting the agent")
			b.Agent.Restart()
			b.TG.SendText(ctx, b.owner(), "🛑 The agent did not stop within 10 seconds, so it was restarted with a fresh conversation.", 0)
		}
	}()
}

// reload loads a changed provider and, when the agent was running, waits for
// the old process to go before anything else is sent (C1, D4).
func (b *Bridge) reload(ctx context.Context) bool {
	b.mu.Lock()
	b.restart = true
	b.mu.Unlock()
	changed, restarted := b.Reload()
	if !restarted {
		b.mu.Lock()
		b.restart = false
		b.mu.Unlock()
	}
	if !changed {
		return false
	}
	b.setPaused("")
	if restarted {
		b.waitExit(ctx)
	}
	return true
}

// waitExit swallows events until the restarted process has exited.
func (b *Bridge) waitExit(ctx context.Context) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			return
		case ev := <-b.evs:
			if ev.exited {
				b.mu.Lock()
				b.restart = false
				b.mu.Unlock()
				return
			}
		}
	}
}

// fatalRetry says whether an API retry will never succeed (C1).
func fatalRetry(r *events.RetryInfo) string {
	if r == nil {
		return ""
	}
	switch r.ErrorStatus {
	case 401:
		return "The provider rejected the API key (401)."
	case 403:
		return "The provider refused the request (403): the key may not be allowed to use this model."
	case 402:
		return "The provider account is out of credit (402)."
	}
	return ""
}

func (b *Bridge) pausedReason() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.paused
}

func (b *Bridge) setPaused(r string) {
	b.mu.Lock()
	b.paused = r
	b.mu.Unlock()
}

// answer sends the agent's Markdown answer, split and formatted (C5).
func (b *Bridge) answer(ctx context.Context, md string, replyTo int64) {
	if strings.TrimSpace(md) == "" {
		b.TG.SendText(ctx, b.owner(), "(The agent finished without a text answer.)", replyTo)
		return
	}
	if err := SendMarkdown(ctx, b.TG, b.owner(), md, replyTo); err != nil {
		b.Log.Warn("sending answer", "err", err)
	}
}

// Sender is what SendMarkdown needs.
type Sender interface {
	SendHTML(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error)
	SendText(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error)
}

// SendMarkdown sends Markdown as one or more Telegram HTML messages, the
// first one as a reply to replyTo (if set). A part Telegram rejects as HTML
// goes again as plain text (C5).
func SendMarkdown(ctx context.Context, tg Sender, chatID int64, md string, replyTo int64) error {
	var last error
	for i, p := range format.Split(md, format.Limit) {
		r := int64(0)
		if i == 0 {
			r = replyTo
		}
		_, err := tg.SendHTML(ctx, chatID, format.HTML(p), r)
		var ae *telegram.APIError
		if errors.As(err, &ae) && ae.Code == 400 { // Telegram rejected the HTML
			_, err = tg.SendText(ctx, chatID, format.Plain(p), r)
		}
		if err != nil {
			last = err
		}
	}
	return last
}

// status is the one status message of a turn (C6).
type status struct {
	b       *Bridge
	ctx     context.Context
	id      int64
	shown   string
	pending string
}

func (s *status) set(text string) {
	if text == "" {
		return
	}
	s.pending = text
	if s.id == 0 { // the first one goes out at once
		s.flush()
	}
}

func (s *status) flush() {
	if s.pending == "" || s.pending == s.shown {
		return
	}
	t := s.pending
	if s.id == 0 {
		id, err := s.b.TG.SendText(s.ctx, s.b.owner(), t, 0)
		if err != nil {
			return
		}
		s.id = id
	} else if err := s.b.TG.EditText(s.ctx, s.b.owner(), s.id, t); err != nil {
		return
	}
	s.shown = t
}

func (s *status) done() {
	if s.id != 0 {
		s.b.TG.Delete(s.ctx, s.b.owner(), s.id)
		s.id = 0
	}
}

// describeTool is the status line for a tool call (C6).
func describeTool(name string, in map[string]any) string {
	str := func(k string) string { v, _ := in[k].(string); return v }
	base := func(k string) string {
		if p := str(k); p != "" {
			return " " + filepath.Base(p)
		}
		return ""
	}
	switch {
	case name == "Bash":
		if d := str("description"); d != "" {
			return "⏳ " + truncate(d, 80)
		}
		return "⏳ Running: " + truncate(firstLine(str("command")), 60)
	case name == "Read":
		return "⏳ Reading" + base("file_path")
	case name == "Write":
		return "⏳ Writing" + base("file_path")
	case name == "Edit" || name == "MultiEdit" || name == "NotebookEdit":
		return "⏳ Editing" + base("file_path")
	case name == "Grep" || name == "Glob":
		return "⏳ Searching files"
	case name == "WebSearch":
		return "⏳ Searching the web"
	case name == "WebFetch":
		return "⏳ Reading a web page"
	case name == "Task" || name == "Agent":
		return "⏳ Working with a helper agent"
	case name == "TodoWrite":
		return "⏳ Planning"
	case strings.HasPrefix(name, "mcp__tegoya__"):
		return "" // its own tools show for themselves
	case strings.HasPrefix(name, "mcp__"):
		return "⏳ Using " + strings.TrimPrefix(name, "mcp__")
	}
	return "⏳ Using " + name
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
