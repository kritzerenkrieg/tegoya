// Package agent runs Claude Code headless (A5, A7) and keeps it running:
// messages go in on stdin as stream-json, events come out on stdout, and a
// process that exits is started again with a fresh conversation (A31).
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/events"
)

// Config says how to start Claude Code.
type Config struct {
	Bin  string   // path to the claude binary
	Dir  string   // working directory (C4)
	Env  []string // full environment, provider settings included (A17)
	Args []string // extra arguments, e.g. --mcp-config
}

// Handler receives what the agent does. Calls come from one goroutine, in order.
type Handler interface {
	// Event is called for every event Claude Code prints.
	Event(e events.Event)
	// Exited is called when the process ends; err describes how. The runner
	// starts it again after a pause.
	Exited(err error, uptime time.Duration)
}

// Runner owns one Claude Code process at a time.
type Runner struct {
	cfg Config
	h   Handler
	log *slog.Logger

	mu    sync.Mutex
	stdin io.WriteCloser
	cmd   *exec.Cmd
	ready chan struct{} // closed when a process is running
	reqs  int           // control request counter

	// backoff after a crash; replaced in tests
	minWait, maxWait time.Duration
}

// New returns a runner; call Run to start it.
func New(cfg Config, h Handler, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	return &Runner{cfg: cfg, h: h, log: log, ready: make(chan struct{}), minWait: time.Second, maxWait: time.Minute}
}

// SetEnv changes the environment for the next start, e.g. after a new key.
func (r *Runner) SetEnv(env []string) {
	r.mu.Lock()
	r.cfg.Env = env
	r.mu.Unlock()
}

// ErrNotRunning means no Claude Code process is up right now.
var ErrNotRunning = errors.New("the agent is not running")

// Send writes one user message.
func (r *Runner) Send(text string) error {
	line, err := json.Marshal(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	w := r.stdin
	r.mu.Unlock()
	if w == nil {
		return ErrNotRunning
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

// Interrupt asks Claude Code to stop the current turn (C7). The turn ends with
// a result event with is_error set; the conversation is kept.
func (r *Runner) Interrupt() error {
	r.mu.Lock()
	r.reqs++
	id := r.reqs
	w := r.stdin
	r.mu.Unlock()
	if w == nil {
		return ErrNotRunning
	}
	line, err := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": fmt.Sprintf("tegoya_%d", id),
		"request":    map[string]any{"subtype": "interrupt"},
	})
	if err != nil {
		return err
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

// New starts a fresh conversation in the running process (C2): Claude Code's /clear.
func (r *Runner) New() error { return r.Send("/clear") }

// Restart stops the current process; Run starts a new one right away.
func (r *Runner) Restart() {
	r.mu.Lock()
	cmd := r.cmd
	r.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Signal(syscall.SIGTERM)
		go func() { // escalate if it ignores SIGTERM
			time.Sleep(10 * time.Second)
			cmd.Process.Kill()
		}()
	}
}

// Running reports whether a Claude Code process is up.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cmd != nil
}

// WaitReady blocks until a process is running or ctx ends.
func (r *Runner) WaitReady(ctx context.Context) error {
	r.mu.Lock()
	ch := r.ready
	r.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run starts Claude Code and restarts it whenever it exits, until ctx ends.
// A process that ran for over 5 minutes is restarted at once; quicker
// crashes wait longer each time, up to maxWait.
func (r *Runner) Run(ctx context.Context) {
	wait := r.minWait
	for ctx.Err() == nil {
		up, err, asked := r.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		r.h.Exited(err, up)
		switch {
		case asked || up > 5*time.Minute:
			wait = r.minWait
			if asked {
				continue
			}
		default:
			wait *= 2
			if wait > r.maxWait {
				wait = r.maxWait
			}
		}
		r.log.Warn("agent exited, starting again", "err", err, "uptime", up.Round(time.Second), "wait", wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (r *Runner) runOnce(ctx context.Context) (uptime time.Duration, err error, asked bool) {
	r.mu.Lock()
	cfg := r.cfg
	r.mu.Unlock()
	args := append([]string{"-p",
		"--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--dangerously-skip-permissions"}, cfg.Args...)
	cmd := exec.CommandContext(ctx, cfg.Bin, args...)
	cmd.Dir, cmd.Env = cfg.Dir, cfg.Env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 15 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // own group: tools it starts die with it
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err, false
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return 0, err, false
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting Claude Code: %w", err), false
	}
	r.log.Info("agent started", "pid", cmd.Process.Pid)
	r.mu.Lock()
	r.cmd, r.stdin = cmd, stdin
	close(r.ready)
	r.mu.Unlock()

	go func() { // stderr goes to the journal (B5)
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			r.log.Info("agent stderr", "line", sc.Text())
		}
	}()
	readErr := events.Read(stdout, func(e events.Event) bool { r.h.Event(e); return true })

	r.mu.Lock()
	r.cmd, r.stdin = nil, nil
	r.ready = make(chan struct{})
	r.mu.Unlock()
	stdin.Close()
	err = cmd.Wait()
	if readErr != nil && err == nil {
		err = readErr
	}
	// SIGTERM from Restart counts as asked for
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGTERM {
			asked = true
		}
	}
	// kill anything it left behind in its process group
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	return time.Since(start), err, asked
}
