// Package health watches the machine for the owner (A6): swap use for now.
package health

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// SwapWarnPercent is the swap use that triggers a warning, as in the old package.
const SwapWarnPercent = 75

// Swap reads total and used swap in MiB from /proc/meminfo-style input.
func Swap(r io.Reader) (totalMiB, usedMiB int64, err error) {
	var total, free int64 = -1, -1
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "SwapTotal:":
			total = n
		case "SwapFree:":
			free = n
		}
	}
	if err := sc.Err(); err != nil {
		return 0, 0, err
	}
	if total < 0 || free < 0 {
		return 0, 0, fmt.Errorf("no swap figures in meminfo")
	}
	return total / 1024, (total - free) / 1024, nil
}

// SwapWarning returns the warning text, or "" when swap use is fine.
func SwapWarning(total, used int64) string {
	if total <= 0 {
		return ""
	}
	pct := used * 100 / total
	if pct < SwapWarnPercent {
		return ""
	}
	return fmt.Sprintf("⚠️ Swap is %d%% used (%d of %d MB). The machine is short of memory; consider more RAM.", pct, used, total)
}

// Loop checks every interval until ctx ends and passes warnings to alert,
// which rate-limits them per topic.
func Loop(ctx context.Context, every time.Duration, alert func(topic, text string)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if f, err := os.Open("/proc/meminfo"); err == nil {
			total, used, err := Swap(f)
			f.Close()
			if err == nil {
				if w := SwapWarning(total, used); w != "" {
					alert("swap", w)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
