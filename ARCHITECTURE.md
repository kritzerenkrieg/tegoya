# tegoya

How the system is built. `DECISIONS.md` overrules this file wherever they disagree. Cite decision codes (`B2`) instead of restating the choice or its reason. Update this file at the end of every phase so it describes the system as built.

**Status: Phases B and C built** (binary, settings, notify; agent runner, Telegram bridge, agent tools, health), running on the test VM with OpenRouter. Setup and login (Phase D), the installer (E) and the operator MCP server (F) are planned. Parts marked *(open)* wait for the Claude-provider check that is on hold (A29). Section D is the parity list: what the old Bun/bash package does, frozen as reference (A16), and how tegoya covers it (A1). tegoya runs Claude Code headless (A5, A7), so the old package's terminal handling (tmux, screen reading, dialog answering) has no counterpart.

```mermaid
flowchart LR
    Owner["Owner (Telegram)"] <--> TG["Telegram Bot API"]
    TG <--> Daemon["tegoya daemon (A6)"]
    Daemon -->|stdin: owner messages| Claude["Claude Code<br/>headless stream-json (A5)"]
    Claude -->|stdout: events| Daemon
    Claude <-->|MCP stdio| Tools["tegoya mcp<br/>send_message, send_file, react"]
    Tools -->|control socket| Daemon
    Claude <--> Provider["Model provider<br/>Claude login, OpenRouter (A17)"]
    Daemon --- State[("State: owner, provider,<br/>offset, alerts (B3)")]
    Operator["Operator's Claude Code"] -->|MCP stdio| OpMCP["Operator MCP server (A12)"]
    OpMCP -->|SSH| VPS["Agent VPS"]
```

## A. Purpose and scope

An always-on Claude Code on a small VPS that the owner controls from Telegram. Setting up the model provider, keeping the agent running, and recovering from expired logins, provider limits and errors all happen with nobody at a terminal.

**Goals**
- The old package's behavior (section D), in Go (A1, A3).
- Static binaries and one installer; no Bun, bash scripts, Python or tmux on the VPS (A4, A7, A11).
- Providers: Claude subscription login and OpenRouter (A3, A17); OpenAI-format later (A28).

**Non-goals**
- Rewriting Claude Code itself.
- Using the operator's own Claude account on an agent VPS (A13).
- New features before parity (A16), apart from providers (A3).
- Changing or migrating live client installs (A15).

## B. Context

| Actor / external system | Direction | Interface |
|---|---|---|
| Owner | both | Telegram chat with the bot |
| Telegram Bot API | both | HTTPS long polling (`getUpdates`), `sendMessage` and friends; tegoya is the only poller |
| Claude Code CLI | both | child process: `claude -p --input-format stream-json --output-format stream-json` (A5); `claude auth` for the Claude login |
| Model provider | out | used only by Claude Code: Claude subscription login, or OpenRouter via `ANTHROPIC_BASE_URL` + `ANTHROPIC_AUTH_TOKEN` (A17, A27) |
| systemd | in | one unit runs the daemon (A6) |
| Operator | in | Operator MCP server over SSH (A12, A32) |

## C. Components

| Component | Responsibility | Old package (reference) | tegoya |
|---|---|---|---|
| Telegram bridge | Poll Telegram, check the sender is the owner, queue messages one turn at a time, save files to the inbox, send answers as Telegram HTML with a plain-text fallback, typing plus one status message, long-message splitting | official plugin (Bun) | **built:** `internal/bridge`, `internal/format` (A4, A21, A30, C5, C6) |
| Agent runner | Start Claude Code headless with the provider settings, write messages to stdin, read events, restart with a fresh conversation (backoff on quick crashes), `/new` as `/clear` | `run-claude.sh` in tmux | **built:** `internal/agent` (A5, A7, A31, C2) |
| Event watcher | Turn Claude Code events into actions: answers, errors, provider limits, auth failures | screen watcher reading tmux | **built:** `internal/events` + the bridge; a 401/403/402 retry stops the turn and pauses (C1). Claude usage limit and "paused until" catch-up: with the Claude provider (A19, A29) |
| Agent tools | Telegram actions Claude Code may call during a turn: `send_message`, `send_file`, `react` | part of the official plugin | **built:** `tegoya mcp`, started by Claude Code; it holds no secrets and calls the daemon's control socket (`internal/control`), so the bot token never reaches the agent (A21) |
| Setup and login | Claim the owner with a one-time key; take a provider API key from a message and delete that message; for the Claude provider, run `claude setup-token` with the owner and store the token | `login-bot.ts` (Bun) | **built:** `internal/setup`, `internal/openrouter`, `internal/claudelogin` and the bridge's commands (A18, A24, A33, D1–D6) |
| Token lifetime | Warn the owner before the Claude token ends (Claude provider only) | token refresh + expiry timers | daemon loop (A6, A33; details *(open)* until A29) |
| Health | Restart a dead agent process; swap warning | `claude-health.sh` | **built:** the runner restarts, the bridge alerts (`agent-restart`, every 10 min at most); `internal/health` warns at swap ≥ 75 %, hourly (A6) |
| Notifier | Message the owner, with per-topic rate limits | `tg-notify.sh` | **built:** `internal/notify`, `tegoya notify` (A9, B3) |
| Arm | Store the bot token and the hash of a one-time owner key | `arm-login.sh` | **built:** `tegoya arm [-replace-owner]` (D1) |
| Installer | Base packages, swap, firewall, Claude Code, workspace, unit | `setup-vps.sh` | **built:** `tegoya install`, `tegoya uninstall [-purge]`; decisions in `internal/install` (A11, E1–E4) |
| Operator MCP server | Shell, files and status tools over SSH; the agent's recent activity; send a message as the owner | `server.js` (Node), key embedded | Go, key read from a path (A10, A12, A32) |

## D. Key flows (parity list)

Each flow is behavior of the old package and how tegoya covers it. Owner messages are in English (A9).

**First setup**
1. Old: operator installs and arms; owner sends `/login <key>`; bot claims the owner, runs the claude.ai login with the owner (link, then code), installs the plugin, hands over to the agent.
2. tegoya (**built**): the operator downloads the binary from a release and runs `sudo ./tegoya install` (E2). It shows the root-access warning and wants `yes` (or `-accept-risk`), then: base packages; a 2 GB swap file if RAM is under 2 GB and there is no swap, swappiness 10; ufw denying incoming except the ports `sshd -T` reports (22 if none), SSH allowed before ufw is enabled; the `tegoya` user and its sudo rule, checked with `visudo -c`; the folders; the binary in `/usr/local/bin`; Claude Code, installed as `tegoya` with the official installer; the settings with the bot token, from a hidden prompt or `-bot-token-file`, checked with `getMe` (E3); the unit, enabled and started; and, with no owner, `arm` (E1). Each step reports `ok` or `changed`; a second run changes nothing and is the upgrade: settings and state stay, the service restarts only if the binary, settings or unit changed (E4). `uninstall` removes the unit, sudo rule, sysctl file and binary; `-purge` also the settings, the state and the user. The firewall and the swap file stay.
3. `tegoya arm` prints a 4-word key from a 256-word list (32 bits), valid 24 hours, and the `t.me/<bot>` link; only `sha256("tegoya-arm-v1\0" + key)` is stored in `arm.json`. With an owner it refuses unless `-replace-owner` (D1). The daemon starts with no owner and no provider and waits.
4. The owner sends `/login <key>`: compared in constant time; a sender gets 5 tries an hour, then is ignored for an hour; after 20 wrong tries in all the key is burned; replies give no hint (D2). The key message is deleted. With `-replace-owner`, the new owner takes over on the claim.
5. The owner sends an OpenRouter key. Any message that looks like one (`sk-or-…`) is caught before the agent, deleted, checked with `GET /api/v1/key` (rejected keys are not stored), stored 0600 with the model kept, and confirmed with the credit left, never the key (D4, D5). The agent starts, or restarts with a fresh conversation, and tegoya says it is ready. `/login` alone asks for a new key.
6. `/model` shows the model; `/model <id>` checks it against OpenRouter's list and restarts; `/model default` goes back to Claude Code's defaults (D3).
7. Claude provider (D6, hidden): with `TEGOYA_CLAUDE_LOGIN=1`, `/login claude` runs `claude setup-token` on a pseudo-terminal, sends the sign-in link, takes the next message as the code (deleted), and stores the token (`sk-ant-oat…`, 1 year) as provider kind `claude`, passed as `CLAUDE_CODE_OAUTH_TOKEN`. Tested against a fake; the real run waits for A29.

**Owner message (the main loop)**
1. Old: the plugin pushes the message into the interactive session; Claude answers through the plugin's reply tool.
2. tegoya (**built**): the bridge gets the message, checks the sender (owner only, private chat), saves any photo or file to the inbox and passes its path, shows typing and a status line per tool call (C6), writes it to Claude Code's stdin; when the `result` event arrives, sends the answer as Telegram HTML (C5), split if long. A `result` with `is_error` is reported as an error, whatever its `subtype`. Messages sent during a running turn wait in a queue and go in, in order, when it ends (A30). `/new` sends `/clear`: a fresh conversation, the agent's memory files stay (C2). `/abort` (or `/stop`) is handled at once on the polling side: it drops the queue, sends Claude Code a headless `interrupt` control request, which stops the turn and keeps the conversation, and restarts the agent if the turn has not ended within 10 seconds (C7). A final answer of exactly `NO_REPLY` sends nothing, so the agent can only react (C8).

**Re-login and key change**
1. Old: `/login`, a missing login, an auth error on screen or a refused token refresh starts the login bot, which stops the agent while it runs.
2. tegoya (**built** for OpenRouter): a 401/403/402 retry pauses the agent and asks for a new key; the owner sends it, or `/login` then the key; it is checked, stored, and the agent restarts (C1, D4). With the Claude provider the owner redoes `/login claude` (A33); no second process.

**Provider limits** (A19)
1. Old: the Claude usage-limit menu on screen; pick "Stop and wait", tell the owner the reset time, answer new messages with "paused until", catch up after the reset.
2. tegoya: 401, 403 or 402 on the first `api_retry` event stop the turn, tell the owner and pause; a new key unpauses on the next message (**built**, C1). 429 and 5xx: Claude Code retries; the owner hears only if the turn fails (**built**). The Claude usage limit, with "paused until" notes and catch-up after the reset, comes with the Claude provider *(open, A29)*.

**Keep-alive**
1. Old: every 5 minutes, restart a missing tmux session, Claude process or Telegram poller; swap warning.
2. tegoya (**built**): the runner restarts Claude Code when it exits, with a fresh conversation (A31): at once after a run over 5 minutes, otherwise after a pause that doubles up to a minute. A crash mid-turn tells the owner to resend; one between turns alerts at most every 10 minutes. Swap ≥ 75 % warns at most hourly. systemd restarts tegoya itself. The poller can't be taken over: tegoya is the only one polling.

**Token refresh and sign-in expiry** (Claude provider only)
1. Old: a one-shot `claude -p` when the access token has under 4 minutes left; a daily warning before the sign-in ends.
2. tegoya: the long-lived `setup-token` token replaces the refresh (A33); a warning before it ends; how long it lives is *(open)* until A29. Not used for OpenRouter (A27).

**Dialogs** (old only)
1. Old: answer first-run, trust, bypass and auto-mode dialogs; decline MCP input requests after 5 minutes; report unknown dialogs.
2. tegoya: none of these exist in headless mode (A7).

**Operator access**
1. Old: shell, files, status, and the tmux screen (`claude_session_screen`, `claude_session_send`, `start_claude_session`).
2. tegoya: the same shell, file and status tools, plus the agent's recent activity and sending it a message as the owner (A32).

## E. Data

Layout is new (A8). Settings: `/etc/tegoya/tegoya.env` (root, 0600), every key in `.env.example` (B3); systemd passes them to the daemon as environment variables (C4). State: `/var/lib/tegoya/`, the home of the `tegoya` user (0700, C4); the agent works in `work/`, files from the owner go to `work/inbox/`. The control socket is `/run/tegoya/control.sock` (0600). **Built** rows are marked; the rest is planned.

| Entity | Fields that matter | Lifetime |
|---|---|---|
| Bot token | `TELEGRAM_BOT_TOKEN` in the settings file (**built**) | until revoked |
| Owner | numeric Telegram ID in `owner`, 0600 (**built**) | until re-armed |
| One-time key | `arm.json`: salted SHA-256, expiry, wrong-try count, 0600 (**built**) | deleted on claim, expiry or burn |
| Provider settings | `provider.json`: kind (`openrouter` or `claude`), key or token, model, 0600 (**built**) | until changed by the owner |
| Claude token | `setup-token` token, 0600, passed as `CLAUDE_CODE_OAUTH_TOKEN` (A33) | until it ends or the owner redoes it |
| Telegram offset | `offset`: the next update to read (**built**) | always |
| Alert state | `alerts/<topic>`, the file's modification time is the last alert (**built**); limit-until time later | until cleared |
| Logs | systemd journal only (B5) | journal retention |

## F. Interfaces and contracts

| Interface | Kind | Spec location |
|---|---|---|
| Owner commands | Telegram text (**built**): `/new`, `/abort` (`/stop`), `/help`, `/login <key>`, `/login`, `/model [id|default]`, a provider key, and with D6 on `/login claude` plus the sign-in code | section D |
| Claude Code headless | stream-json over stdin and stdout | `testdata/streamjson/README.md`; `internal/events` |
| Agent tools | MCP stdio (`tegoya mcp`) → HTTP over the control socket: `POST /send_message`, `/send_file`, `/react` | `internal/control`, `cmd/tegoya/mcp.go` |
| `tegoya` subcommands | CLI (**built**): `install [-bot-token-file FILE] [-accept-risk]`, `uninstall [-purge]`, `arm [-replace-owner]`, `run`, `mcp`, `notify [-config FILE] [-topic NAME -every DURATION] MESSAGE`, `version`, `help` | `cmd/tegoya/main.go` usage text |
| Operator MCP tools | MCP stdio | section D, A32 |

## G. Stack

| Need | Choice | Decision |
|---|---|---|
| Language | Go 1.24 | A1, A10 |
| Agent | Claude Code, headless stream-json | A5, A17 |
| Session host | none: child process, no terminal | A7 |
| Process model | one daemon | A6 |
| Telegram | own Go code over the Bot API | A4 |
| Libraries | stdlib-first, MCP Go SDK v1.4.0 (the last release on Go 1.24), x/crypto/ssh | A10 |
| Packaging | static `tegoya` binaries, `install` subcommand | A11 |
| Providers | Claude login; OpenRouter via base URL | A3, A17, A27 |

## H. Quality targets

| Attribute | Target | How checked |
|---|---|---|
| Parity | every flow in section D works on the test VM | Phase G checklist |
| Memory | daemon under 30 MB RSS; Claude Code was about 150 MB headless in A27 | `ps` on the test VM |
| Robustness | event parsing skips non-JSON lines and unknown events, since Claude Code updates itself (C3) | unit tests on `testdata/streamjson` |
| Secrets | no tokens, keys, hosts or IDs in the repo | secret scan before each push (A23) |

## I. Constraints

- Target: Debian 13, about 1 GB RAM and 1–2 vCPU, `amd64` and `arm64` (A11).
- Live client installs are read-only for this project (A15).
- Claude Code's channel push is unavailable with API-key billing (A5), so tegoya never relies on it.
- Claude Code's own cost figure is wrong on OpenRouter (A27); spending comes from the provider.
- With the Claude provider, the token from `claude setup-token` lasts a year (Claude Code 2.1.352 says so); the warning before it ends waits for A29 (A33).
- `install` needs root, Debian's `apt-get`, `ufw` and systemd; uninstall leaves the firewall rules and swap file.

## J. Repository layout

```
cmd/tegoya/          the tegoya command: install, uninstall, arm, run, mcp, notify, version
internal/config/     settings from the file or the environment; every key is in .env.example (B3, C4)
internal/state/      owner, provider, Telegram offset and alert state (B3)
internal/telegram/   Bot API client over net/http, retries 429 (retry_after) and 5xx (A4, A10)
internal/notify/     message the owner, per-topic rate limit (A9)
internal/events/     Claude Code stream-json reader (A5)
internal/agent/      runs and restarts Claude Code headless (A5, A31)
internal/bridge/     the chat: owner check, queue, status, answers, pause on bad key (A30, C1, C5, C6)
internal/format/     Markdown to Telegram HTML, splitting (C5)
internal/control/    control socket for the agent tools (A21)
internal/health/     swap warning (A6)
internal/setup/      owner key, claim limits, provider key and model (D1–D6)
internal/openrouter/ key check and model list (D3, D5)
internal/claudelogin/ `claude setup-token` on a pseudo-terminal (A33, D6)
internal/install/    what install writes and decides (E1–E4)
testdata/streamjson/ recorded headless sessions (A5)
.github/workflows/   CI: gofmt, vet, test, static builds, secret scan (B6)
```

Planned: `cmd/opmcp/` (operator MCP server, Phase F).
