package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/kritzerenkrieg/tegoya/internal/config"
	"github.com/kritzerenkrieg/tegoya/internal/install"
	"github.com/kritzerenkrieg/tegoya/internal/setup"
	"github.com/kritzerenkrieg/tegoya/internal/state"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// installer runs the steps and reports each one.
type installer struct {
	out     io.Writer
	changed bool // something changed that the service must pick up
}

func (in *installer) step(name string, changed bool) {
	mark := "ok     "
	if changed {
		mark = "changed"
	}
	fmt.Fprintf(in.out, "  [%s] %s\n", mark, name)
}

func sh(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %v\n%s", name, strings.Join(args, " "), err, lastLines(out.String(), 10))
	}
	return out.String(), nil
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

// writeIfDifferent writes a file only when its content or mode differs.
func writeIfDifferent(path, content string, mode os.FileMode) (bool, error) {
	if b, err := os.ReadFile(path); err == nil && string(b) == content {
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() == mode {
			return false, nil
		}
		return true, os.Chmod(path, mode)
	}
	tmp := path + ".tegoya-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}

func cmdInstall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tokenFile := fs.String("bot-token-file", "", "read the bot token from this file instead of asking")
	accept := fs.Bool("accept-risk", false, "skip the confirmation: you have read the warning and accept it")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(stderr, "tegoya install must run as root: sudo ./tegoya install")
		return 1
	}
	in := &installer{out: stdout}
	reader := bufio.NewReader(stdin)
	_, err := os.Stat(install.UnitPath)
	upgrade := err == nil

	fmt.Fprint(stdout, install.Warning)
	if !*accept {
		fmt.Fprint(stdout, "\nType yes to accept this and continue: ")
		answer, _ := reader.ReadString('\n')
		if !install.Confirmed(answer) {
			fmt.Fprintln(stdout, "Nothing was changed.")
			return 1
		}
	}
	if upgrade {
		fmt.Fprintln(stdout, "\nUpgrading the existing install; settings and state are kept.")
	} else {
		fmt.Fprintln(stdout, "\nInstalling tegoya.")
	}
	if err := in.all(reader, *tokenFile, upgrade); err != nil {
		fmt.Fprintln(stderr, "\ntegoya install:", err)
		return 1
	}
	return 0
}

func (in *installer) all(reader *bufio.Reader, tokenFile string, upgrade bool) error {
	steps := []struct {
		name string
		fn   func() (bool, error)
	}{
		{"base packages: " + strings.Join(install.Packages, ", "), in.packages},
		{"swap", in.swap},
		{"firewall: incoming traffic denied except SSH", in.firewall},
		{"user " + install.User + " with passwordless sudo", in.user},
		{"folders", in.folders},
		{"binary " + install.BinPath, in.binary},
		{"Claude Code for " + install.User, in.claudeCode},
	}
	for _, s := range steps {
		changed, err := s.fn()
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		in.step(s.name, changed)
		if changed && (s.name == "binary "+install.BinPath) {
			in.changed = true
		}
	}
	changed, err := in.settings(reader, tokenFile)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	in.step("settings "+install.ConfigFile, changed)
	in.changed = in.changed || changed
	changed, err = in.service()
	if err != nil {
		return fmt.Errorf("service: %w", err)
	}
	in.step("service tegoya", changed)
	return in.owner()
}

func (in *installer) packages() (bool, error) {
	var missing []string
	for _, p := range install.Packages {
		if out, err := exec.Command("dpkg-query", "-W", "-f=${Status}", p).Output(); err != nil || !strings.Contains(string(out), "install ok installed") {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return false, nil
	}
	if _, err := sh("apt-get", "update", "-qq"); err != nil {
		return false, err
	}
	_, err := sh("apt-get", append([]string{"install", "-y", "-qq"}, missing...)...)
	return true, err
}

func (in *installer) swap() (bool, error) {
	changed, err := writeIfDifferent(install.SysctlPath, install.Sysctl, 0o644)
	if err != nil {
		return false, err
	}
	if changed {
		if _, err := sh("sysctl", "-q", "-p", install.SysctlPath); err != nil {
			return false, err
		}
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return changed, err
	}
	mem, sw, err := install.MemInfo(f)
	f.Close()
	if err != nil || !install.NeedSwap(mem, sw) {
		return changed, err
	}
	if _, err := os.Stat(install.SwapFile); err == nil {
		return changed, nil // there but not on: leave it to the operator
	}
	for _, c := range [][]string{
		{"fallocate", "-l", "2G", install.SwapFile},
		{"chmod", "600", install.SwapFile},
		{"mkswap", install.SwapFile},
		{"swapon", install.SwapFile},
	} {
		if _, err := sh(c[0], c[1:]...); err != nil {
			return true, err
		}
	}
	fstab, _ := os.ReadFile("/etc/fstab")
	if !strings.Contains(string(fstab), install.SwapFile) {
		f, err := os.OpenFile("/etc/fstab", os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return true, err
		}
		defer f.Close()
		if _, err := f.WriteString(install.SwapFile + " none swap sw 0 0\n"); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (in *installer) firewall() (bool, error) {
	sshd, _ := exec.Command("sshd", "-T").Output()
	if len(sshd) == 0 {
		sshd, _ = exec.Command("/usr/sbin/sshd", "-T").Output()
	}
	ports := install.SSHPorts(string(sshd))
	before, _ := sh("ufw", "status", "verbose")
	for _, p := range ports { // SSH first, so enabling never locks anyone out
		if _, err := sh("ufw", "allow", strconv.Itoa(p)+"/tcp"); err != nil {
			return false, err
		}
	}
	for _, c := range [][]string{{"default", "deny", "incoming"}, {"default", "allow", "outgoing"}, {"--force", "enable"}} {
		if _, err := sh("ufw", c...); err != nil {
			return false, err
		}
	}
	after, _ := sh("ufw", "status", "verbose")
	return before != after, nil
}

func (in *installer) user() (bool, error) {
	changed := false
	if _, err := user.Lookup(install.User); err != nil {
		if _, err := sh("useradd", "--system", "--user-group", "--home-dir", install.Home, "--create-home", "--shell", "/bin/bash", install.User); err != nil {
			return false, err
		}
		changed = true
	}
	c, err := writeIfDifferent(install.SudoersPath, install.Sudoers, 0o440)
	if err != nil {
		return changed, err
	}
	if c {
		if _, err := sh("visudo", "-cqf", install.SudoersPath); err != nil {
			os.Remove(install.SudoersPath)
			return true, fmt.Errorf("the sudo rule did not validate and was removed: %w", err)
		}
	}
	return changed || c, nil
}

func ids() (int, int, error) {
	u, err := user.Lookup(install.User)
	if err != nil {
		return 0, 0, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, nil
}

func (in *installer) folders() (bool, error) {
	uid, gid, err := ids()
	if err != nil {
		return false, err
	}
	changed := false
	for _, d := range []struct {
		path     string
		mode     os.FileMode
		uid, gid int
	}{
		{install.ConfigDir, 0o755, 0, 0},
		{install.Home, 0o700, uid, gid},
		{install.WorkDir, 0o700, uid, gid},
	} {
		fi, err := os.Stat(d.path)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(d.path, d.mode); err != nil {
				return changed, err
			}
			changed = true
			fi, err = os.Stat(d.path)
		}
		if err != nil {
			return changed, err
		}
		if fi.Mode().Perm() != d.mode {
			os.Chmod(d.path, d.mode)
			changed = true
		}
		if st, ok := statOwner(fi); !ok || st[0] != d.uid || st[1] != d.gid {
			if err := os.Chown(d.path, d.uid, d.gid); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}

func (in *installer) binary() (bool, error) {
	self, err := os.Executable()
	if err != nil {
		return false, err
	}
	mine, err := os.ReadFile(self)
	if err != nil {
		return false, err
	}
	if cur, err := os.ReadFile(install.BinPath); err == nil && bytes.Equal(cur, mine) {
		return false, nil
	}
	tmp := install.BinPath + ".tegoya-tmp"
	if err := os.WriteFile(tmp, mine, 0o755); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, install.BinPath)
}

func (in *installer) claudeCode() (bool, error) {
	if fi, err := os.Stat(install.ClaudeBin); err == nil && !fi.IsDir() {
		return false, nil // it updates itself (C3)
	}
	if _, err := sh("runuser", "-u", install.User, "--", "bash", "-c", "cd ~ && curl -fsSL https://claude.ai/install.sh | bash"); err != nil {
		return false, err
	}
	if _, err := os.Stat(install.ClaudeBin); err != nil {
		return true, fmt.Errorf("the Claude Code installer finished but %s is missing", install.ClaudeBin)
	}
	return true, nil
}

func (in *installer) settings(reader *bufio.Reader, tokenFile string) (bool, error) {
	if cfg, err := config.Load(install.ConfigFile); err == nil {
		me, err := getMe(cfg.TelegramBotToken)
		if err != nil {
			fmt.Fprintf(in.out, "  [warn   ] the bot token in %s does not work: %v\n", install.ConfigFile, err)
		} else {
			fmt.Fprintf(in.out, "  [ok     ] bot @%s\n", me.Username)
		}
		return false, nil
	}
	var token string
	switch {
	case tokenFile != "":
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return false, err
		}
		token = strings.TrimSpace(string(b))
	case term.IsTerminal(int(os.Stdin.Fd())):
		fmt.Fprint(in.out, "\nBot token from @BotFather (typing is hidden): ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(in.out)
		if err != nil {
			return false, err
		}
		token = strings.TrimSpace(string(b))
	default:
		fmt.Fprint(in.out, "\nBot token from @BotFather: ")
		line, _ := reader.ReadString('\n')
		token = strings.TrimSpace(line)
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n=\"'") {
		return false, errors.New("that is not a bot token")
	}
	me, err := getMe(token)
	if err != nil {
		return false, fmt.Errorf("Telegram does not accept that token: %w", err)
	}
	fmt.Fprintf(in.out, "  [ok     ] bot @%s (%s)\n", me.Username, me.Name)
	_, err = writeIfDifferent(install.ConfigFile, install.SettingsFile(token), 0o600)
	return true, err
}

func getMe(token string) (telegram.Me, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return (&telegram.Client{Token: token, MaxRetries: 1}).GetMe(ctx)
}

func (in *installer) service() (bool, error) {
	changed, err := writeIfDifferent(install.UnitPath, install.Unit, 0o644)
	if err != nil {
		return false, err
	}
	if changed {
		if _, err := sh("systemctl", "daemon-reload"); err != nil {
			return true, err
		}
	}
	if out, _ := exec.Command("systemctl", "is-enabled", "tegoya").Output(); strings.TrimSpace(string(out)) != "enabled" {
		if _, err := sh("systemctl", "enable", "tegoya"); err != nil {
			return true, err
		}
		changed = true
	}
	active := exec.Command("systemctl", "is-active", "-q", "tegoya").Run() == nil
	switch {
	case !active:
		_, err = sh("systemctl", "start", "tegoya")
		changed = true
	case changed || in.changed:
		_, err = sh("systemctl", "restart", "tegoya")
		changed = true
	}
	return changed, err
}

func (in *installer) owner() error {
	st := state.Store{Dir: install.Home}
	if _, err := st.Owner(); err == nil {
		fmt.Fprintln(in.out, "\nDone. The bot has an owner; nothing else to do.")
		return nil
	}
	if (&setup.Setup{State: st}).Armed() {
		fmt.Fprintln(in.out, "\nDone. A one-time owner key from an earlier run is still waiting; run `sudo tegoya arm` for a new one.")
		return nil
	}
	cfg, err := config.Load(install.ConfigFile)
	if err != nil {
		return err
	}
	fmt.Fprintln(in.out, "\nDone. Now the owner claims the bot:")
	if arm(cfg, false, in.out, in.out) != 0 {
		return errors.New("arm failed")
	}
	return nil
}

func cmdUninstall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	purge := fs.Bool("purge", false, "also delete the settings, the state and the "+install.User+" user with its home")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(stderr, "tegoya uninstall must run as root")
		return 1
	}
	in := &installer{out: stdout}
	exec.Command("systemctl", "disable", "--now", "tegoya").Run()
	for _, p := range []string{install.UnitPath, install.SudoersPath, install.SysctlPath} {
		_, err := os.Stat(p)
		in.step("remove "+p, err == nil)
		os.Remove(p)
	}
	exec.Command("systemctl", "daemon-reload").Run()
	_, err := os.Stat(install.BinPath)
	in.step("remove "+install.BinPath, err == nil)
	os.Remove(install.BinPath)
	if *purge {
		exec.Command("pkill", "-KILL", "-u", install.User).Run()
		if _, err := user.Lookup(install.User); err == nil {
			_, err := sh("userdel", "--remove", install.User)
			in.step("remove user "+install.User+" and "+install.Home, err == nil)
		}
		for _, p := range []string{install.Home, install.ConfigDir} {
			os.RemoveAll(p)
		}
		in.step("remove "+install.ConfigDir+" and "+install.Home, true)
		fmt.Fprintln(stdout, "\nPurged. The firewall rules and the swap file stay; they are system settings.")
		return 0
	}
	fmt.Fprintf(stdout, "\nRemoved. Settings (%s) and state (%s) are kept; `tegoya uninstall --purge` deletes them.\n", install.ConfigDir, install.Home)
	return 0
}
