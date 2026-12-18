package claudelogin

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// With FAKE_SETUP_TOKEN set, the test binary acts like `claude setup-token`:
// a terminal UI with escape codes, the URL, then a code read from the terminal.
// the fake token is built, so no literal in the source looks like a real one
var fakeToken = "sk-ant-oat01-" + strings.Repeat("Ab", 16) + "_x-0"

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_SETUP_TOKEN") == "1" {
		fmt.Print("\x1b[?25l\x1b[2J\x1b[1;1HWelcome to Claude Code v2.1.352\r\n")
		fmt.Print("\x1b[32mThis will guide you through long-lived (1-year) auth token setup\x1b[0m\r\n")
		fmt.Print("Browser didn't open? Use the url below to sign in (c to copy)\r\n\r\n")
		fmt.Print("\x1b[36mhttps://claude.ai/oauth/authorize?code=true&client_id=abc&state=xyz123\x1b[0m\r\n\r\n")
		fmt.Print("Paste code here if prompted > ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n') // the terminal turns the typed \r into \n
		line = strings.TrimSpace(line)
		if line == "good-code#state" {
			fmt.Print("\r\n\x1b[32m✓ Long-lived authentication token created successfully!\x1b[0m\r\n\r\nYour OAuth token (valid for 1 year):\r\n\r\n" + fakeToken + "\r\n")
			os.Exit(0)
		}
		fmt.Print("\r\n\x1b[31mOAuth error: Invalid code. Please make sure the full code was copied\x1b[0m\r\n")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func start(t *testing.T) *Session {
	exe, _ := os.Executable()
	s, err := Start(context.Background(), exe, append(os.Environ(), "FAKE_SETUP_TOKEN=1"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestGoodCode(t *testing.T) {
	s := start(t)
	u, err := s.URL(ctx(t))
	if err != nil || u != "https://claude.ai/oauth/authorize?code=true&client_id=abc&state=xyz123" {
		t.Fatalf("url=%q err=%v", u, err)
	}
	if tok, err := s.Finish(ctx(t), "good-code\n#state"); err == nil {
		t.Fatalf("a code with a line break inside must be refused, got %q", tok)
	}
	// spaces and a trailing newline from a paste are fine
	tok, err := s.Finish(ctx(t), " good-code#state \n")
	if err != nil || tok != fakeToken {
		t.Fatalf("tok=%q err=%v", tok, err)
	}
}

func TestWrongCode(t *testing.T) {
	s := start(t)
	if _, err := s.URL(ctx(t)); err != nil {
		t.Fatal(err)
	}
	_, err := s.Finish(ctx(t), "wrong")
	if err == nil || !strings.Contains(err.Error(), "Invalid code") {
		t.Fatalf("err=%v", err)
	}
}

func TestNoURL(t *testing.T) {
	s, err := Start(context.Background(), "/bin/true", os.Environ(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.URL(ctx(t)); err == nil {
		t.Fatal("expected an error")
	}
}
