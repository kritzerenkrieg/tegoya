// Package state keeps what tegoya learns at run time in its state directory (B3):
// the owner and the time of the last alert per topic.
package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNoOwner means nobody has claimed the bot yet.
var ErrNoOwner = errors.New("no owner yet: claim the bot first")

var topicRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Store is a state directory.
type Store struct{ Dir string }

// Owner returns the owner's numeric Telegram ID.
func (s Store) Owner() (int64, error) {
	b, err := os.ReadFile(filepath.Join(s.Dir, "owner"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, ErrNoOwner
	}
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("owner file: not a Telegram user ID")
	}
	return id, nil
}

// SetOwner records the owner's numeric Telegram ID.
func (s Store) SetOwner(id int64) error {
	if id <= 0 {
		return fmt.Errorf("not a Telegram user ID: %d", id)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir, "owner"), []byte(strconv.FormatInt(id, 10)+"\n"))
}

// AlertDue reports whether an alert on topic may be sent again: true if none
// was sent within gap.
func (s Store) AlertDue(topic string, gap time.Duration, now time.Time) (bool, error) {
	if !topicRE.MatchString(topic) {
		return false, fmt.Errorf("bad topic %q: use a-z, 0-9 and -", topic)
	}
	fi, err := os.Stat(filepath.Join(s.Dir, "alerts", topic))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return now.Sub(fi.ModTime()) >= gap, nil
}

// MarkAlert records that an alert on topic was sent at now.
func (s Store) MarkAlert(topic string, now time.Time) error {
	if !topicRE.MatchString(topic) {
		return fmt.Errorf("bad topic %q: use a-z, 0-9 and -", topic)
	}
	dir := filepath.Join(s.Dir, "alerts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	p := filepath.Join(dir, topic)
	if err := writeFile(p, nil); err != nil {
		return err
	}
	return os.Chtimes(p, now, now)
}

// writeFile writes atomically with owner-only permissions.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
