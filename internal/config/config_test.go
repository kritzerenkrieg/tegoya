package config

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tegoya.env")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	c, err := Load(write(t, "# comment\n\nTELEGRAM_BOT_TOKEN=\"123:abc\"\nTEGOYA_STATE_DIR = /tmp/x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramBotToken != "123:abc" || c.StateDir != "/tmp/x" {
		t.Fatalf("got %+v", c)
	}
}

func TestDefaultStateDir(t *testing.T) {
	c, err := Load(write(t, "TELEGRAM_BOT_TOKEN='t'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.StateDir != "/var/lib/tegoya" {
		t.Fatalf("state dir %q", c.StateDir)
	}
}

func TestErrors(t *testing.T) {
	for name, body := range map[string]string{
		"missing token": "TEGOYA_STATE_DIR=/x\n",
		"empty token":   "TELEGRAM_BOT_TOKEN=\n",
		"unknown key":   "TELEGRAM_BOT_TOKEN=t\nTELEGRAM_BOT_TOKN=t\n",
		"no equals":     "TELEGRAM_BOT_TOKEN\n",
	} {
		if _, err := Load(write(t, body)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// Every setting the code reads must be in .env.example, and nothing else (B3).
func TestEnvExampleListsEverySetting(t *testing.T) {
	f, err := os.Open("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// settings appear as KEY=value lines, commented out or not
	re := regexp.MustCompile(`^#?\s*([A-Z][A-Z0-9_]*)=`)
	found := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := re.FindStringSubmatch(strings.TrimSpace(sc.Text())); m != nil {
			found[m[1]] = true
		}
	}
	for _, k := range Keys() {
		if !found[k] {
			t.Errorf(".env.example is missing %s", k)
		}
		delete(found, k)
	}
	for k := range found {
		t.Errorf(".env.example lists %s, which the code doesn't read", k)
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{"TELEGRAM_BOT_TOKEN": "t", "TEGOYA_WORK_DIR": "/w", "UNRELATED": "x"}
	c, err := FromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramBotToken != "t" || c.WorkDir != "/w" || c.StateDir != "/var/lib/tegoya" || c.ClaudeBin != "" {
		t.Fatalf("%+v", c)
	}
	if _, err := FromEnv(func(string) string { return "" }); err == nil {
		t.Fatal("missing token must fail")
	}
}
