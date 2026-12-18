// Package claudelogin runs `claude setup-token` for the Claude provider
// (A33, D6): it relays the sign-in URL, passes the owner's code in, and
// returns the long-lived token (1 year, per Claude Code 2.1.352).
//
// setup-token draws a terminal UI, so it runs on a pseudo-terminal.
package claudelogin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

var (
	ansiRE  = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]|[\x00-\x08\x0b-\x1f]`)
	urlRE   = regexp.MustCompile(`https://claude\.ai/oauth/authorize\?[^\s"'<>]+`)
	tokenRE = regexp.MustCompile(`sk-ant-oat[0-9]*-[A-Za-z0-9_-]{20,}`)
	failRE  = regexp.MustCompile(`(?i)(invalid|expired|error|failed)[^\n]{0,120}`)
)

// Session is one running setup-token.
type Session struct {
	cmd     *exec.Cmd
	pty     *os.File
	mu      sync.Mutex
	out     strings.Builder // ANSI-stripped output so far
	done    chan struct{}   // closed when the process exits
	waitErr error
	urlCh   chan string
}

// Start runs bin setup-token. env is the full environment.
func Start(ctx context.Context, bin string, env []string, dir string) (*Session, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, fmt.Errorf("opening a terminal: %w", err)
	}
	cmd := exec.CommandContext(ctx, bin, "setup-token")
	cmd.Env = append(env, "TERM=xterm-256color", "COLUMNS=4000", "LINES=50", "BROWSER=/bin/false")
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		master.Close()
		slave.Close()
		return nil, err
	}
	slave.Close()
	s := &Session{cmd: cmd, pty: master, done: make(chan struct{}), urlCh: make(chan string, 1)}
	go s.read()
	go func() {
		s.waitErr = cmd.Wait()
		close(s.done)
	}()
	return s, nil
}

func (s *Session) read() {
	buf := make([]byte, 4096)
	sent := false
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.out.WriteString(ansiRE.ReplaceAllString(string(buf[:n]), ""))
			text := s.out.String()
			s.mu.Unlock()
			if !sent {
				if u := urlRE.FindString(text); u != "" {
					sent = true
					s.urlCh <- u
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

// URL waits for the sign-in URL.
func (s *Session) URL(ctx context.Context) (string, error) {
	select {
	case u := <-s.urlCh:
		return u, nil
	case <-s.done:
		return "", fmt.Errorf("claude setup-token ended before showing a sign-in link: %s", tail(s.text()))
	case <-ctx.Done():
		return "", errors.New("claude setup-token did not show a sign-in link in time")
	}
}

// Finish types the owner's code and waits for the token.
func (s *Session) Finish(ctx context.Context, code string) (string, error) {
	code = strings.TrimSpace(code)
	if code == "" || strings.ContainsAny(code, "\r\n") {
		return "", errors.New("the code is empty")
	}
	mark := len(s.text())
	if _, err := io.WriteString(s.pty, code+"\r"); err != nil {
		return "", errors.New("claude setup-token is no longer running")
	}
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		out := s.text()
		if tok := tokenRE.FindString(out); tok != "" {
			return tok, nil
		}
		select {
		case <-s.done:
			time.Sleep(100 * time.Millisecond) // the last output may still be in flight
			if tok := tokenRE.FindString(s.text()); tok != "" {
				return tok, nil
			}
			after := s.text()
			if len(after) > mark {
				after = after[mark:]
			}
			if m := failRE.FindString(after); m != "" {
				return "", errors.New(strings.TrimSpace(m))
			}
			return "", fmt.Errorf("claude setup-token ended without a token")
		case <-ctx.Done():
			return "", errors.New("no token in time")
		case <-t.C:
		}
	}
}

// Close stops the process.
func (s *Session) Close() {
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.pty.Close()
	<-s.done
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = "…" + s[len(s)-200:]
	}
	return s
}

// openPTY opens a pseudo-terminal pair with the stdlib and x/sys only.
func openPTY() (master, slave *os.File, err error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(m.Fd())
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCSPTLCK), uintptr(unsafe.Pointer(&unlock))); e != 0 {
		m.Close()
		return nil, nil, e
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	sl, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	if err := unix.IoctlSetWinsize(int(sl.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 50, Col: 4000}); err != nil {
		m.Close()
		sl.Close()
		return nil, nil, err
	}
	return m, sl, nil
}
