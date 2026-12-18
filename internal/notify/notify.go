// Package notify sends messages to the owner, at most once per gap for a topic (A9).
package notify

import (
	"context"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/state"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// Sender is the part of the Telegram client notify needs.
type Sender interface {
	SendMessage(ctx context.Context, chatID int64, text string) (int64, error)
}

var _ Sender = (*telegram.Client)(nil)

// Notifier messages the owner.
type Notifier struct {
	Sender Sender
	State  state.Store
	Now    func() time.Time // time.Now if nil
}

// Owner sends text to the owner. With a topic, the message is skipped if an
// alert on the same topic was sent within gap; sent reports whether it went out.
func (n Notifier) Owner(ctx context.Context, topic string, gap time.Duration, text string) (sent bool, err error) {
	now := time.Now
	if n.Now != nil {
		now = n.Now
	}
	owner, err := n.State.Owner()
	if err != nil {
		return false, err
	}
	if topic != "" {
		due, err := n.State.AlertDue(topic, gap, now())
		if err != nil || !due {
			return false, err
		}
	}
	if _, err := n.Sender.SendMessage(ctx, owner, text); err != nil {
		return false, err
	}
	if topic != "" {
		if err := n.State.MarkAlert(topic, now()); err != nil {
			return true, err
		}
	}
	return true, nil
}
