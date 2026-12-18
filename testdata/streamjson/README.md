# Recorded stream-json sessions

Real output of Claude Code 2.1.352 in headless mode (A5), recorded on the test VM on 2026-12-18 through OpenRouter with a non-Anthropic model (A17, A27):

```
claude -p --input-format stream-json --output-format stream-json --verbose --dangerously-skip-permissions
```

Each user turn went to stdin as one line, `{"type":"user","message":{"role":"user","content":"..."}}`. The next turn went in after the `result` event of the previous one. Then stdin was closed.

For each session: `<name>.jsonl` is stdout exactly as printed, `<name>.stderr` is stderr, and `<name>.exit` is the exit code.

Scrubbed before committing: home paths read `/home/user`, and UUIDs (session, message and conversation IDs) are replaced by numbered placeholders, consistently within each file. Nothing else was changed.

| File | Turns sent | What it shows |
|---|---|---|
| `normal-two-turns.jsonl` | "remember pelican", "which word?" | Context is kept between turns in one process; one `init` and one `result` per turn, same `session_id` throughout. |
| `tool-use.jsonl` | run `echo` with the Bash tool | `assistant` `tool_use`, then `user` `tool_result`, then `result`. |
| `bad-key.jsonl` | "say hi", with an invalid key | 10 `system`/`api_retry` events (`error_status: 401`, `error: "authentication_failed"`), backing off from 0.5 s to about 35 s, about 3 minutes in all. Then a `result` with `subtype: "success"` **but** `is_error: true`, text `Failed to authenticate. API Error: 401 User not found.` Exit code 1. |
| `long-answer.jsonl` | a 400-line list | A long `result` (over 4096 characters, so Telegram needs it split); the model used Bash and Read on its own to build it. |
| `interrupt.jsonl` | "remember marmot, then run `sleep 60`", an interrupt, "which codeword?" | The control request `{"type":"control_request","request_id":"req_1","request":{"subtype":"interrupt"}}` on stdin stops the running tool at once: a `control_response` with `success`, then a `result` with `subtype: "error_during_execution"` and `is_error: true`. The process stays up and the conversation is kept: the next turn answers "marmot" (C7). |
| `clear-mid-session.jsonl` | "remember walrus", `/clear`, "which word?" | `/clear` works in headless mode: a `conversation_reset` event with a new conversation ID, a zero-turn `result`, then a new `init`. The model still answered "Walrus" because in turn 1 it saved the word to Claude Code's auto-memory files, which a cleared conversation does not remove. |

Notes for the event reader (Phase C):

- `system`/`thinking_tokens` events are frequent (hundreds per session) and carry only token counts.
- Check `is_error` on `result`, not `subtype`: a failed turn still reports `subtype: "success"`.
- `api_retry` events identify provider errors (status and error kind) long before the final `result`.
- `total_cost_usd` is computed with Anthropic prices and is wrong for OpenRouter models (A27).
- Every session prints one `[claude-code:unrecognized_model]` line on stderr for a non-Anthropic model; it is harmless.
