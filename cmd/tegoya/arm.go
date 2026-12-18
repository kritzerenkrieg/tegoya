package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/config"
	"github.com/kritzerenkrieg/tegoya/internal/setup"
	"github.com/kritzerenkrieg/tegoya/internal/state"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// cmdArm creates the one-time key the owner claims the bot with (D1).
func cmdArm(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("arm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultPath, "settings file")
	replace := fs.Bool("replace-owner", false, "hand the bot to a new owner")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "tegoya arm:", err)
		return 1
	}
	return arm(cfg, *replace, stdout, stderr)
}

func arm(cfg *config.Config, replace bool, stdout, stderr io.Writer) int {
	su := &setup.Setup{State: state.Store{Dir: cfg.StateDir}}
	key, exp, err := su.Arm(replace)
	if errors.Is(err, setup.ErrOwnerExists) {
		fmt.Fprintln(stderr, "tegoya arm:", err)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "tegoya arm:", err)
		return 1
	}
	// the daemon runs as the owner of the state directory and must read the file
	if fi, err := os.Stat(cfg.StateDir); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			os.Chown(filepath.Join(cfg.StateDir, "arm.json"), int(st.Uid), int(st.Gid))
		}
	}
	link := ""
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if me, err := (&telegram.Client{Token: cfg.TelegramBotToken, MaxRetries: -1}).GetMe(ctx); err == nil && me.Username != "" {
		link = "https://t.me/" + me.Username
	}
	fmt.Fprintf(stdout, "\nOne-time owner key (shown only now, valid until %s):\n\n    %s\n\n", exp.Local().Format("2006-01-02 15:04 MST"), key)
	if link != "" {
		fmt.Fprintf(stdout, "The owner opens %s and sends:\n\n    /login %s\n\n", link, key)
	} else {
		fmt.Fprintf(stdout, "The owner sends the bot:\n\n    /login %s\n\n", key)
	}
	if replace {
		fmt.Fprintln(stdout, "Whoever claims it becomes the new owner; the current owner keeps the bot until then.")
	}
	return 0
}
