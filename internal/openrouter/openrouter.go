// Package openrouter checks keys and model IDs with OpenRouter (D3, D5).
// The agent itself reaches OpenRouter through Claude Code (A17).
package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// DefaultBaseURL is OpenRouter's API.
const DefaultBaseURL = "https://openrouter.ai/api/v1"

// ErrRejected means OpenRouter does not accept the key.
var ErrRejected = errors.New("OpenRouter rejected the key")

// Client talks to OpenRouter.
type Client struct {
	BaseURL string       // DefaultBaseURL if empty
	HTTP    *http.Client // 20 s timeout if nil
}

// KeyInfo is what OpenRouter says about a key. Limit and Remaining are nil
// when the key has no credit limit.
type KeyInfo struct {
	Label     string   `json:"label"`
	Limit     *float64 `json:"limit"`
	Remaining *float64 `json:"limit_remaining"`
	Usage     float64  `json:"usage"`
	FreeTier  bool     `json:"is_free_tier"`
}

// Summary describes the key's credit for the owner, without the key.
func (k KeyInfo) Summary() string {
	if k.Limit == nil {
		s := fmt.Sprintf("no credit limit on the key; $%.2f used so far", k.Usage)
		if k.FreeTier {
			s += " (free tier)"
		}
		return s
	}
	rem := *k.Limit - k.Usage
	if k.Remaining != nil {
		rem = *k.Remaining
	}
	return fmt.Sprintf("$%.2f of a $%.2f limit left", rem, *k.Limit)
}

func (c *Client) get(ctx context.Context, path, key string, out any) (int, error) {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return 0, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("OpenRouter is not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// CheckKey asks OpenRouter about a key.
func (c *Client) CheckKey(ctx context.Context, key string) (KeyInfo, error) {
	var r struct {
		Data KeyInfo `json:"data"`
	}
	code, err := c.get(ctx, "/key", key, &r)
	switch {
	case err != nil:
		return KeyInfo{}, err
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return KeyInfo{}, ErrRejected
	case code != http.StatusOK:
		return KeyInfo{}, fmt.Errorf("OpenRouter answered HTTP %d", code)
	}
	return r.Data, nil
}

// ModelExists reports whether OpenRouter lists the model ID.
func (c *Client) ModelExists(ctx context.Context, id string) (bool, error) {
	var r struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	code, err := c.get(ctx, "/models", "", &r)
	if err != nil {
		return false, err
	}
	if code != http.StatusOK {
		return false, fmt.Errorf("OpenRouter answered HTTP %d", code)
	}
	for _, m := range r.Data {
		if m.ID == id {
			return true, nil
		}
	}
	return false, nil
}
