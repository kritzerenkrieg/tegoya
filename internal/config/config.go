// Package config reads tegoya's settings file: one KEY=value per line (B3).
package config

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
)

// DefaultPath is where the settings file lives on a server (B3).
const DefaultPath = "/etc/tegoya/tegoya.env"

// Config holds every setting tegoya reads.
type Config struct {
	// TelegramBotToken is the bot's token from BotFather. Required.
	TelegramBotToken string
	// StateDir holds the owner, keys and alert state (B3).
	StateDir string
	// WorkDir is where the agent works (C4).
	WorkDir string
	// ClaudeBin is the Claude Code binary; empty means look in the usual places.
	ClaudeBin string
	// RuntimeDir holds the control socket for the agent's tools.
	RuntimeDir string
	// ClaudeLogin shows the Claude-subscription login to the owner (D6).
	ClaudeLogin bool
}

// defaults for optional settings.
var defaults = map[string]string{
	"TEGOYA_STATE_DIR":   "/var/lib/tegoya",
	"TEGOYA_WORK_DIR":    "/var/lib/tegoya/work",
	"TEGOYA_RUNTIME_DIR": "/run/tegoya",
}

// known lists every setting and whether it is required.
var known = map[string]bool{
	"TELEGRAM_BOT_TOKEN":  true,
	"TEGOYA_STATE_DIR":    false,
	"TEGOYA_WORK_DIR":     false,
	"TEGOYA_CLAUDE_BIN":   false,
	"TEGOYA_RUNTIME_DIR":  false,
	"TEGOYA_CLAUDE_LOGIN": false,
}

// Keys returns every setting name, sorted. `.env.example` must list each one.
func Keys() []string {
	keys := make([]string, 0, len(known))
	for k := range known {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Load reads the settings file at path.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values, err := Parse(f.Name(), bufio.NewScanner(f))
	if err != nil {
		return nil, err
	}
	return build(path, values)
}

// FromEnv reads the settings from the environment, as systemd passes them
// from the settings file (C4). Only known keys are read.
func FromEnv(getenv func(string) string) (*Config, error) {
	values := map[string]string{}
	for k := range known {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			values[k] = v
		}
	}
	return build("environment", values)
}

func build(source string, values map[string]string) (*Config, error) {
	for k, required := range known {
		if required && values[k] == "" {
			return nil, fmt.Errorf("%s: %s is required", source, k)
		}
	}
	get := func(k string) string {
		if v := values[k]; v != "" {
			return v
		}
		return defaults[k]
	}
	return &Config{
		TelegramBotToken: get("TELEGRAM_BOT_TOKEN"),
		StateDir:         get("TEGOYA_STATE_DIR"),
		WorkDir:          get("TEGOYA_WORK_DIR"),
		ClaudeBin:        get("TEGOYA_CLAUDE_BIN"),
		RuntimeDir:       get("TEGOYA_RUNTIME_DIR"),
		ClaudeLogin:      get("TEGOYA_CLAUDE_LOGIN") == "1",
	}, nil
}

// Parse reads KEY=value lines. Blank lines and lines starting with # are skipped,
// a value may be wrapped in single or double quotes, and an unknown key is an
// error so that a typo can't silently drop a setting.
func Parse(name string, sc *bufio.Scanner) (map[string]string, error) {
	values := map[string]string{}
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("%s:%d: expected KEY=value", name, n)
		}
		if _, ok := known[key]; !ok {
			return nil, fmt.Errorf("%s:%d: unknown setting %s", name, n, key)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values, sc.Err()
}
