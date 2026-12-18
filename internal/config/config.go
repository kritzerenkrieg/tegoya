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
}

// defaults for optional settings.
var defaults = map[string]string{
	"TEGOYA_STATE_DIR": "/var/lib/tegoya",
}

// known lists every setting and whether it is required.
var known = map[string]bool{
	"TELEGRAM_BOT_TOKEN": true,
	"TEGOYA_STATE_DIR":   false,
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
	for k, required := range known {
		if required && values[k] == "" {
			return nil, fmt.Errorf("%s: %s is required", path, k)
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
