package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoProvider means no provider key has been set up yet.
var ErrNoProvider = errors.New("no provider set up yet")

// Provider is how the agent reaches a model (A17, A18): kind "openrouter"
// with an API key, or "claude" with a setup-token token in APIKey (A33).
type Provider struct {
	Kind   string `json:"kind"`
	APIKey string `json:"api_key"`
	Model  string `json:"model,omitempty"` // any OpenRouter model ID (A27); empty: Claude Code's default
}

const openRouterBaseURL = "https://openrouter.ai/api"

// Provider reads the stored provider and when it last changed.
func (s Store) Provider() (Provider, time.Time, error) {
	p := filepath.Join(s.Dir, "provider.json")
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Provider{}, time.Time{}, ErrNoProvider
	}
	if err != nil {
		return Provider{}, time.Time{}, err
	}
	var pr Provider
	if err := json.Unmarshal(b, &pr); err != nil {
		return Provider{}, time.Time{}, fmt.Errorf("provider.json: %v", err)
	}
	if err := pr.Valid(); err != nil {
		return Provider{}, time.Time{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return Provider{}, time.Time{}, err
	}
	return pr, fi.ModTime(), nil
}

// SetProvider stores the provider, owner-only (A18).
func (s Store) SetProvider(pr Provider) error {
	if err := pr.Valid(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(pr, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir, "provider.json"), append(b, '\n'))
}

// Valid checks the fields; it never puts the key in the error.
func (pr Provider) Valid() error {
	switch pr.Kind {
	case "openrouter":
		if strings.TrimSpace(pr.APIKey) == "" || strings.ContainsAny(pr.APIKey, " \t\r\n") {
			return errors.New("provider: the OpenRouter key is empty or has spaces")
		}
		if strings.ContainsAny(pr.Model, " \t\r\n") {
			return errors.New("provider: the model ID has spaces")
		}
		return nil
	case "claude":
		if !strings.HasPrefix(pr.APIKey, "sk-ant-oat") || strings.ContainsAny(pr.APIKey, " \t\r\n") {
			return errors.New("provider: not a Claude setup-token token")
		}
		return nil
	default:
		return fmt.Errorf("provider: unknown kind %q", pr.Kind)
	}
}

// CleanEnv returns base without any variable that would change how Claude
// Code reaches a model, and without the bot token.
func CleanEnv(base []string) []string {
	drop := map[string]bool{
		"ANTHROPIC_BASE_URL": true, "ANTHROPIC_AUTH_TOKEN": true, "ANTHROPIC_API_KEY": true,
		"ANTHROPIC_MODEL": true, "ANTHROPIC_DEFAULT_SONNET_MODEL": true, "ANTHROPIC_DEFAULT_OPUS_MODEL": true,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL": true, "CLAUDE_CODE_SUBAGENT_MODEL": true, "CLAUDE_CODE_OAUTH_TOKEN": true,
		"TELEGRAM_BOT_TOKEN": true, // the agent never needs the bot token
	}
	var env []string
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	return env
}

// Env returns base with the variables Claude Code needs for this provider
// (A17, A27, A33).
func (pr Provider) Env(base []string) []string {
	env := CleanEnv(base)
	if pr.Kind == "claude" { // the subscription, through the long-lived token (A33)
		return append(env, "CLAUDE_CODE_OAUTH_TOKEN="+pr.APIKey) // gitleaks:allow (the stored token, not a literal)
	}
	env = append(env,
		"ANTHROPIC_BASE_URL="+openRouterBaseURL,
		"ANTHROPIC_AUTH_TOKEN="+pr.APIKey, // gitleaks:allow (the stored key, not a literal)
		"ANTHROPIC_API_KEY=",
	)
	if pr.Model != "" {
		for _, k := range []string{"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
			env = append(env, k+"="+pr.Model)
		}
	}
	return env
}

// Offset is the next Telegram update to read, kept across restarts.
func (s Store) Offset() int64 {
	b, err := os.ReadFile(filepath.Join(s.Dir, "offset"))
	if err != nil {
		return 0
	}
	var n int64
	fmt.Sscan(strings.TrimSpace(string(b)), &n)
	return n
}

// SetOffset stores the next Telegram update to read.
func (s Store) SetOffset(n int64) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir, "offset"), []byte(fmt.Sprintf("%d\n", n)))
}
