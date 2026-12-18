package control

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type calls struct {
	msgs   []string
	files  []string
	photos []bool
	reacts []string
}

func serve(t *testing.T, current int64) (string, *calls) {
	c := &calls{}
	a := Actions{
		SendMessage: func(_ context.Context, md string) error { c.msgs = append(c.msgs, md); return nil },
		SendFile: func(_ context.Context, p, cap string, photo bool) error {
			c.files = append(c.files, p+"|"+cap)
			c.photos = append(c.photos, photo)
			return nil
		},
		React: func(_ context.Context, id int64, e string) error {
			c.reacts = append(c.reacts, e+"@"+itoa(id))
			return nil
		},
		Current: func() int64 { return current },
	}
	// unix socket paths are short: keep it under /tmp
	dir, err := os.MkdirTemp("", "tgy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "c.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, sock, Handler(a)) }()
	t.Cleanup(func() { cancel(); <-done })
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	fi, err := os.Stat(sock)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket %v %v", fi, err)
	}
	return sock, c
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestSendMessage(t *testing.T) {
	sock, c := serve(t, 0)
	info, err := Call(context.Background(), sock, "send_message", Request{Text: "**hi**"})
	if err != nil || info != "sent" || len(c.msgs) != 1 || c.msgs[0] != "**hi**" {
		t.Fatalf("info=%q err=%v msgs=%v", info, err, c.msgs)
	}
	if _, err := Call(context.Background(), sock, "send_message", Request{Text: "  "}); err == nil {
		t.Fatal("empty text must fail")
	}
}

func TestSendFile(t *testing.T) {
	sock, c := serve(t, 0)
	dir := t.TempDir()
	img := filepath.Join(dir, "a.PNG")
	doc := filepath.Join(dir, "r.pdf")
	os.WriteFile(img, []byte("png"), 0o600)
	os.WriteFile(doc, []byte("pdf"), 0o600)
	ctx := context.Background()
	if info, err := Call(ctx, sock, "send_file", Request{Path: img, Caption: "pic"}); err != nil || info != "sent as a photo" {
		t.Fatalf("%q %v", info, err)
	}
	if info, err := Call(ctx, sock, "send_file", Request{Path: doc}); err != nil || info != "sent as a file" {
		t.Fatalf("%q %v", info, err)
	}
	if c.files[0] != img+"|pic" || !c.photos[0] || c.photos[1] {
		t.Fatalf("%v %v", c.files, c.photos)
	}
	for name, p := range map[string]string{"relative": "a.png", "missing": filepath.Join(dir, "nope"), "dir": dir} {
		if _, err := Call(ctx, sock, "send_file", Request{Path: p}); err == nil {
			t.Errorf("%s path must fail", name)
		}
	}
	empty := filepath.Join(dir, "e.txt")
	os.WriteFile(empty, nil, 0o600)
	if _, err := Call(ctx, sock, "send_file", Request{Path: empty}); err == nil {
		t.Error("empty file must fail")
	}
}

func TestReactDefaultsToCurrent(t *testing.T) {
	sock, c := serve(t, 55)
	ctx := context.Background()
	if _, err := Call(ctx, sock, "react", Request{Emoji: "👍"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Call(ctx, sock, "react", Request{Emoji: "🔥", MessageID: 9}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.reacts, ",") != "👍@55,🔥@9" {
		t.Fatalf("%v", c.reacts)
	}
}

func TestReactWithoutMessage(t *testing.T) {
	sock, _ := serve(t, 0)
	if _, err := Call(context.Background(), sock, "react", Request{Emoji: "👍"}); err == nil {
		t.Fatal("must fail with no current message")
	}
}

func TestDaemonDown(t *testing.T) {
	_, err := Call(context.Background(), "/nonexistent/c.sock", "react", Request{})
	if err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("err=%v", err)
	}
}
