// Package install holds what `tegoya install` decides and writes (E1–E4),
// kept apart from running it so each decision can be tested.
package install

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Paths and names of an install (B3, C4).
const (
	User        = "tegoya"
	Home        = "/var/lib/tegoya"
	WorkDir     = Home + "/work"
	ConfigDir   = "/etc/tegoya"
	ConfigFile  = ConfigDir + "/tegoya.env"
	BinPath     = "/usr/local/bin/tegoya"
	UnitPath    = "/etc/systemd/system/tegoya.service"
	SudoersPath = "/etc/sudoers.d/tegoya"
	SysctlPath  = "/etc/sysctl.d/99-tegoya-swap.conf"
	SwapFile    = "/swapfile"
	ClaudeBin   = Home + "/.local/bin/claude"
)

// Packages are the base packages (E1). tmux, jq, unzip and Bun are gone (A7).
var Packages = []string{"ca-certificates", "curl", "git", "sudo", "ufw"}

// Warning is shown before anything changes (B4).
const Warning = `
!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!
  WARNING: tegoya gives an autonomous AI full root access to this machine.

  The agent runs as a user with passwordless sudo. It can install software,
  change or delete any file, change the system, and reach anything this
  machine can reach. It acts on Telegram messages and on whatever it reads
  while working (web pages, files, command output); any of those can steer
  it wrong.

  Containing it is YOUR responsibility alone: choose the machine, isolate it,
  back it up, limit what it can reach, watch what it does. Nobody guarantees
  that tegoya or the AI behind it is safe or secure: not the author, not the
  contributors, not the model provider. The software comes AS IS, WITHOUT
  WARRANTY OF ANY KIND (MIT license).

  Only run it on a machine you can afford to lose.
!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!
`

// Unit is the systemd unit (A6, C4).
const Unit = `# Written by tegoya install. Changes are replaced on the next install.
[Unit]
Description=tegoya: Claude Code agent controlled from Telegram
After=network-online.target
Wants=network-online.target

[Service]
User=` + User + `
Group=` + User + `
EnvironmentFile=` + ConfigFile + `
Environment=HOME=` + Home + `
Environment=PATH=` + Home + `/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
WorkingDirectory=` + Home + `
RuntimeDirectory=tegoya
RuntimeDirectoryMode=0700
ExecStart=` + BinPath + ` run
Restart=always
RestartSec=5
KillMode=mixed
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
`

// Sudoers gives the agent's user passwordless sudo (B4).
const Sudoers = "# Written by tegoya install (B4): the agent has full root access.\n" + User + " ALL=(ALL) NOPASSWD:ALL\n"

// Sysctl keeps swap for emergencies (E1).
const Sysctl = "# Written by tegoya install.\nvm.swappiness=10\n"

// SettingsFile is a new settings file with the bot token (E3).
func SettingsFile(token string) string {
	return "# tegoya settings, written by tegoya install. Every setting: .env.example in the repository.\n" +
		"TELEGRAM_BOT_TOKEN=" + token + "\n"
}

// NeedSwap reports whether to add a 2 GB swap file: under 2 GB of RAM and no
// swap at all (E1). Figures are in kB, as in /proc/meminfo.
func NeedSwap(memTotalKB, swapTotalKB int64) bool {
	return memTotalKB < 2*1024*1024 && swapTotalKB == 0
}

// MemInfo reads MemTotal and SwapTotal (kB) from /proc/meminfo.
func MemInfo(r io.Reader) (mem, swap int64, err error) {
	sc := bufio.NewScanner(r)
	mem, swap = -1, -1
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
		case "MemTotal:":
			mem = n
		case "SwapTotal:":
			swap = n
		}
	}
	if mem < 0 || swap < 0 {
		return 0, 0, fmt.Errorf("meminfo: no MemTotal or SwapTotal")
	}
	return mem, swap, sc.Err()
}

// SSHPorts reads the ports sshd listens on from `sshd -T`, so the firewall
// never locks out SSH (E1). It falls back to 22.
func SSHPorts(sshdT string) []int {
	seen := map[int]bool{}
	for _, l := range strings.Split(sshdT, "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && strings.EqualFold(f[0], "port") {
			if p, err := strconv.Atoi(f[1]); err == nil && p > 0 && p < 65536 {
				seen[p] = true
			}
		}
	}
	if len(seen) == 0 {
		return []int{22}
	}
	var ports []int
	for p := range seen {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	return ports
}

// Confirmed reports whether the answer to the warning is an explicit yes (B4).
func Confirmed(answer string) bool {
	return strings.EqualFold(strings.TrimSpace(answer), "yes")
}
