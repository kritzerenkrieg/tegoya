// Command tegoya runs an always-on Claude Code agent controlled from Telegram.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/kritzerenkrieg/tegoya/internal/config"
	"github.com/kritzerenkrieg/tegoya/internal/notify"
	"github.com/kritzerenkrieg/tegoya/internal/state"
	"github.com/kritzerenkrieg/tegoya/internal/telegram"
)

// version is set at build time: -ldflags "-X main.version=..."
var version = "dev"

const usage = `tegoya: an always-on Claude Code agent controlled from Telegram.

WARNING: the agent has full root access to this machine. Containing it is
your responsibility alone; nobody, the author included, guarantees it is safe.

Usage:
  sudo ./tegoya install [-bot-token-file FILE] [-accept-risk]
  sudo tegoya uninstall [-purge]
  tegoya run
  tegoya arm [-config FILE] [-replace-owner]
  tegoya notify [-config FILE] [-topic NAME -every DURATION] MESSAGE...
  tegoya version

Commands:
  install   Set up this machine (Debian 13): packages, swap, firewall, the
            tegoya user with passwordless sudo, Claude Code, settings, the
            systemd service, then the one-time owner key. Run it again to
            upgrade; settings and state are kept.
  uninstall Remove the service, binary and sudo rule; -purge also deletes
            the settings, the state and the tegoya user.
  run       Run the agent and the Telegram bridge (the systemd service runs
            this). Settings come from the environment.
  arm       Print a one-time key (valid 24 h) the owner claims the bot with:
            /login <key>. Needs -replace-owner to hand an owned bot over.
  mcp       The agent's own tools (send a message or file, react); Claude
            Code starts it, nobody else needs to.
  notify    Send MESSAGE to the bot's owner. With -topic, the message is skipped
            if one on the same topic went out within -every (default 1h).
  version   Print the version.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "tegoya", version)
		return 0
	case "notify":
		return cmdNotify(args[1:], stdout, stderr)
	case "run":
		return cmdRun(args[1:], stderr)
	case "mcp":
		return cmdMCP(args[1:], stderr)
	case "arm":
		return cmdArm(args[1:], stdout, stderr)
	case "install":
		return cmdInstall(args[1:], os.Stdin, stdout, stderr)
	case "uninstall":
		return cmdUninstall(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "tegoya: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func cmdNotify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultPath, "settings file")
	topic := fs.String("topic", "", "rate-limit topic (a-z, 0-9, -)")
	every := fs.Duration("every", time.Hour, "minimum time between messages on the same topic")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		fmt.Fprintln(stderr, "tegoya notify: no message given")
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "tegoya notify:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	n := notify.Notifier{
		Sender: &telegram.Client{Token: cfg.TelegramBotToken},
		State:  state.Store{Dir: cfg.StateDir},
	}
	sent, err := n.Owner(ctx, *topic, *every, text)
	switch {
	case errors.Is(err, state.ErrNoOwner):
		fmt.Fprintln(stderr, "tegoya notify:", err)
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "tegoya notify:", err)
		return 1
	case !sent:
		fmt.Fprintf(stdout, "skipped: a %q message went out within %s\n", *topic, *every)
	default:
		fmt.Fprintln(stdout, "sent")
	}
	return 0
}
