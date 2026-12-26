# 🥔 PotatoBot

An open source Discord bot you host yourself, written in Go. **Public beta:** it works, but expect
rough edges. Bug reports and pull requests are welcome.

Created and maintained by **Baran2497** ([GitHub](https://github.com/Baran2497)), **id9430** on Discord.

- **Ranking:** XP for chatting, level-up images, rank cards and a leaderboard
- **Music:** YouTube, SoundCloud, Spotify links and more, with a web panel to control the queue
- **Swear & slur filter** that sees through leetspeak, spacing and lookalike letters
- **Moderation** and server lockdown, for the bot's owner only

## Where your token and owner ID go

Both go in **`config.json`**, in the same folder as this readme:

```json
{
    "TOKEN": "YOUR_BOT_TOKEN_HERE",
    "OWNER_ID": "YOUR_DISCORD_USER_ID_HERE",
    ...
}
```

| | what it is | where to get it |
| --- | --- | --- |
| `TOKEN` | your bot's password | [Discord Developer Portal](https://discord.com/developers/applications) → your application → **Bot** → **Reset Token** |
| `OWNER_ID` | **your own** Discord user ID, which makes you the bot's owner | Discord → Settings → Advanced → turn on **Developer Mode**, then right-click your name → **Copy User ID** |

Keep the quotes around both. `config.json` doesn't exist until the installer (or you) copies it from
`config.example.json`.

> ⚠️ **Never share your token or commit `config.json`.** Anyone with the token controls your bot. Git
> ignores `config.json` and `data/`, but GitHub's "upload files" page doesn't. If a token ever leaks,
> press **Reset Token** right away.

## Setup

### 1. Create the bot (everyone)

1. In the [Developer Portal](https://discord.com/developers/applications), press **New Application**.
   Use a new one: PotatoBot removes other global commands from the application it runs on.
2. On its **Bot** page, turn on **Message Content Intent** and **Server Members Intent**.
3. Still on that page, press **Reset Token** and copy the token. You'll need it in step 3.
4. Put your application's ID (**General Information** page) in this link and open it to invite the bot:
   ```
   https://discord.com/oauth2/authorize?client_id=YOUR_APPLICATION_ID&scope=bot+applications.commands&permissions=1375198112790
   ```
5. In your server's Settings → Roles, drag the bot's role **above** the roles it should moderate.

<details>
<summary>Permissions in that invite link</summary>

View Channels, Send Messages, Send Messages in Threads, Read Message History, Embed Links, Attach Files,
Manage Messages, Manage Webhooks, Manage Roles, Manage Channels, Kick Members, Ban Members, Moderate
Members (timeouts), Connect, Speak.
</details>

### 2. Install it on your computer

#### Windows

For 64-bit Windows 10 or 11 on an Intel or AMD processor.

1. On [this project's GitHub page](https://github.com/Baran2497/PotatoBot-Go), press **Code → Download ZIP**.
2. Right-click the ZIP → **Extract All**. Don't run anything from inside the ZIP.
3. Open the extracted folder and double-click **`install.bat`**.
   - If Windows says "Windows protected your PC", press **More info → Run anyway**.
   - Say **Yes** when an installer asks for permission. You need a few GB of free space, and it can take
     a while: it downloads Go, yt-dlp, deno, ffmpeg, cloudflared, a C compiler (MSYS2) and Discord's voice
     library, then builds the bot.
4. Wait for **Done!**

#### macOS

Download and extract the ZIP (**Code → Download ZIP**) or clone it. In Terminal:

```sh
git clone https://github.com/Baran2497/PotatoBot-Go.git
cd PotatoBot-Go
./install.command
```

It uses [Homebrew](https://brew.sh) to install Go, yt-dlp, deno, ffmpeg, Opus, pkg-config and cloudflared,
downloads Discord's voice library, and builds the bot.

#### Linux

Install Go 1.27.5 or newer, a C compiler, `pkg-config`, the Opus development package
(`libopus-dev` on Debian/Ubuntu), `ffmpeg`, a recent `yt-dlp`, `deno`, `curl`, `unzip`, and optionally
`cloudflared`. Then, in the project folder:

```sh
go mod download
sh "$(go list -m -f '{{.Dir}}' github.com/disgoorg/godave)/scripts/libdave_install.sh" v1.1.0
cp config.example.json config.json
```

### 3. Add your token and owner ID

Open `config.json` in a text editor (Windows: right-click → **Open with → Notepad**), replace the two
placeholders as shown [above](#where-your-token-and-owner-id-go), and save.

### 4. Start it

| Windows | macOS | Linux |
| --- | --- | --- |
| double-click **`start.bat`** | double-click **`start.command`**, or run `./start.command` | `./start.command` |

Type `/ping` in your server to check that it works. The bot is online as long as that window is open and the
computer is awake. It restarts itself after a crash. Press **Ctrl+C** to stop it (on Windows, answer `Y` if
it asks to terminate the batch job).

## Commands

Everything is a slash command: type `/` in Discord to see them all.

**Everyone**

| command | what it does |
| --- | --- |
| `/level [user]`, `/rank view [user]` | rank card with level, XP and progress |
| `/leaderboard` | the server's ranking |
| `/play <song or link>` | play or queue a song |
| `/pause` `/resume` `/skip` `/stop` `/leave` | control the music |
| `/queue` `/nowplaying` `/shuffle` `/remove` `/volume` | manage the queue and volume |
| `/panel` | your private link to the web music panel |
| `/help` `/ping` | list the commands, check the bot is working |

**Owner only** (the user in `OWNER_ID`)

| command | what it does |
| --- | --- |
| `/rank change` `addlevels` `removelevels` `addxp` `removexp` `setxp` `reset` `xpmultiplier` | change one person's rank |
| `/rank serverxp` `registerall` `giverandom` `resetall` | change the whole server's ranks |
| `/lockdown on` / `off` | stop everyone except the owner and admins from typing, then restore the old permissions |
| `/mod kick` `ban` `unban` `timeout` `untimeout` `purge` `slowmode` `lock` `unlock` `say` | moderation |
| `/filter warnings` `clearwarnings` `block` `allow` | manage the swear filter |

Everyone can see the owner commands in the `/` list, but they only work for the owner. To hide them:
Server Settings → Integrations → your bot.

## All settings

These are all in `config.json`. Restart the bot after changing them.

| key | meaning |
| --- | --- |
| `TOKEN` | bot token. The `DISCORD_TOKEN` environment variable overrides it |
| `OWNER_ID` | your Discord user ID. The owner can use every command and isn't filtered |
| `maximum_leaderboard` | how many people the leaderboard shows (at least 10) |
| `embedcolor` | color of messages and rank cards |
| `xp_cooldown_seconds` | minimum time between messages that earn XP |
| `max_warnings` | swear warnings before the punishment |
| `swear_punishment` | `kick`, `ban`, `timeout` or `none` |
| `timeout_minutes` | how long a `timeout` punishment lasts |
| `music_volume` | starting volume, 0-200 (100 = original audio) |
| `panel_port` | the web panel's port |
| `panel_bind` | `127.0.0.1` = this computer (and the tunnel) only, `0.0.0.0` = your network too |
| `panel_tunnel` | `true` = make the panel reachable from the internet (see below) |
| `panel_url` | your own public address for the panel, if you have one. Turns the tunnel off. The `PANEL_URL` environment variable overrides it |

## Good to know

- **Web panel:** with `panel_tunnel` on (the default), the bot opens a free Cloudflare tunnel, so the panel
  has a public web address. Only a `/panel` link gets in; it works for 12 hours and lets whoever has it
  control that server's music. Set `panel_tunnel` to `false` to keep the panel on your computer. The
  address changes at every restart, so run `/panel` again then.
- **Sound quality:** at 100% volume, YouTube's audio goes to Discord untouched. Other volumes re-encode
  it, so for quieter music it's better to lower the bot's User Volume in Discord.
- **Spotify:** the bot reads the song names from Spotify and plays the matching YouTube upload.
- **Swear filter:** a flagged message is deleted and reposted with the words starred out, and its author
  gets a warning. By default the third warning is a **kick**; change that with `swear_punishment`.
- **Welcome messages:** if your server has a text channel called `member-log`, the bot greets new
  members there.
- **Your data** (ranks, settings, warnings) is in `data/`. Back it up, and don't share it.

## Problems?

| problem | fix |
| --- | --- |
| "No bot token" | put your token in `config.json` |
| "Couldn't reach Discord" | check your internet; some networks and countries block Discord, and then the bot can't connect from there either |
| "Login failed" | reset the token, or turn on the two intents from step 1 |
| Windows: "didn't install correctly" | restart the PC, then run `install.bat` again |
| Windows: antivirus blocks `potatobot.exe` | it was just built on your PC, so antivirus programs don't know it; allow it if you trust the code |
| "Only the bot owner can use this command" | `OWNER_ID` must be **your** user ID, not the bot's; then restart |
| Songs stop playing | YouTube changed something: run the installer again; it updates yt-dlp |
| "I can't do that" on moderation commands | move the bot's role higher, and check its permissions |
| "Music panel disabled" | another program uses that port: change `panel_port` |

## Questions and requests

For any questions or requests about PotatoBot, contact **`id9430`** on Discord, or
[open an issue](https://github.com/Baran2497/PotatoBot-Go/issues). Never send anyone your bot token, not even
when asking for help.

Found a security problem? Please [report it privately](https://github.com/Baran2497/PotatoBot-Go/security/advisories/new).

## Contributing

Open an issue for bugs and ideas, or send a pull request. Don't post your `config.json`, `data/` folder or
`/panel` links there. Every pull request is
tested on Windows and Linux automatically. To run the checks yourself (macOS and Linux):

```sh
export PKG_CONFIG_PATH="$HOME/.local/lib/pkgconfig:$(brew --prefix 2>/dev/null)/lib/pkgconfig"
gofmt -l .
go vet -tags nolibopusfile .
go test -race -tags nolibopusfile .
```

On Windows, run `scripts\windows-env.bat` in a Command Prompt first, and leave out `-race`.

Always build with `-tags nolibopusfile`. Add `AUDIO_TEST=1` to the test command to stream real songs, or
`NET_TEST=1` to check Spotify matching; both need internet.

| file | what it does |
| --- | --- |
| `main.go` | starts the bot, handles Discord events |
| `commands.go` | the slash command list and router, `/help`, music commands |
| `ranking.go`, `levels.go`, `card.go` | XP, levels, leaderboard, rank card images |
| `admin.go` | lockdown, moderation and filter commands |
| `censor.go`, `filter.go`, `assets/badwords.txt` | the swear filter and its word list (contains slurs) |
| `music.go`, `audio.go` | song lookup, queue, player, audio streaming |
| `web.go`, `assets/panel.html` | the web panel |
| `db.go`, `config.go` | storage and settings |
| `install.*`, `start.*`, `scripts/` | installers and launchers |

## Credits and license

PotatoBot is made by **Baran2497** (**id9430** on Discord).

[MIT](LICENSE). The Manrope font in `assets/fonts` is under the
[SIL Open Font License](assets/fonts/OFL.txt). Built with [disgo](https://github.com/disgoorg/disgo).
