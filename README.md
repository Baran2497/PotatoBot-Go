# 🥔 PotatoBot

An open source Discord bot you host yourself, with a dashboard to control all of it. Use it as it is, or as a
**template for your own bot**. Written in Go, the dashboard's interface in Rust.

**Public beta:** it works, but expect rough edges. Bug reports and pull requests are welcome.

Created and maintained by **Baran2497** ([GitHub](https://github.com/Baran2497)), **id9430** on Discord.

![The dashboard's music page](docs/pictures/dashboard.png)

- **Music** from YouTube, SoundCloud, Spotify links and more, with a queue, saved playlists and a blacklist
- **Ranking:** XP for chatting, level-up pictures, rank cards, a leaderboard and roles for levels
- **Swear & slur filter** that sees through leetspeak, spacing and lookalike letters
- **Moderation** and server lockdown, for you and the [moderators](docs/using.md#moderators) you choose, with a log
- **New members:** a welcome message, a role, and a message where people pick their own roles
- **Reminders** with `/remind`
- **Presence:** the status below the bot's name, with live numbers, taking turns
- **A dashboard** for phone and computer, also from the internet. `/panel` gives each person a private link: members
  control the music, you control everything
- **Yours:** switch off what you don't need, and change the name, colours and commands

New here since the first beta, and how to update: [what's new](CHANGELOG.md).

## Quick start

You need a computer with Windows, macOS or Linux, a Discord account, and about ten minutes.

1. Press **Code → Download ZIP** on [GitHub](https://github.com/Baran2497/PotatoBot-Go) and extract it. Want your
   own version of the code? Press **Fork** instead.
2. Open **`gui.bat`** (Windows) or **`gui.command`** (macOS, Linux) in the extracted folder.
3. The dashboard opens in your browser and guides you through the rest: creating the bot, installing what it needs,
   inviting it and starting it.

Then type `/play` or `/help` in your server. Keep the PotatoBot window open: closing it stops the bot. Closing the
browser is fine.

<details>
<summary>Something in the way?</summary>

- **Windows shows "Windows protected your PC"?** Press **More info → Run anyway**.
- **macOS blocks `gui.command`?** Open Terminal, type `bash ` (with a space), drag the file into the window and
  press Enter.
- **Linux:** install the programs [by hand](docs/install.md#linux) first; the dashboard does the rest.
- More in [Problems?](docs/using.md#problems)
</details>

From then on, `start.bat` or `start.command` starts the bot right away, without opening the browser. Type `/panel`
in Discord to open the dashboard from anywhere.

> ⚠️ **Never share your bot token, `config.json` or the `data` folder.** Anyone with the token controls your bot. Git
> ignores these files, but GitHub's "upload files" page doesn't. If a token ever leaks, press **Reset Token** in
> the Developer Portal right away.

## Guides

| | |
| --- | --- |
| [Using the bot](docs/using.md) | all commands, music, levels, the filter, and fixing problems |
| [The dashboard](docs/dashboard.md) | logging in with `/panel` or Discord, who may do what, and how to change the website |
| [All settings](docs/settings.md) | everything in `config.json` |
| [Install it by hand](docs/install.md) | without the dashboard's help, and on Linux |
| [Keep it running](docs/hosting.md) | on a server, with Docker, your own address, backup and updates |
| **[Add a command or feature](docs/add-a-feature.md)** | with a small example to copy, and how to remove one |
| **[Make it yours](docs/make-it-yours.md)** | name, colours and design, and using the project as a template |
| [How it's built](docs/ARCHITECTURE.md) | for finding your way around the code |

## Before you play music

Playing music from YouTube, Spotify and similar sites through a bot **may break their terms of service**, and the
rights to the songs belong to others. You run the bot, so you decide, and you're responsible. To be on the safe
side, switch music off: **Settings → What the bot does** in the dashboard, or `"music": false` under `features` in
`config.json`. Everything else works without it.

## Questions and requests

Contact **`id9430`** on Discord, or [open an issue](https://github.com/Baran2497/PotatoBot-Go/issues). Never send
anyone your bot token, not even when asking for help.

Found a security problem? Please [report it privately](https://github.com/Baran2497/PotatoBot-Go/security/advisories/new).

Want to help? See [CONTRIBUTING.md](CONTRIBUTING.md).

## Credits and license

PotatoBot is made by **Baran2497** (**id9430** on Discord). [MIT](LICENSE): do with it what you like, but keep the
license file.

Built with [disgo](https://github.com/disgoorg/disgo) and [Leptos](https://leptos.dev). The licenses of everything
else that's in here are in [THIRD_PARTY.md](THIRD_PARTY.md).
