package health

import (
	"strings"
	"testing"
)

const meminfo = `MemTotal:        2014208 kB
MemFree:          102400 kB
SwapCached:        10240 kB
SwapTotal:       2097148 kB
SwapFree:         419428 kB
`

func TestSwap(t *testing.T) {
	total, used, err := Swap(strings.NewReader(meminfo))
	if err != nil || total != 2047 || used != 1638 {
		t.Fatalf("total=%d used=%d err=%v", total, used, err)
	}
	if _, _, err := Swap(strings.NewReader("MemTotal: 1 kB\n")); err == nil {
		t.Fatal("expected an error without swap lines")
	}
}

func TestSwapWarning(t *testing.T) {
	for _, c := range []struct {
		total, used int64
		warn        bool
	}{{0, 0, false}, {2048, 1000, false}, {2048, 1535, false}, {2048, 1536, true}, {2048, 2048, true}} {
		if got := SwapWarning(c.total, c.used) != ""; got != c.warn {
			t.Errorf("%d/%d: warn=%v", c.used, c.total, got)
		}
	}
	if w := SwapWarning(2048, 1800); !strings.Contains(w, "87%") {
		t.Errorf("text %q", w)
	}
}
