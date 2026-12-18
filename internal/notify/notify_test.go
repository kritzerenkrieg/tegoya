package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/state"
)

type sender struct {
	to   []int64
	text []string
	err  error
}

func (s *sender) SendMessage(_ context.Context, chatID int64, text string) (int64, error) {
	if s.err != nil {
		return 0, s.err
	}
	s.to = append(s.to, chatID)
	s.text = append(s.text, text)
	return 1, nil
}

func TestTopicGap(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	st.SetOwner(42)
	now := time.Now()
	s := &sender{}
	n := Notifier{Sender: s, State: st, Now: func() time.Time { return now }}
	ctx := context.Background()

	if sent, err := n.Owner(ctx, "swap", time.Hour, "first"); !sent || err != nil {
		t.Fatalf("first: sent=%v err=%v", sent, err)
	}
	if sent, err := n.Owner(ctx, "swap", time.Hour, "second"); sent || err != nil {
		t.Fatalf("second within the gap: sent=%v err=%v", sent, err)
	}
	now = now.Add(2 * time.Hour)
	if sent, _ := n.Owner(ctx, "swap", time.Hour, "third"); !sent {
		t.Fatal("third after the gap should be sent")
	}
	if sent, _ := n.Owner(ctx, "", 0, "no topic"); !sent {
		t.Fatal("no topic: always sent")
	}
	if len(s.to) != 3 || s.to[0] != 42 || s.text[1] != "third" {
		t.Fatalf("sent %v %v", s.to, s.text)
	}
}

func TestNoOwner(t *testing.T) {
	n := Notifier{Sender: &sender{}, State: state.Store{Dir: t.TempDir()}}
	if _, err := n.Owner(context.Background(), "", 0, "x"); !errors.Is(err, state.ErrNoOwner) {
		t.Fatalf("err=%v", err)
	}
}

func TestFailedSendIsNotMarked(t *testing.T) {
	st := state.Store{Dir: t.TempDir()}
	st.SetOwner(42)
	s := &sender{err: errors.New("down")}
	n := Notifier{Sender: s, State: st}
	if sent, err := n.Owner(context.Background(), "swap", time.Hour, "x"); sent || err == nil {
		t.Fatalf("sent=%v err=%v", sent, err)
	}
	if due, _ := st.AlertDue("swap", time.Hour, time.Now()); !due {
		t.Fatal("a failed send must not start the gap")
	}
}
