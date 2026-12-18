package install

import (
	"reflect"
	"strings"
	"testing"
)

func TestNeedSwap(t *testing.T) {
	for _, c := range []struct {
		mem, swap int64
		want      bool
	}{
		{1000000, 0, true},        // 1 GB, no swap
		{1000000, 2097148, false}, // has swap
		{4000000, 0, false},       // enough RAM
		{2097152, 0, false},       // exactly 2 GiB
	} {
		if got := NeedSwap(c.mem, c.swap); got != c.want {
			t.Errorf("NeedSwap(%d, %d) = %v", c.mem, c.swap, got)
		}
	}
}

func TestMemInfo(t *testing.T) {
	m, s, err := MemInfo(strings.NewReader("MemTotal:  2014208 kB\nMemFree: 1 kB\nSwapTotal:  0 kB\n"))
	if err != nil || m != 2014208 || s != 0 {
		t.Fatalf("%d %d %v", m, s, err)
	}
	if _, _, err := MemInfo(strings.NewReader("x 1\n")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestSSHPorts(t *testing.T) {
	if got := SSHPorts("port 2222\nport 22\naddressfamily any\nport 2222\n"); !reflect.DeepEqual(got, []int{22, 2222}) {
		t.Fatalf("%v", got)
	}
	if got := SSHPorts(""); !reflect.DeepEqual(got, []int{22}) {
		t.Fatalf("fallback %v", got)
	}
}

func TestConfirmed(t *testing.T) {
	for in, want := range map[string]bool{"yes": true, " YES\n": true, "y": false, "": false, "no": false} {
		if Confirmed(in) != want {
			t.Errorf("%q", in)
		}
	}
}

func TestContents(t *testing.T) {
	for _, want := range []string{"User=tegoya", "EnvironmentFile=/etc/tegoya/tegoya.env", "ExecStart=/usr/local/bin/tegoya run", "RuntimeDirectory=tegoya", "Restart=always"} {
		if !strings.Contains(Unit, want) {
			t.Errorf("unit misses %q", want)
		}
	}
	if !strings.Contains(Sudoers, "tegoya ALL=(ALL) NOPASSWD:ALL") {
		t.Error("sudoers")
	}
	if s := SettingsFile("T"); !strings.Contains(s, "\nTELEGRAM_BOT_TOKEN=T\n") {
		t.Errorf("%q", s)
	}
	for _, w := range []string{"full root access", "YOUR responsibility", "Nobody guarantees", "the author"} {
		if !strings.Contains(Warning, w) {
			t.Errorf("warning misses %q", w)
		}
	}
}
