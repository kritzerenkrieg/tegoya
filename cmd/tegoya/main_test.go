package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestUsageShowsWarning(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"help"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "full root access") {
		t.Fatal("usage must carry the root-access warning (B4)")
	}
}

func TestUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestNotifyNeedsMessage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"notify"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestNotifyMissingConfig(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"notify", "-config", t.TempDir() + "/none.env", "hi"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}
