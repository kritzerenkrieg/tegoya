// Package telegram is a small Bot API client over net/http (A4, A10).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// DefaultBaseURL is the public Bot API.
const DefaultBaseURL = "https://api.telegram.org"

// Client calls the Bot API.
type Client struct {
	Token   string
	BaseURL string       // DefaultBaseURL if empty
	HTTP    *http.Client // a client with a 90 s timeout if nil
	// MaxRetries is how often a rate-limited (429) or failed (5xx, network)
	// call is retried. 3 if zero; negative means no retries.
	MaxRetries int
	// sleep is replaced in tests.
	sleep func(context.Context, time.Duration) error
}

// APIError is an error answer from the Bot API.
type APIError struct {
	Method      string
	Code        int
	Description string
	RetryAfter  time.Duration // set on 429
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// Call sends method with params as JSON and decodes the result into out (if not nil).
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	retries := c.MaxRetries
	if retries == 0 {
		retries = 3
	}
	sleep := c.sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	var last error
	for attempt := 0; ; attempt++ {
		wait, err := c.once(ctx, method, body, out)
		if err == nil {
			return nil
		}
		last = err
		if wait < 0 || attempt >= retries {
			return last
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// once makes one call. wait < 0 means don't retry.
func (c *Client) once(ctx context.Context, method string, body []byte, out any) (time.Duration, error) {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 90 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+c.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		// network error: retry; never include the URL, it holds the token
		return 2 * time.Second, fmt.Errorf("telegram %s: request failed", method)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return 2 * time.Second, fmt.Errorf("telegram %s: reading answer: %v", method, err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode >= 500 {
			return 2 * time.Second, &APIError{Method: method, Code: resp.StatusCode, Description: http.StatusText(resp.StatusCode)}
		}
		return -1, fmt.Errorf("telegram %s: answer is not JSON (HTTP %d)", method, resp.StatusCode)
	}
	if env.OK {
		if out == nil {
			return 0, nil
		}
		return 0, json.Unmarshal(env.Result, out)
	}
	e := &APIError{Method: method, Code: env.ErrorCode, Description: env.Description}
	switch {
	case env.ErrorCode == http.StatusTooManyRequests:
		e.RetryAfter = time.Duration(env.Parameters.RetryAfter) * time.Second
		if e.RetryAfter <= 0 {
			e.RetryAfter = time.Second
		}
		return e.RetryAfter, e
	case env.ErrorCode >= 500:
		return 2 * time.Second, e
	default:
		return -1, e
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Message is the part of a Telegram message tegoya uses.
type Message struct {
	MessageID int64  `json:"message_id"`
	Date      int64  `json:"date"`
	Text      string `json:"text"`
	Chat      struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From *struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	} `json:"from"`
}

// Update is one item from getUpdates.
type Update struct {
	UpdateID int64    `json:"update_id"`
	Message  *Message `json:"message"`
}

// SendMessage sends plain text to chatID and returns the new message's ID.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) (int64, error) {
	var m Message
	err := c.Call(ctx, "sendMessage", map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}, &m)
	return m.MessageID, err
}

// GetUpdates long-polls for updates after offset, waiting up to timeout.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	var ups []Update
	err := c.Call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         int(timeout / time.Second),
		"allowed_updates": []string{"message"},
	}, &ups)
	return ups, err
}
