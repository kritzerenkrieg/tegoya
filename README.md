# tegoya

> [!CAUTION]
> **tegoya gives an autonomous AI full root access to the machine it runs on.**
>
> The agent runs as a user with passwordless `sudo`. It can install software, change or delete any file, change the system's configuration, and reach any network or service the machine can reach. It acts on messages sent over Telegram, and on whatever it reads while working: web pages, files, command output. Any of those can steer it wrong.
>
> **You alone are responsible for containing it.** That means choosing the machine, isolating it, backing it up, limiting what it can reach, and watching what it does. Nobody guarantees that tegoya or the AI behind it is safe or secure: not the author, not the contributors, not the model provider. The MIT license applies: the software comes **as is, without warranty of any kind**.
>
> Only run it on a machine you can afford to lose.

An always-on [Claude Code](https://code.claude.com) agent on a small Linux server, controlled from Telegram. Written in Go.

**Status: early development.** It runs, but there is no release yet. The plan lives in [`ROADMAP.md`](ROADMAP.md), the design in [`ARCHITECTURE.md`](ARCHITECTURE.md), and every settled choice in [`DECISIONS.md`](DECISIONS.md).

## What it will do

- Run Claude Code headless on the server and pass your Telegram messages to it, one at a time.
- Send the agent's answers, files and reactions back to your Telegram chat.
- Work with a Claude subscription or with [OpenRouter](https://openrouter.ai), using any OpenRouter model.
- Take your provider key from a Telegram message and delete that message right away.
- Recover on its own: restart a crashed agent, tell you about provider limits, and pick your messages up again when the limit ends.
- Ship as one static binary with an `install` command.

## Install

On a fresh Debian 13 server you can afford to lose, as root:

```sh
sudo ./tegoya install
```

It asks you to accept the warning above and for the bot token from [@BotFather](https://t.me/BotFather), sets up the machine, and prints a one-time owner key. Send it to your bot as `/login <key>`, then send your OpenRouter API key. Run `install` again to upgrade; `sudo tegoya uninstall --purge` removes everything.

## Settings

Settings live in `/etc/tegoya/tegoya.env`. See [`.env.example`](.env.example) for every setting.

## How this project is built

With [DLAD](https://github.com/kritzerenkrieg/dlad) (Decision-led Agentic Development): `DECISIONS.md` overrules the other docs, and work in a phase starts only once its decisions are settled.

## License

[MIT](LICENSE)
