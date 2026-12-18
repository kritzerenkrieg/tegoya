package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOwner(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Owner(); !errors.Is(err, ErrNoOwner) {
		t.Fatalf("want ErrNoOwner, got %v", err)
	}
	if err := s.SetOwner(42); err != nil {
		t.Fatal(err)
	}
	id, err := s.Owner()
	if err != nil || id != 42 {
		t.Fatalf("got %d, %v", id, err)
	}
	fi, _ := os.Stat(filepath.Join(s.Dir, "owner"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("owner file mode %v", fi.Mode().Perm())
	}
	if err := s.SetOwner(0); err == nil {
		t.Fatal("SetOwner(0) should fail")
	}
}

func TestBadOwnerFile(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	os.WriteFile(filepath.Join(s.Dir, "owner"), []byte("not-a-number"), 0o600)
	if _, err := s.Owner(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestAlertGap(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	now := time.Now()
	due, err := s.AlertDue("swap", time.Hour, now)
	if err != nil || !due {
		t.Fatalf("first alert: due=%v err=%v", due, err)
	}
	if err := s.MarkAlert("swap", now); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.AlertDue("swap", time.Hour, now.Add(30*time.Minute)); due {
		t.Fatal("second alert within the gap should be suppressed")
	}
	if due, _ := s.AlertDue("swap", time.Hour, now.Add(61*time.Minute)); !due {
		t.Fatal("alert after the gap should be due")
	}
	if due, _ := s.AlertDue("other", time.Hour, now); !due {
		t.Fatal("topics are independent")
	}
}

func TestBadTopic(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, topic := range []string{"", "../x", "Swap", "a b"} {
		if _, err := s.AlertDue(topic, time.Hour, time.Now()); err == nil {
			t.Errorf("topic %q should be rejected", topic)
		}
	}
}
