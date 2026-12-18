// Package telegram is a small Bot API client over net/http (A4, A10).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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
	return c.call(ctx, method, func() (io.Reader, string, error) {
		return bytes.NewReader(body), "application/json", nil
	}, out)
}

// call retries like Call; body is rebuilt for every attempt.
func (c *Client) call(ctx context.Context, method string, body func() (io.Reader, string, error), out any) error {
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
		r, ctype, err := body()
		if err != nil {
			return err
		}
		wait, err := c.once(ctx, method, r, ctype, out)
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
func (c *Client) once(ctx context.Context, method string, body io.Reader, ctype string, out any) (time.Duration, error) {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 90 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+c.Token+"/"+method, body)
	if err != nil {
		return -1, fmt.Errorf("telegram %s: building request", method)
	}
	req.Header.Set("Content-Type", ctype)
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
	Caption  string      `json:"caption"`
	Photo    []PhotoSize `json:"photo"`
	Document *Document   `json:"document"`
	Voice    *Document   `json:"voice"`
	Audio    *Document   `json:"audio"`
	Video    *Document   `json:"video"`
	ReplyTo  *Message    `json:"reply_to_message"`
}

// PhotoSize is one size of a photo; the last one in a message is the largest.
type PhotoSize struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

// Document is a file sent as a document (also used for voice, audio and video).
type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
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

// SendHTML sends text formatted as Telegram HTML.
func (c *Client) SendHTML(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error) {
	p := map[string]any{"chat_id": chatID, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true}
	if replyTo != 0 {
		p["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	var m Message
	err := c.Call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

// SendText sends plain text, optionally as a reply.
func (c *Client) SendText(ctx context.Context, chatID int64, text string, replyTo int64) (int64, error) {
	p := map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true}
	if replyTo != 0 {
		p["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	var m Message
	err := c.Call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

// EditText replaces the text of a message the bot sent.
func (c *Client) EditText(ctx context.Context, chatID, messageID int64, text string) error {
	return c.Call(ctx, "editMessageText", map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}, nil)
}

// Delete deletes a message.
func (c *Client) Delete(ctx context.Context, chatID, messageID int64) error {
	return c.Call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

// Typing shows "typing…" for about 5 seconds.
func (c *Client) Typing(ctx context.Context, chatID int64) error {
	return c.Call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": "typing"}, nil)
}

// React sets one emoji reaction on a message; an empty emoji removes it.
func (c *Client) React(ctx context.Context, chatID, messageID int64, emoji string) error {
	r := []map[string]string{}
	if emoji != "" {
		r = append(r, map[string]string{"type": "emoji", "emoji": emoji})
	}
	return c.Call(ctx, "setMessageReaction", map[string]any{"chat_id": chatID, "message_id": messageID, "reaction": r}, nil)
}

// SendFile uploads a local file: as a photo when photo is true, otherwise as a document.
func (c *Client) SendFile(ctx context.Context, chatID int64, path, caption string, photo bool) (int64, error) {
	method, field := "sendDocument", "document"
	if photo {
		method, field = "sendPhoto", "photo"
	}
	var m Message
	err := c.call(ctx, method, func() (io.Reader, string, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, "", err
		}
		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		go func() {
			defer f.Close()
			err := func() error {
				if err := mw.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
					return err
				}
				if caption != "" {
					if err := mw.WriteField("caption", caption); err != nil {
						return err
					}
				}
				w, err := mw.CreateFormFile(field, filepath.Base(path))
				if err != nil {
					return err
				}
				if _, err := io.Copy(w, f); err != nil {
					return err
				}
				return mw.Close()
			}()
			pw.CloseWithError(err)
		}()
		return pr, mw.FormDataContentType(), nil
	}, &m)
	return m.MessageID, err
}

// Download fetches a file the owner sent into dir and returns its path.
// The Bot API serves files up to 20 MB.
func (c *Client) Download(ctx context.Context, fileID, dir, name string) (string, error) {
	var f struct {
		FilePath string `json:"file_path"`
	}
	if err := c.Call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return "", err
	}
	if name == "" {
		name = filepath.Base(f.FilePath)
	}
	name = filepath.Base(filepath.Clean("/" + name))
	if name == "/" || name == "." {
		name = "file"
	}
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/file/bot"+c.Token+"/"+f.FilePath, nil)
	if err != nil {
		return "", fmt.Errorf("telegram download: building request")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("telegram download: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("telegram download: HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	for i := 1; ; i++ { // never overwrite an earlier file
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		ext := filepath.Ext(name)
		path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", name[:len(name)-len(ext)], i, ext))
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, io.LimitReader(resp.Body, 50<<20)); err != nil {
		out.Close()
		os.Remove(path)
		return "", err
	}
	return path, out.Close()
}

// Me is the bot's own account.
type Me struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"first_name"`
}

// GetMe checks the token and returns the bot's account.
func (c *Client) GetMe(ctx context.Context) (Me, error) {
	var m Me
	err := c.Call(ctx, "getMe", map[string]any{}, &m)
	return m, err
}
