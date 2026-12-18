package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/agent"
	"github.com/kritzerenkrieg/tegoya/internal/bridge"
	"github.com/kritzerenkrieg/tegoya/internal/claudelogin"
	"github.com/kritzerenkrieg/tegoya/internal/config"
	"github.com/kritzerenkrieg/tegoya/internal/control"
	"github.com/kritzerenkrieg/tegoya/internal/events"
	"github.com/kritzerenkrieg/tegoya/internal/health"
	"github.com/kritzerenkrieg/tegoya/internal/notify"
	"github.com/kritzerenkrieg/tegoya/internal/openrouter"
	"github.com/kritzerenkrieg/tegoya/internal/setup"
	"github.com/kritzerenkrieg/tegoya/internal/state"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// systemPrompt is appended to Claude Code's own system prompt.
const systemPrompt = `You are running as an always-on agent on a Linux server, set up with tegoya. Your owner talks to you from Telegram: every user message comes from the owner. Your final text answer is sent back to the owner as a Telegram message, converted from Markdown, so keep answers short and readable on a phone. Files the owner sends are saved on this machine and you get their path. To send the owner a file or picture, message them before your final answer, or react to their message, use the tegoya tools (send_file, send_message, react); never read the bot token or call the Telegram API yourself. When nothing needs saying, for example after only reacting to a message, make your final answer exactly NO_REPLY and nothing is sent. You have passwordless sudo on this machine: be careful with anything destructive or hard to undo, and ask the owner first when in doubt.`

// alert gaps per topic (A9)
var alertGap = map[string]time.Duration{
	"agent-restart": 10 * time.Minute,
	"swap":          time.Hour,
	"startup":       10 * time.Minute,
}

func cmdRun(args []string, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintln(stderr, "tegoya run takes no arguments; settings come from the environment")
		return 2
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		log.Error("settings", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st := state.Store{Dir: cfg.StateDir}
	tg := &telegram.Client{Token: cfg.TelegramBotToken}
	owner, err := st.Owner()
	if err != nil && !errors.Is(err, state.ErrNoOwner) {
		log.Error("owner", "err", err)
		return 1
	}
	if owner == 0 {
		log.Warn("no owner yet: run `sudo tegoya arm` and send the bot /login <key>")
	}
	su := &setup.Setup{State: st, OR: &openrouter.Client{}, ClaudeLogin: cfg.ClaudeLogin}
	bin, err := claudeBin(cfg.ClaudeBin)
	if err != nil {
		log.Error("Claude Code", "err", err)
		return 1
	}
	inbox := filepath.Join(cfg.WorkDir, "inbox")
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		log.Error("work dir", "err", err)
		return 1
	}

	n := notify.Notifier{Sender: tg, State: st}
	alert := func(topic, text string) {
		gap, ok := alertGap[topic]
		if !ok {
			gap = time.Hour
		}
		if _, err := n.Owner(ctx, topic, gap, text); err != nil {
			log.Warn("alert", "topic", topic, "err", err)
		}
	}

	self, err := os.Executable()
	if err != nil {
		log.Error("own path", "err", err)
		return 1
	}
	sock := filepath.Join(cfg.RuntimeDir, "control.sock")
	mcpConfig, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"tegoya": map[string]any{"type": "stdio", "command": self, "args": []string{"mcp"},
			"env": map[string]string{"TEGOYA_SOCKET": sock}},
	}})
	if err != nil {
		return 1
	}

	var b *bridge.Bridge
	run := agent.Config{
		Bin:  bin,
		Dir:  cfg.WorkDir,
		Args: []string{"--append-system-prompt", systemPrompt, "--mcp-config", string(mcpConfig)},
	}
	r := agent.New(run, handlerFunc{b: func() *bridge.Bridge { return b }, log: log}, log)

	// provider: loaded now, and again when a paused bridge sees a new key
	var (
		mu      sync.Mutex
		loaded  time.Time
		started bool
		stopped = make(chan struct{})
	)
	startRunner := func() {
		if !started {
			started = true
			go func() { r.Run(ctx); close(stopped) }()
		}
	}
	reload := func() (changed, restarted bool) {
		mu.Lock()
		defer mu.Unlock()
		pr, mod, err := st.Provider()
		if err != nil || !mod.After(loaded) {
			return false, false
		}
		loaded = mod
		r.SetEnv(pr.Env(os.Environ()))
		if started {
			restarted = r.Running()
			r.Restart()
			return true, restarted
		}
		startRunner()
		return true, false
	}

	su.ClaudeStart = func(ctx context.Context) (setup.ClaudeSession, error) {
		return claudelogin.Start(context.Background(), bin, state.CleanEnv(os.Environ()), cfg.WorkDir)
	}
	b = bridge.New(bridge.Config{
		TG: tg, Agent: r, Store: st, Owner: owner, InboxDir: inbox,
		Reload: reload, Alert: alert, Log: log, Setup: su,
	})
	if pr, mod, err := st.Provider(); err == nil {
		loaded = mod
		r.SetEnv(pr.Env(os.Environ()))
		startRunner()
	} else {
		log.Warn("no provider yet: the owner sends an OpenRouter key", "err", err)
	}
	go func() {
		err := control.Serve(ctx, sock, control.Handler(control.Actions{
			SendMessage: func(ctx context.Context, md string) error {
				return bridge.SendMarkdown(ctx, tg, b.OwnerID(), md, 0)
			},
			SendFile: func(ctx context.Context, path, caption string, photo bool) error {
				_, err := tg.SendFile(ctx, b.OwnerID(), path, caption, photo)
				return err
			},
			React: func(ctx context.Context, id int64, emoji string) error {
				return tg.React(ctx, b.OwnerID(), id, emoji)
			},
			Current: b.Current,
		}))
		if err != nil {
			log.Error("control socket", "err", err)
		}
	}()
	go health.Loop(ctx, 5*time.Minute, alert)
	switch {
	case owner == 0:
	case su.HasProvider():
		alert("startup", fmt.Sprintf("✅ tegoya %s is running. Send a message to talk to the agent; /help lists the commands.", version))
	default:
		alert("startup", fmt.Sprintf("✅ tegoya %s is running. Send your OpenRouter API key (it starts with sk-or-) to start the agent.", version))
	}
	log.Info("tegoya running", "version", version, "claude", bin, "work", cfg.WorkDir)
	b.Run(ctx)
	mu.Lock()
	wasStarted := started
	mu.Unlock()
	if wasStarted { // let Claude Code finish stopping before systemd steps in
		select {
		case <-stopped:
		case <-time.After(20 * time.Second):
			log.Warn("the agent did not stop in time")
		}
	}
	log.Info("tegoya stopped")
	return 0
}

// handlerFunc forwards runner events to the bridge, which is made after the runner.
type handlerFunc struct {
	b   func() *bridge.Bridge
	log *slog.Logger
}

func (h handlerFunc) Event(e events.Event) {
	if e.Kind == events.Init {
		for _, m := range e.MCP {
			level := slog.LevelInfo
			if m.Status != "connected" {
				level = slog.LevelWarn
			}
			h.log.Log(context.Background(), level, "mcp server", "name", m.Name, "status", m.Status)
		}
	}
	h.b().Event(e)
}
func (h handlerFunc) Exited(err error, up time.Duration) { h.b().Exited(err, up) }

func claudeBin(setting string) (string, error) {
	if setting != "" {
		return setting, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", "claude")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	p, err := exec.LookPath("claude")
	if err != nil {
		return "", errors.New("Claude Code not found: install it for the service user, or set TEGOYA_CLAUDE_BIN")
	}
	return p, nil
}
