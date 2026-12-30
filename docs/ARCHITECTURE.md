# How the bot is built

```
you ──▶ launcher ──▶ bot ──▶ Discord
          │  serves the website (web/) and checks who's asking
          └─ starts the bot, restarts it, and passes requests on to it
```

There are two programs. **The launcher** is the one you start (`gui.*`, `start.*`): it serves the dashboard and
looks after the bot. **The bot** has no web server; the launcher talks to it through its input and output, one line
of JSON for each request. So the dashboard also works while the bot is off, and nothing else can reach the bot.

| Folder | What it does |
|---|---|
| `main.go` | the bot: connects to Discord and starts everything |
| `features.go` | **the list of all features**: add or remove one here |
| `internal/core` | what every feature builds on: the bot, slash commands, help, names, embeds, who may moderate whom (`staff.go`), which roles the bot may give (`roles.go`) and the moderation log (`modlog.go`) |
| `internal/config` | reads `config.json`; the feature switches and the branding |
| `internal/storage` | the database (`data/enmap.sqlite`): ranks, warnings, server settings, and its daily copies (`backup.go`) |
| `internal/music` | `/play` and the player: finds songs (`lookup.go`), turns them into sound (`audio.go`), blocks links into your home network (`guard.go`) and blacklisted songs (`blacklist.go`), and keeps playlists (`playlists.go`) |
| `internal/ranking` | XP, levels, cards, leaderboard, roles for levels (`rewards.go`) |
| `internal/filter` | the swear filter and its word list (contains slurs) |
| `internal/moderation` | `/mod` and `/lockdown` |
| `internal/welcome` | the message and the role for new members |
| `internal/rolemenu` | the message where people pick their roles |
| `internal/reminders` | `/remind` |
| `internal/presence` | the bot's status: settings, and `live/`, which sends them to Discord |
| `internal/example` | a small feature to copy, [explained here](add-a-feature.md) |
| `internal/dashboard` | the bot's answers to the dashboard, and `/panel` |
| `internal/api` | everything the website can ask for, and who may: the one definition for both sides |
| `internal/coretest` | a pretend Discord for tests |
| `launcher` | the program you start: web server (`site.go`), logins (`login.go`), internet address (`tunnel.go`), starting and installing (`runner.go`), settings (`config.go`) |
| `web` | the dashboard's website in Rust: a file for each page in `src/pages`, the design in `style.css`, the finished files in `dist` |

## A feature

A feature is a Go type with a `Feature()` method. That returns its commands, help
lines, Discord events, and the function that sees messages. `features.go` lists
them. The switches are in `internal/config/features.go`. When one is off, its
commands, events and messages don't reach the feature.

## What happens to an event

```
Discord ──▶ main.go ──▶ core
                         ├─ slash command: HandleSlash finds the command, refuses
                         │  whoever it isn't for, and calls its function
                         ├─ message: HandleMessage asks each feature in the order of
                         │  the list, until one has handled it (the filter deletes
                         │  it, so it earns no XP)
                         └─ anything else (voice, buttons): the features' own events
```

Events run at the same time, so anything two of them share needs a lock. Never
hold a lock while asking Discord something. Answer a command within 3 seconds:
call `c.Defer` or `c.Working` first if it may take longer.

## A click on the dashboard

```
web/src ──▶ POST /api/<name> ──▶ launcher/site.go: logged in? allowed? not too often?
                                   ├─ start, stop, settings, presence: does it itself
                                   └─ the rest ──▶ internal/dashboard: checks again that a member
                                                   belongs to the server, and calls the feature
```

Changes come back through `/api/live`: the page asks, and the launcher waits up to 25 seconds with the answer until
something is new. More in [dashboard.md](dashboard.md).

## A song

`/play` looks the song up and joins the channel at the same time. One call to
yt-dlp gives the title and the address of the sound. ffmpeg opens that address
and passes the original Opus packets on; at 100% volume they aren't changed.
While a song plays, the next one is looked up. If YouTube refuses an address, the
song is looked up again, and at last yt-dlp downloads it.
