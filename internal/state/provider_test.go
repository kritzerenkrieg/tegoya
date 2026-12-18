package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderRoundTrip(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, _, err := s.Provider(); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("err=%v", err)
	}
	want := Provider{Kind: "openrouter", APIKey: "sk-or-v1-test", Model: "vendor/model"}
	if err := s.SetProvider(want); err != nil {
		t.Fatal(err)
	}
	got, mod, err := s.Provider()
	if err != nil || got != want || mod.IsZero() {
		t.Fatalf("got %+v %v %v", got, mod, err)
	}
	fi, _ := os.Stat(filepath.Join(s.Dir, "provider.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestProviderInvalid(t *testing.T) {
	for _, p := range []Provider{{Kind: "openrouter"}, {Kind: "openrouter", APIKey: "a b"}, {Kind: "x", APIKey: "sk-distinct-test-key"}} {
		err := p.Valid()
		if err == nil {
			t.Errorf("%+v should be invalid", p)
		} else if p.APIKey != "" && strings.Contains(err.Error(), p.APIKey) {
			t.Errorf("error leaks the key")
		}
	}
}

func TestProviderEnv(t *testing.T) {
	p := Provider{Kind: "openrouter", APIKey: "KEY", Model: "m/x"}
	env := p.Env([]string{"PATH=/bin", "ANTHROPIC_API_KEY=old", "TELEGRAM_BOT_TOKEN=secret", "HOME=/h"})
	j := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{"\nPATH=/bin\n", "\nHOME=/h\n", "\nANTHROPIC_BASE_URL=https://openrouter.ai/api\n", "\nANTHROPIC_AUTH_TOKEN=KEY\n", "\nANTHROPIC_API_KEY=\n", "\nCLAUDE_CODE_SUBAGENT_MODEL=m/x\n"} {
		if !strings.Contains(j, want) {
			t.Errorf("missing %q", strings.TrimSpace(want))
		}
	}
	if strings.Contains(j, "old") || strings.Contains(j, "TELEGRAM_BOT_TOKEN") {
		t.Errorf("leaked a dropped variable: %s", j)
	}
}

func TestClaudeProviderEnv(t *testing.T) {
	p := Provider{Kind: "claude", APIKey: "sk-ant-oat01-" + strings.Repeat("t", 26)} // built, not a literal key
	if err := p.Valid(); err != nil {
		t.Fatal(err)
	}
	env := strings.Join(p.Env([]string{"ANTHROPIC_BASE_URL=x", "PATH=/bin"}), "\n")
	if !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-") || strings.Contains(env, "ANTHROPIC_BASE_URL") {
		t.Fatalf("%s", env)
	}
	if (Provider{Kind: "claude", APIKey: "sk-or-v1-x"}).Valid() == nil {
		t.Fatal("an OpenRouter key is not a Claude token")
	}
}

func TestOffset(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if s.Offset() != 0 {
		t.Fatal("default offset")
	}
	s.SetOffset(77)
	if s.Offset() != 77 {
		t.Fatal("offset")
	}
}
