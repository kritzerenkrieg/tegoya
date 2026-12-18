// Package control is the daemon's local socket. The agent's tools
// (`tegoya mcp`) call it to message the owner, send files and react, so the
// bot token stays in the daemon (A21).
package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxFileBytes is the Bot API's upload limit for bots.
const MaxFileBytes = 50 << 20

// photoMax is the largest file sent as a photo; bigger images go as documents.
const photoMax = 10 << 20

// Actions are what the daemon does for a request.
type Actions struct {
	SendMessage func(ctx context.Context, markdown string) error
	SendFile    func(ctx context.Context, path, caption string, photo bool) error
	React       func(ctx context.Context, messageID int64, emoji string) error
	Current     func() int64 // the owner's message being worked on, 0 if none
}

// Request is one tool call.
type Request struct {
	Text      string `json:"text,omitempty"`
	Path      string `json:"path,omitempty"`
	Caption   string `json:"caption,omitempty"`
	Emoji     string `json:"emoji,omitempty"`
	MessageID int64  `json:"message_id,omitempty"`
}

type reply struct {
	OK    bool   `json:"ok"`
	Info  string `json:"info,omitempty"`
	Error string `json:"error,omitempty"`
}

// Handler serves the control API.
func Handler(a Actions) http.Handler {
	mux := http.NewServeMux()
	handle := func(path string, fn func(ctx context.Context, r Request) (string, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, hr *http.Request) {
			var r Request
			if err := json.NewDecoder(io.LimitReader(hr.Body, 1<<20)).Decode(&r); err != nil {
				writeReply(w, "", fmt.Errorf("bad request: %v", err))
				return
			}
			ctx, cancel := context.WithTimeout(hr.Context(), 5*time.Minute)
			defer cancel()
			info, err := fn(ctx, r)
			writeReply(w, info, err)
		})
	}
	handle("/send_message", func(ctx context.Context, r Request) (string, error) {
		if strings.TrimSpace(r.Text) == "" {
			return "", errors.New("text is empty")
		}
		return "sent", a.SendMessage(ctx, r.Text)
	})
	handle("/send_file", func(ctx context.Context, r Request) (string, error) {
		if !filepath.IsAbs(r.Path) {
			return "", errors.New("path must be absolute")
		}
		fi, err := os.Stat(r.Path)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %v", r.Path, err)
		}
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", r.Path)
		}
		if fi.Size() == 0 {
			return "", fmt.Errorf("%s is empty", r.Path)
		}
		if fi.Size() > MaxFileBytes {
			return "", fmt.Errorf("%s is %d MB; Telegram bots can send at most 50 MB", r.Path, fi.Size()>>20)
		}
		photo := IsPhoto(r.Path) && fi.Size() <= photoMax
		if err := a.SendFile(ctx, r.Path, r.Caption, photo); err != nil {
			return "", err
		}
		if photo {
			return "sent as a photo", nil
		}
		return "sent as a file", nil
	})
	handle("/react", func(ctx context.Context, r Request) (string, error) {
		id := r.MessageID
		if id == 0 {
			id = a.Current()
		}
		if id == 0 {
			return "", errors.New("no message to react to: give message_id")
		}
		return "reacted", a.React(ctx, id, r.Emoji)
	})
	return mux
}

// IsPhoto says whether a file is sent as a photo (shown inline) rather than a document.
func IsPhoto(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

func writeReply(w http.ResponseWriter, info string, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(reply{Error: err.Error()})
		return
	}
	json.NewEncoder(w).Encode(reply{OK: true, Info: info})
}

// Serve listens on the socket at path (owner-only) until ctx ends.
func Serve(ctx context.Context, path string, h http.Handler) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	os.Remove(path) // a stale socket from an earlier run
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	err = srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Call sends one request to the daemon and returns its info text.
func Call(ctx context.Context, socket, endpoint string, r Request) (string, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://tegoya/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("tegoya is not reachable: %v", err)
	}
	defer resp.Body.Close()
	var rp reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rp); err != nil {
		return "", fmt.Errorf("bad answer from tegoya (HTTP %d)", resp.StatusCode)
	}
	if !rp.OK {
		return "", errors.New(rp.Error)
	}
	return rp.Info, nil
}
