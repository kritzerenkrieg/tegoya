// Package setup claims the owner and sets up the provider from Telegram
// (A18, D1–D5).
package setup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/openrouter"
	"github.com/kritzerenkrieg/tegoya/internal/state"
)

// Limits on claiming (D1, D2).
const (
	KeyLifetime   = 24 * time.Hour
	TriesPerHour  = 5
	BurnAfter     = 20
	blockDuration = time.Hour
)

// ErrOwnerExists means arm needs --replace-owner.
var ErrOwnerExists = errors.New("the bot already has an owner; use --replace-owner to hand it to someone else")

// ErrUnknownModel means OpenRouter does not list the model ID.
var ErrUnknownModel = errors.New("OpenRouter does not list that model")

var keyRE = regexp.MustCompile(`^sk-or-[A-Za-z0-9_-]{20,}$`)

// LooksLikeKey reports whether text is an OpenRouter key (D4).
func LooksLikeKey(text string) bool { return keyRE.MatchString(strings.TrimSpace(text)) }

// Checker is the part of the OpenRouter client setup uses.
type Checker interface {
	CheckKey(ctx context.Context, key string) (openrouter.KeyInfo, error)
	ModelExists(ctx context.Context, id string) (bool, error)
}

// Setup holds the claim and provider logic. The zero value is not usable;
// fill State and OR.
type Setup struct {
	State state.Store
	OR    Checker
	Now   func() time.Time // time.Now if nil

	// Claude-subscription login (A33, D6); off unless ClaudeLogin is set.
	ClaudeLogin bool
	ClaudeStart func(ctx context.Context) (ClaudeSession, error)

	mu      sync.Mutex
	tries   map[int64][]time.Time
	blocked map[int64]time.Time
	claude  ClaudeSession
	since   time.Time
}

// ClaudeSession is a running `claude setup-token` (internal/claudelogin).
type ClaudeSession interface {
	URL(ctx context.Context) (string, error)
	Finish(ctx context.Context, code string) (string, error)
	Close()
}

// ClaudeLoginWindow is how long a started login waits for the code.
const ClaudeLoginWindow = 10 * time.Minute

// ClaudeEnabled reports whether owners are offered the Claude login.
func (s *Setup) ClaudeEnabled() bool { return s.ClaudeLogin && s.ClaudeStart != nil }

// StartClaude starts a login and returns the sign-in URL.
func (s *Setup) StartClaude(ctx context.Context) (string, error) {
	if !s.ClaudeEnabled() {
		return "", errors.New("the Claude login is not enabled")
	}
	s.mu.Lock()
	if s.claude != nil {
		s.claude.Close()
		s.claude = nil
	}
	s.mu.Unlock()
	sess, err := s.ClaudeStart(ctx)
	if err != nil {
		return "", err
	}
	uctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	u, err := sess.URL(uctx)
	if err != nil {
		sess.Close()
		return "", err
	}
	s.mu.Lock()
	s.claude, s.since = sess, s.now()
	s.mu.Unlock()
	return u, nil
}

// PendingClaude reports whether a login waits for the owner's code.
func (s *Setup) PendingClaude() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claude != nil && s.now().Sub(s.since) > ClaudeLoginWindow {
		s.claude.Close()
		s.claude = nil
	}
	return s.claude != nil
}

// FinishClaude passes the code in and stores the token as the provider.
func (s *Setup) FinishClaude(ctx context.Context, code string) error {
	s.mu.Lock()
	sess := s.claude
	s.claude = nil
	s.mu.Unlock()
	if sess == nil {
		return errors.New("no Claude login is waiting; send /login claude again")
	}
	defer sess.Close()
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tok, err := sess.Finish(fctx, code)
	if err != nil {
		return err
	}
	return s.State.SetProvider(state.Provider{Kind: "claude", APIKey: tok})
}

type armFile struct {
	Hash     string    `json:"hash"`
	Expires  time.Time `json:"expires"`
	Failures int       `json:"failures"`
}

func (s *Setup) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Setup) armPath() string { return filepath.Join(s.State.Dir, "arm.json") }

// Normalize makes "Apple  banana-Cherry dog" and "apple banana cherry dog" equal.
func Normalize(key string) string {
	key = strings.ToLower(key)
	return strings.Join(strings.FieldsFunc(key, func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' || r == '\t' || r == '\n'
	}), " ")
}

func hash(key string) string {
	h := sha256.Sum256([]byte("tegoya-arm-v1\x00" + Normalize(key)))
	return hex.EncodeToString(h[:])
}

// Arm creates a new one-time key and stores its hash (D1). The key itself is
// returned once and never written.
func (s *Setup) Arm(replaceOwner bool) (string, time.Time, error) {
	if _, err := s.State.Owner(); err == nil && !replaceOwner {
		return "", time.Time{}, ErrOwnerExists
	} else if err != nil && !errors.Is(err, state.ErrNoOwner) {
		return "", time.Time{}, err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", time.Time{}, err
	}
	n := binary.BigEndian.Uint32(b[:4])
	key := fmt.Sprintf("%s %s %s %s", words[n>>24], words[(n>>16)&0xff], words[(n>>8)&0xff], words[n&0xff])
	exp := s.now().Add(KeyLifetime)
	if err := s.writeArm(armFile{Hash: hash(key), Expires: exp}); err != nil {
		return "", time.Time{}, err
	}
	return key, exp, nil
}

func (s *Setup) writeArm(a armFile) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.State.Dir, 0o700); err != nil {
		return err
	}
	tmp := s.armPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.armPath())
}

func (s *Setup) readArm() (armFile, bool) {
	b, err := os.ReadFile(s.armPath())
	if err != nil {
		return armFile{}, false
	}
	var a armFile
	if json.Unmarshal(b, &a) != nil || a.Hash == "" {
		return armFile{}, false
	}
	return a, true
}

// Armed reports whether a claim key is waiting.
func (s *Setup) Armed() bool {
	a, ok := s.readArm()
	return ok && s.now().Before(a.Expires) && a.Failures < BurnAfter
}

// Claim tries a key from sender (D2). It returns true and makes sender the
// owner when the key is right. A wrong, expired or rate-limited try returns
// false and gives no hint.
func (s *Setup) Claim(sender int64, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.tries == nil {
		s.tries, s.blocked = map[int64][]time.Time{}, map[int64]time.Time{}
	}
	if until, ok := s.blocked[sender]; ok && now.Before(until) {
		return false, nil
	}
	a, ok := s.readArm()
	if !ok || !now.Before(a.Expires) || a.Failures >= BurnAfter {
		return false, nil
	}
	if subtle.ConstantTimeCompare([]byte(hash(key)), []byte(a.Hash)) == 1 {
		if err := s.State.SetOwner(sender); err != nil {
			return false, err
		}
		os.Remove(s.armPath())
		delete(s.tries, sender)
		return true, nil
	}
	a.Failures++
	if err := s.writeArm(a); err != nil {
		return false, err
	}
	recent := s.tries[sender][:0]
	for _, t := range s.tries[sender] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	recent = append(recent, now)
	s.tries[sender] = recent
	if len(recent) >= TriesPerHour {
		s.blocked[sender] = now.Add(blockDuration)
		delete(s.tries, sender)
	}
	return false, nil
}

// HasProvider reports whether a provider key is stored.
func (s *Setup) HasProvider() bool {
	_, _, err := s.State.Provider()
	return err == nil
}

// SetKey checks an OpenRouter key and stores it, keeping the model (D5).
// It returns the credit summary for the owner.
func (s *Setup) SetKey(ctx context.Context, key string) (string, error) {
	key = strings.TrimSpace(key)
	info, err := s.OR.CheckKey(ctx, key)
	if err != nil {
		return "", err
	}
	pr, _, err := s.State.Provider()
	if err != nil {
		pr = state.Provider{}
	}
	pr.Kind, pr.APIKey = "openrouter", key
	if err := s.State.SetProvider(pr); err != nil {
		return "", err
	}
	return info.Summary(), nil
}

// Model returns the model ID, or "" for Claude Code's default.
func (s *Setup) Model() string {
	pr, _, err := s.State.Provider()
	if err != nil {
		return ""
	}
	return pr.Model
}

// SetModel checks a model ID with OpenRouter and stores it (D3). "default"
// or "" goes back to Claude Code's default.
func (s *Setup) SetModel(ctx context.Context, id string) error {
	pr, _, err := s.State.Provider()
	if err != nil {
		return err
	}
	if pr.Kind != "openrouter" {
		return errors.New("the model can only be chosen with OpenRouter; the Claude subscription uses Claude Code's own model choice")
	}
	id = strings.TrimSpace(id)
	if strings.EqualFold(id, "default") {
		id = ""
	}
	if id != "" {
		ok, err := s.OR.ModelExists(ctx, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnknownModel
		}
	}
	pr.Model = id
	return s.State.SetProvider(pr)
}
