package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/openrouter"
	"github.com/kritzerenkrieg/tegoya/internal/state"
)

// test keys are built, so no literal in the source looks like a real key
var (
	goodKey = "sk-or-v1-" + strings.Repeat("g", 24)
	badKey  = "sk-or-v1-" + strings.Repeat("b", 24)
	testTok = "sk-ant-oat01-" + strings.Repeat("t", 30)
)

type fakeOR struct{}

func (fakeOR) CheckKey(_ context.Context, key string) (openrouter.KeyInfo, error) {
	if key == goodKey {
		l, r := 10.0, 8.0
		return openrouter.KeyInfo{Limit: &l, Remaining: &r}, nil
	}
	return openrouter.KeyInfo{}, openrouter.ErrRejected
}
func (fakeOR) ModelExists(_ context.Context, id string) (bool, error) { return id == "deepseek/x", nil }

func newSetup(t *testing.T) (*Setup, *time.Time) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s := &Setup{State: state.Store{Dir: t.TempDir()}, OR: fakeOR{}, Now: func() time.Time { return now }}
	return s, &now
}

func TestUniqueWords(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range words {
		if w == "" || seen[w] || strings.ContainsAny(w, " -") {
			t.Fatalf("bad or duplicate word %q", w)
		}
		seen[w] = true
	}
}

func TestArmStoresOnlyHash(t *testing.T) {
	s, _ := newSetup(t)
	key, exp, err := s.Arm(false)
	if err != nil || len(strings.Fields(key)) != 4 || exp.IsZero() {
		t.Fatalf("key=%q err=%v", key, err)
	}
	b, _ := os.ReadFile(filepath.Join(s.State.Dir, "arm.json"))
	for _, w := range strings.Fields(key) {
		if strings.Contains(string(b), w) {
			t.Fatalf("arm.json contains the word %q", w)
		}
	}
	fi, _ := os.Stat(filepath.Join(s.State.Dir, "arm.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if !s.Armed() {
		t.Fatal("should be armed")
	}
}

func TestArmRefusesWithOwner(t *testing.T) {
	s, _ := newSetup(t)
	s.State.SetOwner(1)
	if _, _, err := s.Arm(false); !errors.Is(err, ErrOwnerExists) {
		t.Fatalf("err=%v", err)
	}
	if _, _, err := s.Arm(true); err != nil {
		t.Fatalf("replace: %v", err)
	}
}

func TestClaim(t *testing.T) {
	s, _ := newSetup(t)
	key, _, _ := s.Arm(false)
	if ok, _ := s.Claim(7, "wrong words here now"); ok {
		t.Fatal("wrong key claimed")
	}
	// typed loosely on a phone
	loose := strings.ToUpper(strings.ReplaceAll(key, " ", " - "))
	if ok, err := s.Claim(7, loose); !ok || err != nil {
		t.Fatalf("right key: %v %v", ok, err)
	}
	if id, _ := s.State.Owner(); id != 7 {
		t.Fatalf("owner %d", id)
	}
	if s.Armed() {
		t.Fatal("key must be gone after the claim")
	}
	if ok, _ := s.Claim(8, key); ok {
		t.Fatal("a used key must not work twice")
	}
}

func TestClaimExpires(t *testing.T) {
	s, now := newSetup(t)
	key, _, _ := s.Arm(false)
	*now = now.Add(KeyLifetime + time.Minute)
	if ok, _ := s.Claim(7, key); ok {
		t.Fatal("expired key claimed")
	}
}

func TestRateLimitPerSender(t *testing.T) {
	s, now := newSetup(t)
	key, _, _ := s.Arm(false)
	for i := 0; i < TriesPerHour; i++ {
		s.Claim(7, "nope")
	}
	if ok, _ := s.Claim(7, key); ok {
		t.Fatal("blocked sender claimed")
	}
	*now = now.Add(blockDuration + time.Minute)
	if ok, _ := s.Claim(7, key); !ok {
		t.Fatal("block should have ended")
	}
}

func TestBurnAfterTwentyFailures(t *testing.T) {
	s, _ := newSetup(t)
	key, _, _ := s.Arm(false)
	for i := 0; i < BurnAfter; i++ { // many senders, so no single one is blocked
		s.Claim(int64(100+i), "nope")
	}
	if s.Armed() {
		t.Fatal("key should be burned")
	}
	if ok, _ := s.Claim(7, key); ok {
		t.Fatal("burned key claimed")
	}
}

func TestSetKeyAndModel(t *testing.T) {
	s, _ := newSetup(t)
	if _, err := s.SetKey(context.Background(), badKey); !errors.Is(err, openrouter.ErrRejected) {
		t.Fatalf("err=%v", err)
	}
	if s.HasProvider() {
		t.Fatal("a rejected key must not be stored")
	}
	sum, err := s.SetKey(context.Background(), " "+goodKey+"\n")
	if err != nil || sum != "$8.00 of a $10.00 limit left" || !s.HasProvider() {
		t.Fatalf("%q %v", sum, err)
	}
	if err := s.SetModel(context.Background(), "nope/y"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("err=%v", err)
	}
	if err := s.SetModel(context.Background(), "deepseek/x"); err != nil || s.Model() != "deepseek/x" {
		t.Fatalf("%v %q", err, s.Model())
	}
	// a new key keeps the model
	s.SetKey(context.Background(), goodKey)
	if s.Model() != "deepseek/x" {
		t.Fatal("model lost")
	}
	if err := s.SetModel(context.Background(), "default"); err != nil || s.Model() != "" {
		t.Fatalf("%v %q", err, s.Model())
	}
}

type fakeClaude struct{ closed bool }

func (f *fakeClaude) URL(context.Context) (string, error) {
	return "https://claude.ai/oauth/authorize?x=1", nil
}
func (f *fakeClaude) Finish(_ context.Context, code string) (string, error) {
	if code == "good" {
		return testTok, nil
	}
	return "", errors.New("OAuth error: Invalid code")
}
func (f *fakeClaude) Close() { f.closed = true }

func TestClaudeLogin(t *testing.T) {
	s, now := newSetup(t)
	if s.ClaudeEnabled() {
		t.Fatal("must be off by default (D6)")
	}
	var last *fakeClaude
	s.ClaudeLogin = true
	s.ClaudeStart = func(context.Context) (ClaudeSession, error) { last = &fakeClaude{}; return last, nil }
	u, err := s.StartClaude(context.Background())
	if err != nil || u == "" || !s.PendingClaude() {
		t.Fatalf("%q %v", u, err)
	}
	if err := s.FinishClaude(context.Background(), "bad"); err == nil || s.HasProvider() {
		t.Fatalf("wrong code: %v", err)
	}
	if !last.closed {
		t.Fatal("session not closed")
	}
	s.StartClaude(context.Background())
	if err := s.FinishClaude(context.Background(), "good"); err != nil {
		t.Fatal(err)
	}
	pr, _, err := s.State.Provider()
	if err != nil || pr.Kind != "claude" {
		t.Fatalf("%+v %v", pr, err)
	}
	if err := s.SetModel(context.Background(), "deepseek/x"); err == nil {
		t.Fatal("no OpenRouter models with the Claude provider")
	}
	// the window closes
	s.StartClaude(context.Background())
	*now = now.Add(ClaudeLoginWindow + time.Minute)
	if s.PendingClaude() {
		t.Fatal("login should have expired")
	}
}

func TestLooksLikeKey(t *testing.T) {
	for in, want := range map[string]bool{goodKey: true, " " + goodKey + " \n": true, "sk-ant-abc": false, "hello": false, "sk-or-short": false} {
		if LooksLikeKey(in) != want {
			t.Errorf("%q", in)
		}
	}
}
