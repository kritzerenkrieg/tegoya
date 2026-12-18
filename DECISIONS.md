# Decisions

Working list for deciding features, approach and technical details. This file overrules `ARCHITECTURE.md` and `ROADMAP.md` wherever they disagree.

Each item has a code: the letter is the `ROADMAP.md` phase, the number is its sequence within that phase. Codes are stable and never reused. A new feature takes the next unused letter. After `Z`, letters continue as `AA`, `AB` ... `AZ`, then `BA` and onward, like spreadsheet columns. So the code after `Z3` in a new phase is `AA1`: the letters are the phase and the trailing number is the sequence.

Status:
- **Decided**: settled and binding. State the choice and the reason in a few words.
- **Inspect**: needs a look first (spike, library, benchmark, test). Research only.
- **TBD**: read, but not discussed yet. Ask, don't guess.
- **Question**: an open point written as a row in this table (usually by the agent) and not yet read by the human. Asking in chat does not raise it: the row comes first, with the next unused code in its phase. Triage it by moving it to TBD, Inspect or Decided. Treat it like TBD until then.

A phase starts only when its rows are Decided.

Rows never hold secrets or infrastructure details (passwords, tokens, usernames, IP addresses, hostnames, internal domains). Name the setting or environment variable that holds the value instead.

| Letter | Roadmap phase |
|---|---|
| A | Phase A: Decisions and spikes |
| B | Phase B: Core binary, config and notify |
| C | Phase C: Agent runner, bridge and events |
| D | Phase D: Setup and login |
| E | Phase E: Installer |
| F | Phase F: Operator MCP server |
| G | Phase G: Parity test and release |

| Code | Topic | Status | Decision / Question |
|---|---|---|---|
| A1 | Goal | Decided | Rewrite the Telegram-controlled agent package in Go with the same behavior (parity list: `ARCHITECTURE.md` section D), extended by A3. Reason: one toolchain, static binaries instead of Bun + bash + Python + Node. |
| A2 | Name | Decided | `tegoya` for the project, the repository, the binary and the systemd unit prefix. Reason: one name everywhere (renamed from `agent-go-telegram` on 2026-12-18). |
| A3 | What becomes Go | Decided | Everything we wrote moves to Go: session runner, watchdogs, token refresh, expiry check, autopilot, notify, login bot, installer, operator MCP server, Telegram channel (A4). Besides the Anthropic/Claude login, also support the OpenAI and OpenRouter API formats (how: A17). |
| A4 | Telegram channel | Decided | Write our own Telegram channel in Go; no official plugin, no Bun on the VPS. How it plugs into the agent: A5. |
| A5 | Spike: Go channel server | Decided | **Decision: option 2, headless stream-json.** tegoya runs one long-lived `claude -p --input-format stream-json --output-format stream-json` process, writes each owner message to its stdin, reads its events and sends the replies to Telegram itself; extra Telegram tools (react, files) are a normal Go MCP server. Reason: works with OpenRouter, where channels are off; no screen reading. Spike evidence: **Findings (2026-12-18, Claude Code 2.1.352, OpenRouter):** a stdlib-only Go MCP server works: Claude Code finished the handshake (it first probes `server/discover`, then falls back to `initialize`), listed its `reply` tool and shows it as connected. The channel push does not: with API-key billing Claude Code prints "Channels are not currently available" and ignores `--dangerously-load-development-channels server:<name>`. The binary also has "channels are not available on third-party providers" and an org allow-list (`allowedChannelPlugins`); a non-approved channel always needs the development flag, which shows a confirmation at startup. With a claude.ai login it is untested. Alternative tested: one long-running `claude -p --input-format stream-json --output-format stream-json` process fed user messages on stdin: two messages in one session, context kept, Bash tool used, answers arrive as structured `result` events with `is_error`. **Options:** (1) channel protocol (Go MCP server with `claude/channel`): Claude login only, needs the development flag and its startup dialog; (2) headless stream-json: tegoya owns the Claude Code process, writes each Telegram message to stdin, reads events, sends replies itself; extra Telegram tools (react, files) stay a normal Go MCP server; works with OpenRouter, Claude login untested; (3) interactive TUI in tmux, tegoya types messages in and the Go MCP server provides `reply`: any auth, keeps screen reading. |
| A6 | Process model | Decided | One long-running daemon with internal loops (health, screen watch, token refresh, expiry check) under one systemd unit, plus the login bot. Reason: fewer units, shared state, no race between watchdogs. |
| A7 | Session host | Decided | No terminal: Claude Code runs headless as a child process of tegoya (A5). No tmux, no screen reading. Reason: follows from A5 option 2, as proposed and accepted. |
| A8 | On-disk layout | Decided | New layout, no compatibility with the old package's files. Reason: complete refactor, nothing is migrated (A15). |
| A9 | Owner messages | Decided | English. |
| A10 | Dependencies | Decided | Stdlib-first; allowed: MCP Go SDK (`github.com/modelcontextprotocol/go-sdk`), `golang.org/x/crypto/ssh`; Telegram over plain `net/http`. Go 1.24. Others: ask first. |
| A11 | Build and deploy | Decided | Cross-compile static `linux/amd64` (and `arm64`) `tegoya` binaries with `CGO_ENABLED=0` on the laptop, copy them to the target over SSH; an `install` subcommand replaces `setup-vps.sh`. |
| A12 | Operator MCP key | Decided | Read the SSH private key from a path given in configuration (environment variable or flag); never embedded, never in the repo. |
| A13 | Test accounts | Decided | A new Telegram bot for testing. The user tests the agent with OpenRouter. Values are set through configuration, never in the repo. |
| A14 | Repository | Decided | New standalone git repository named `tegoya`. Location and remote: A20. |
| A15 | Live client installs | Decided | Client VPSes are never modified by this project: read-only reference at most. No migration or cut-over of live installs. |
| A16 | Reference freeze | Decided | Delegated to the agent by the user: the old package as of 2026-12-18, including the 1-minute screen watcher, is the frozen behavior reference. Later fixes to the old package are not ported unless a new row says so. Reason: a fixed target for the parity test. |
| A17 | Agent for every provider | Decided | Claude Code does the agent work for every provider: the Claude subscription login as today, OpenRouter through Claude Code's base-URL setting, OpenAI-format APIs through a translation layer inside tegoya. opencode was considered and dropped (A25). Reason: keeps the parity list valid. How each provider connects: A27. |
| A18 | Provider credentials | Decided | The owner sends the provider API key to the bot as a Telegram message; it is stored owner-only (0600) on the VPS. The Claude subscription login stays as one of the options (A3). |
| A19 | Limits on API providers | Decided | Same behavior as the Claude usage limit: tell the owner, pause, answer queued messages with a "paused until" note, resume when the provider allows (retry time from the provider's response when it gives one). |
| A20 | Repository location | Decided | Local path `~/Projects/tegoya`, its own git repository. Remote: A23. |
| A21 | Telegram features | Decided | Text in and out, replies to a specific message, photos and files both ways, reactions, typing indicator, long-message splitting. Owner-only access through the one-time key. |
| A22 | Reference screens source | Decided | **Moot after A5:** there are no screens to record. Tests use recorded stream-json event logs instead. Original decision: Record the fixtures on the test VM. The limit-menu fixture is written by hand from the exact text already seen, since that menu can't be provoked there. Reason: no client data ever reaches the repo. |
| A23 | Repository remote | Decided | Public GitHub repository `tegoya` under the user's `kritzerenkrieg` account. Safety: the repo never holds secrets or infrastructure details (AGENTS.md Never list), and a secret scan runs before each push. |
| A24 | Key message cleanup | Decided | The bot deletes the owner's message that carried the API key right after storing it, and confirms with a reply that does not show the key. |
| A25 | opencode | Decided | Not used. Claude Code is the only agent (A17). |
| A26 | opencode spike | Decided | Dropped, since opencode is not used (A25). |
| A27 | Spike: OpenRouter through Claude Code | Decided | **Decision: option (1), any OpenRouter model;** the owner chooses, and compatibility is the owner's call. **Findings (2026-12-18, Claude Code 2.1.352, model `deepseek/deepseek-v4.1-flash-1017`, a non-Anthropic model):** works with no proxy. Settings: `ANTHROPIC_BASE_URL=https://openrouter.ai/api`, key in `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` empty, model in `ANTHROPIC_DEFAULT_{SONNET,OPUS,HAIKU}_MODEL` and `CLAUDE_CODE_SUBAGENT_MODEL`. Print mode: a tool task (write a file, run commands, save a result) finished correctly in 4 turns, 3.8 s. Interactive TUI in tmux: streaming and tools work; `/status` shows the token and base URL; the banner says API Usage Billing (no claude.ai login, so token refresh and sign-in expiry don't apply). Quirks: Claude Code appends `[1m]` to the model name and prints an `unrecognized_model` warning line before the JSON in print mode, so parsers must skip it. Its reported cost is wrong (it said $0.14; OpenRouter billed about $0.0025 for all runs): read usage from OpenRouter's `GET /api/v1/key` instead. Errors: a bad key prints `Failed to authenticate. API Error: 401 User not found.` and exits 1. Out-of-credit and rate-limit errors were not provoked; per OpenRouter's docs they come in Anthropic's format (`billing_error` 402, `rate_limit_error` 429, `overloaded_error` 503), with `Retry-After` on 429/503. Memory: about 150 MB peak in print mode, 180 MB interactive. Only one model and short tasks tested; OpenRouter guarantees only Anthropic-served models. **Options:** (1) any OpenRouter model, compatibility is the owner's choice; (2) default to an Anthropic model on OpenRouter and allow others with a warning; (3) an allow-list of models tested with Claude Code. |
| A28 | OpenAI-format through Claude Code | Decided | Postponed to a later feature phase. Reason: OpenRouter covers the first release (A27); the translation layer comes back as a new lettered phase when wanted. |
| A29 | Claude login in headless mode | Decided | On hold: no Claude-provider testing for now. The Claude-login parts are built and tested against fakes only, until the user resumes it. |
| A30 | Messages while a turn runs | Decided | Queue: a message sent while the agent is working waits until the current turn ends, then goes in, in order. |
| A31 | Restart and resume | Decided | Start a fresh conversation after a crash, restart or update. The owner can also start one on demand with `/new`. |
| A32 | Operator view of the session | Decided | Replace the screen tools with one that shows the agent's recent activity (from its event log) and one that sends it a message as the owner. |
| A33 | Claude login without a terminal | Decided | `claude setup-token`: the owner signs in once (link, code relayed through Telegram), tegoya stores the long-lived token 0600 and passes it to Claude Code as `CLAUDE_CODE_OAUTH_TOKEN`. How long the token lives and what replaces token refresh and the sign-in expiry warning: to confirm when A29 resumes. |
| B1 | Go module path | Decided | `github.com/kritzerenkrieg/tegoya`. Reason: matches the repository (A23). |
| B2 | License | Decided | MIT. |
| B3 | Config and state location | Decided | Settings in one `KEY=value` file `/etc/tegoya/tegoya.env` (0600), state in `/var/lib/tegoya/`, logs to the systemd journal. The repo ships a commented `.env.example` with every setting and no real values. |
| B4 | Service user and privileges | Decided | Full admin: the agent runs as a user with passwordless sudo and can change anything on the machine, like the old package. The README and the installer show a prominent warning: running an autonomous AI with root access is entirely at the operator's own risk; containing it is the operator's responsibility; nobody, the author included, guarantees its safety or security. |
| B5 | Logs | Decided | systemd journal only (`journalctl -u tegoya`); no separate log files. A32's "recent activity" tool reads the journal. |
| B6 | CI | Decided | GitHub Actions on push and pull request: `go build`, `go vet`, `go test`, `gofmt` check, and a secret scan. |
| C1 | Provider error: when to tell the owner | Decided | On the first `api_retry` event with status 401, 403 or 402, tell the owner at once (bad key, or out of credit) and stop the turn. For 429 and 5xx, let Claude Code retry; tell the owner only if the turn still fails. Reason: the bad-key recording shows about 3 minutes of useless retries. |
| C2 | `/new` and the agent's memory | Decided | `/new` clears only the conversation (sent to Claude Code as `/clear`); the agent's memory files stay. No `/forget`. |
| C3 | Claude Code version | Decided | Claude Code updates itself. Reason: the owner's choice; to soften format changes, the event reader ignores event types and fields it does not know, and the fixtures are re-recorded when something breaks. |
| C4 | Service user and workspace | Decided | The daemon and the agent run as the system user `tegoya` with passwordless sudo (B4), home `/var/lib/tegoya`; the agent works in `/var/lib/tegoya/work`. The settings file stays root-owned, 0600, and systemd passes it in. |
| C5 | Answer formatting | Decided | Convert the model's Markdown to Telegram HTML (bold, italic, inline code, code blocks, links, headings as bold); if Telegram rejects the HTML, send the same part as plain text. |
| C6 | Progress while the agent works | Decided | Typing indicator plus one short status message, edited as the agent works ("running a command", "reading a file") at most every few seconds, and deleted when the answer arrives. |
| C7 | `/abort` | Decided | Handled at once, even mid-turn: interrupt the turn through Claude Code's headless interrupt (the conversation is kept; `testdata/streamjson/interrupt.jsonl`), drop every message waiting in the queue, and confirm. If the interrupt has not ended the turn within 10 seconds, restart the agent (fresh conversation). Reason: when things go wrong, the next queued instruction must not run. |
| C8 | Turns without a text answer | Decided | If the final answer is exactly `NO_REPLY`, tegoya sends nothing; the system prompt tells the agent so. Any other empty answer still gets the "(no text answer)" note. |

