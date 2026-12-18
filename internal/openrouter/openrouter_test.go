package openrouter

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fake(t *testing.T) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/key":
			switch r.Header.Get("Authorization") {
			case "Bearer good":
				w.Write([]byte(`{"data":{"label":"x","limit":10,"limit_remaining":7.5,"usage":2.5,"is_free_tier":false}}`))
			case "Bearer unlimited":
				w.Write([]byte(`{"data":{"label":"x","limit":null,"usage":1.25,"is_free_tier":true}}`))
			default:
				w.WriteHeader(401)
				w.Write([]byte(`{"error":{"message":"User not found.","code":401}}`))
			}
		case "/models":
			w.Write([]byte(`{"data":[{"id":"anthropic/claude-sonnet"},{"id":"deepseek/x"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL}
}

func TestCheckKey(t *testing.T) {
	c := fake(t)
	k, err := c.CheckKey(context.Background(), "good")
	if err != nil || k.Summary() != "$7.50 of a $10.00 limit left" {
		t.Fatalf("%+v %v %q", k, err, k.Summary())
	}
	k, err = c.CheckKey(context.Background(), "unlimited")
	if err != nil || k.Summary() != "no credit limit on the key; $1.25 used so far (free tier)" {
		t.Fatalf("%q %v", k.Summary(), err)
	}
	if _, err := c.CheckKey(context.Background(), "bad"); !errors.Is(err, ErrRejected) {
		t.Fatalf("err=%v", err)
	}
}

func TestModelExists(t *testing.T) {
	c := fake(t)
	for id, want := range map[string]bool{"deepseek/x": true, "nope/y": false} {
		got, err := c.ModelExists(context.Background(), id)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
}
