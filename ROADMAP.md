# Roadmap

Planned work, in order. `DECISIONS.md` overrules this file wherever they disagree. Phases are lettered (Phase A, Phase B, and so on; after Z comes AA, AB ...) and match decision codes. A phase starts only when its decisions are Decided.

```mermaid
flowchart LR
    A["Phase A<br/>Decisions and spikes"] --> B["Phase B<br/>Core, config, notify"] --> C["Phase C<br/>Runner, bridge, events"] --> D["Phase D<br/>Setup and login"] --> E["Phase E<br/>Installer"] --> F["Phase F<br/>Operator MCP"] --> G["Phase G<br/>Parity and release"] --> R
    subgraph R["Cycle"]
        direction LR
        Fe["Feature"] --> M["Maintenance"] --> Fe
    end
```

**Task format:** `- [ ] <task> (<codes>). Done when: <check>`
- Codes are the decisions the task depends on.
- The check is something the agent can run or observe: a command, a test, a visible behavior.
- A task fits one session and one reviewable diff. If it doesn't, split it.
- Every phase ends with an `ARCHITECTURE.md` update task. The phase isn't complete until it is ticked.
- Tasks run top to bottom. `[P]` after the checkbox marks a task that can run in parallel with its neighbors because it touches different files.

## Phase A: Decisions and spikes

**Goal:** settle what blocks Phase B.
**Exit:** every A row in `DECISIONS.md` is Decided.

- [x] Triage A1–A16 with the user (A1–A16). Done when: no A row is Question or TBD among A1–A16.
- [x] Triage A17–A24 with the user (A17–A24). Done when: A17–A24 are Decided.
- [x] Triage A25 and A26 (A25, A26). Done when: both are Decided.
- [x] Triage A27 (A27). Done when: A27 is Inspect or Decided.
- [x] Settle A28 after the A27 spike (A28). Done when: A28 is Decided.
- [x] Spike: minimal Go channel server delivering one Telegram message into a Claude Code session and replying (A5). Done when: the finding (works / doesn't, with the Claude Code version and evidence) and the options are recorded in the A5 row for the user to decide.
- [x] ~~Spike: tmux versus a Go-owned PTY (A7).~~ Not needed: A7 Decided as no terminal (A5).
- [x] Triage A29–A33 (A29–A33). Done when: A29–A33 are Decided.
- [x] Spike: Claude Code on the test VM with OpenRouter (A17, A27). Done when: one task with tool use completes, and the findings and options are recorded in the A27 row for the user to decide.
- [x] [P] Record stream-json event logs on the test VM (normal answer, tool use, bad key, long answer, `/clear`) as test fixtures (A5, A22). Done when: the logs exist in `testdata/` with no hostnames, IDs, tokens or keys in them.
- [x] Create the standalone repository and move these docs into it (A2, A14, A20). Done when: `git log` in the new repository shows the docs commit, and nothing of the project is left in the old location.
- [x] Prepare the test VM: base packages, Claude Code, the new test bot and OpenRouter access (A13, A17, A18). Done when: the agent answers one prompt through OpenRouter on the test VM and the test bot answers `getMe`.
- [x] Update `ARCHITECTURE.md` to match the decisions (A codes). Done when: no *(proposed)* mark remains for a Decided row.

## Phase B: Core binary, config and notify

**Goal:** one `tegoya` binary that builds, reads its config and state, and can message the owner.
**Exit:** `tegoya notify "test"` delivers a message to the test bot's owner from the test VM. **Met 2026-12-18:** the owner confirmed both messages arrived and the rate-limited one did not.
**Out of scope:** session handling, login.

- [x] `LICENSE` (MIT) and `README.md` with the root-access warning at the top (B2, B4). Done when: both files exist, and the warning says that the agent has full root access, that the risk is entirely the operator's, and that nobody, the author included, guarantees safety or security.
- [x] `.env.example` with every setting, commented, no real values (B3). Done when: every setting the code reads appears in it, checked by a test.
- [x] CI: GitHub Actions running build, vet, test, `gofmt` check and a secret scan (B6). Done when: the workflow passes on a push.
- [x] Module, layout, build and test commands; fill in `AGENTS.md` Commands (A2, A10, A11, B1). Done when: `go build ./...`, `go vet ./...` and `go test ./...` pass, and a static `linux/amd64` binary is built.
- [x] Config and state paths (A8, B3, B5). Done when: unit tests cover reading the settings file and the state directory from a temp root.
- [x] Telegram client: `sendMessage`, `getUpdates` with timeout and retry (A10). Done when: tests against a fake Bot API server pass.
- [x] `notify` subcommand with per-topic rate limits (A9). Done when: test shows a second alert within the gap is suppressed, and the test VM delivers one message.
- [x] Update `ARCHITECTURE.md` to match what was built (B codes). Done when: sections C, E, F and J match the code, and B codes are cited.

## Phase C: Agent runner, bridge and events

**Goal:** the owner chats with the agent through Telegram, and it stays up without anyone at a terminal.
**Exit:** on the test VM with OpenRouter, the owner sends a message and gets the agent's answer, a killed agent comes back, and a bad key or limit error reaches the owner as a message. **Met 2026-12-18:** the owner chatted, sent photos, got reactions, files and `/abort` working; a killed agent came back in 2 s with one alert; the bad key is covered by replaying the recorded session (`TestRecordedBadKey`). The Claude usage limit and token lifetime moved to Phase D, since they wait for A29.

- [x] Triage C1–C6 (C1–C6). Done when: C1–C6 are Decided.
- [x] Event reader: parse stream-json lines, skip non-JSON lines, typed events (A5). Done when: tests on `testdata/streamjson/` pass.
- [x] Agent runner: start Claude Code headless with the provider settings, write messages, restart on exit with a fresh conversation, `/new` as `/clear` (A5, A7, A17, A31, C2, C4). Done when: killing Claude Code on the test VM brings it back with a fresh conversation, and `/new` starts one too.
- [x] Telegram bridge: owner check, typing indicator, status message (C6), message in, answer out in Telegram HTML with plain-text fallback (C5), long-message splitting, queue for messages sent during a turn (A4, A21, A30, C5, C6). Done when: tests against a fake Bot API pass, and on the test VM a message gets an answer.
- [x] Agent tools (`tegoya mcp` + control socket): send message, send file, react (A5, A10, A21). Done when: on the test VM the agent reacts to a message and sends a file when asked.
- [x] Error handling: 401/403/402 on the first retry stop the turn, tell the owner and pause; a new key unpauses; 429 and 5xx only if the turn fails (A19, C1). Done when: tests replay the recorded bad-key session and assert the owner message and the pause.
- [x] `/abort` and `NO_REPLY` (C7, C8). Done when: tests cover abort mid-turn (queue dropped, conversation kept), abort with no answer within 10 s (restart), abort while idle, and a `NO_REPLY` turn sending nothing; on the test VM `/abort` stops a long command.
- [x] Health loop: restart a dead agent, swap warning (A6). Done when: tests cover each trigger; on the test VM killing the agent gives one restart and one alert.
- [x] Update `ARCHITECTURE.md` to match what was built (C codes). Done when: sections C and D match the code, and C codes are cited.

## Phase D: Setup and login

**Goal:** a new owner can claim the bot and set up a provider from Telegram alone.
**Exit:** on the test VM, arm → `/login <key>` → OpenRouter key sent as a message → agent ready, end to end. The Claude path is tested against fakes only while A29 is on hold.

- [ ] Claude usage limit: "paused until" notes and catch-up after the reset (A19, A29). Done when: tests replay a recorded usage-limit session. Waits for A29 (Claude-provider testing on hold).
- [ ] Claude token lifetime warning, Claude provider only (A6, A29, A33). Done when: tests with a fake token cover "far from the end", "close to the end" and "ended".
- [x] `arm` subcommand: 4-word key, valid 24 h, printed once with the `t.me` link, only its hash stored; refuses with an owner unless `--replace-owner` (A8, D1). Done when: tests show the stored hash matches the key, the key itself is never written, and the refusal.
- [x] Owner claim: `/login <key>` with constant-time compare; 5 tries per sender per hour, then an hour ignored; burned after 20; no hints; the key message deleted (A8, D2, A24). Done when: tests cover right key, wrong key, expiry, the rate limit, the burn and the deletion.
- [x] Provider key from a message: checked with OpenRouter first, stored 0600, message deleted, confirmed with the credit left and never the key (A18, A24, D5). Done when: tests against a fake OpenRouter cover a valid key, a rejected key and the deletion, and the exit check passes with OpenRouter.
- [x] `/model` and `/model <id>`, checked against OpenRouter's model list, restart with a fresh conversation (A27, D3). Done when: tests cover showing, a known model, an unknown model and the restart.
- [x] Claude provider setup with `claude setup-token`: link, code relay, token stored 0600, hidden from owners until A29 resumes (A29, A33, D6). Done when: tests against a fake `claude` binary cover the link, a good code, a wrong code and the stored token; the real end-to-end run waits for A29. Built: `internal/claudelogin` runs it on a pseudo-terminal; off unless `TEGOYA_CLAUDE_LOGIN=1`.
- [x] Key change: `/login` without a key asks for one; while paused for a rejected key, an `sk-or-…` message is taken as the new key (A18, C1, D4). Done when: tests cover both paths, the deletion, and the agent coming back with the new key.
- [x] Update `ARCHITECTURE.md` to match what was built (D codes). Done when: the login flows in section D match the code.

## Phase E: Installer

**Goal:** one command prepares a fresh Debian 13 VPS.
**Exit:** after `tegoya uninstall --purge` on the test VM, a fresh `tegoya install` reaches the Phase D exit with no other command.

- [x] `install` subcommand: root-access warning with explicit confirmation, packages, swap, firewall (SSH kept open), the `tegoya` user and sudo rule, Claude Code, settings with the bot token checked by `getMe`, the systemd unit, then `arm` (A6, A7, A11, A17, B4, C4, E1, E2, E3). Done when: unit tests cover each step's decision, and running it twice on the test VM changes nothing the second time. Met 2026-12-18: every step reported `ok` on the second run.
- [ ] Upgrade in place and `uninstall [--purge]` (E4). Done when: on the test VM an upgrade keeps the owner and the key, and `uninstall --purge` leaves no tegoya files, user or unit behind. `uninstall --purge` met 2026-12-18; the upgrade keeping the owner is checked with the Phase E exit.
- [x] Update `ARCHITECTURE.md` to match what was built (E codes). Done when: sections C and I match the installer.

## Phase F: Operator MCP server

**Goal:** the operator's tools work against the Go-installed VPS.
**Exit:** every operator MCP tool listed in section D works against the test VM.

- [ ] Go operator MCP server: the old shell, file and status tools, plus the agent view per A32 (A10, A12, A32). Done when: a scripted MCP client run calls each tool successfully against the test VM, and the repo holds no key.
- [ ] Update `ARCHITECTURE.md` to match what was built (F codes). Done when: section F matches the tool list.

## Phase G: Parity test and release

**Goal:** proof that the Go build does everything the old package did, plus the providers from A3.
**Exit:** the parity checklist passes on the test VM and a release is tagged.
**Out of scope:** changing or migrating live client installs (A15).

- [ ] Parity checklist: every flow in section D, run on the test VM (A1, A16). Done when: each item has a recorded pass.
- [ ] Provider checklist: the agent completes a task with OpenRouter and with an OpenAI-format API (A3, A17). Done when: each has a recorded pass.
- [ ] Release: tagged version with `amd64` and `arm64` binaries and an install guide (A11). Done when: a fresh test VM installs from the release artifacts alone.
- [ ] Update `ARCHITECTURE.md` to describe the system as built (G codes). Done when: the *Status: draft* note is gone and every section matches the code.

## Cycle: feature and maintenance

No end state. Once the planned phases are done, work repeats this loop. Each turn is a small phase of its own: new decisions first, then tasks.

**Feature turn**
1. Add the idea as a Question row in `DECISIONS.md`. Triage it to TBD, Inspect or Decided.
2. Add tasks here under a new lettered phase, in the usual task format. Before building, the agent writes every unspecified point in those tasks as a Question row and asks them all at once. Build only when every row in the phase is Decided.
3. Build, verify, and tick each task only when its check passes.
4. End the phase by updating `ARCHITECTURE.md` to match what was built.

**Maintenance turn** (monthly, and after every Claude Code update that changes its stream-json output)
- [ ] Dependencies and Go version reviewed (A10). Done when: `go.mod` updated where needed and tests pass.
- [ ] Event logs re-recorded against the current Claude Code (A5). Done when: the event tests pass on the new logs.
- [ ] Docs match reality. Done when: no Decided row contradicts the code or `ARCHITECTURE.md`.
- [ ] Stale rows closed or reopened. Done when: no TBD or Inspect row older than one cycle.
