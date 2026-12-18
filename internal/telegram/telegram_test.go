package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake is a Bot API that answers each call with the next canned reply.
type fake struct {
	t       *testing.T
	replies []string
	calls   []map[string]any
	paths   []string
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	f.calls = append(f.calls, body)
	f.paths = append(f.paths, r.URL.Path)
	if len(f.replies) == 0 {
		f.t.Fatalf("unexpected call %s", r.URL.Path)
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	if strings.HasPrefix(reply, "HTTP500") {
		w.WriteHeader(500)
		return
	}
	w.Write([]byte(reply))
}

func client(t *testing.T, replies ...string) (*Client, *fake, *[]time.Duration) {
	f := &fake{t: t, replies: replies}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	c := &Client{Token: "TOKEN", BaseURL: srv.URL, sleep: func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}}
	return c, f, &slept
}

func TestSendMessage(t *testing.T) {
	c, f, _ := client(t, `{"ok":true,"result":{"message_id":7}}`)
	id, err := c.SendMessage(context.Background(), 42, "hi")
	if err != nil || id != 7 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if f.paths[0] != "/botTOKEN/sendMessage" || f.calls[0]["text"] != "hi" || f.calls[0]["chat_id"] != float64(42) {
		t.Fatalf("call %s %v", f.paths[0], f.calls[0])
	}
}

func TestRetryAfter429(t *testing.T) {
	c, f, slept := client(t,
		`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":5}}`,
		`{"ok":true,"result":{"message_id":8}}`)
	id, err := c.SendMessage(context.Background(), 42, "hi")
	if err != nil || id != 8 || len(f.calls) != 2 {
		t.Fatalf("id=%d err=%v calls=%d", id, err, len(f.calls))
	}
	if len(*slept) != 1 || (*slept)[0] != 5*time.Second {
		t.Fatalf("slept %v, want [5s]", *slept)
	}
}

func TestRetry5xxThenGiveUp(t *testing.T) {
	c, f, _ := client(t, "HTTP500", "HTTP500", "HTTP500", "HTTP500")
	_, err := c.SendMessage(context.Background(), 42, "hi")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 500 || len(f.calls) != 4 {
		t.Fatalf("err=%v calls=%d (want 1 try + 3 retries)", err, len(f.calls))
	}
}

func TestNoRetryOn400(t *testing.T) {
	c, f, _ := client(t, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	_, err := c.SendMessage(context.Background(), 42, "hi")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 400 || len(f.calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(f.calls))
	}
	if strings.Contains(err.Error(), "TOKEN") {
		t.Fatal("error message leaks the token")
	}
}

func TestNetworkErrorHidesToken(t *testing.T) {
	c := &Client{Token: "SECRET", BaseURL: "http://127.0.0.1:1", MaxRetries: -1}
	_, err := c.SendMessage(context.Background(), 1, "x")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err=%v", err)
	}
}

func TestGetUpdates(t *testing.T) {
	c, f, _ := client(t, `{"ok":true,"result":[{"update_id":10,"message":{"message_id":1,"text":"hello","chat":{"id":42,"type":"private"},"from":{"id":42,"username":"u"}}}]}`)
	ups, err := c.GetUpdates(context.Background(), 5, 50*time.Second)
	if err != nil || len(ups) != 1 || ups[0].Message.Text != "hello" || ups[0].Message.From.ID != 42 {
		t.Fatalf("ups=%+v err=%v", ups, err)
	}
	if f.calls[0]["offset"] != float64(5) || f.calls[0]["timeout"] != float64(50) {
		t.Fatalf("call %v", f.calls[0])
	}
}

func TestSendFileMultipart(t *testing.T) {
	var got struct{ chat, caption, name, body, path string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		got.chat, got.caption = r.FormValue("chat_id"), r.FormValue("caption")
		f, h, err := r.FormFile("document")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		got.name, got.body = h.Filename, string(b)
		w.Write([]byte(`{"ok":true,"result":{"message_id":9}}`))
	}))
	defer srv.Close()
	p := filepath.Join(t.TempDir(), "report.txt")
	os.WriteFile(p, []byte("hello file"), 0o600)
	c := &Client{Token: "T", BaseURL: srv.URL}
	id, err := c.SendFile(context.Background(), 42, p, "here", false)
	if err != nil || id != 9 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if got.path != "/botT/sendDocument" || got.chat != "42" || got.caption != "here" || got.name != "report.txt" || got.body != "hello file" {
		t.Fatalf("%+v", got)
	}
}

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/botT/getFile":
			w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/file_1.jpg"}}`))
		case "/file/botT/photos/file_1.jpg":
			w.Write([]byte("JPEGDATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	c := &Client{Token: "T", BaseURL: srv.URL}
	p1, err := c.Download(context.Background(), "F", dir, "")
	if err != nil || filepath.Base(p1) != "file_1.jpg" {
		t.Fatalf("p=%s err=%v", p1, err)
	}
	// a name that tries to leave dir stays inside it, and nothing is overwritten
	p2, err := c.Download(context.Background(), "F", dir, "../../etc/file_1.jpg")
	if err != nil || filepath.Dir(p2) != dir || p2 == p1 {
		t.Fatalf("p=%s err=%v", p2, err)
	}
	if b, _ := os.ReadFile(p2); string(b) != "JPEGDATA" {
		t.Fatal("content")
	}
}
