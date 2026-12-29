# Using the bot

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
| `/panel` | your private link to the [dashboard](dashboard.md) |
| `/help` `/ping` `/facts` | list the commands, check the bot is working, a fun fact |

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

## Music

- **Sound quality:** at 100% volume, YouTube's sound goes to Discord untouched. Other volumes convert it, so for
  quieter music it's better to lower the bot's User Volume in Discord.
- **Spotify:** the bot reads the song names from Spotify and plays the matching YouTube upload. Now and then that's
  a cover.

### Blocking songs

Every server has its own blacklist on the dashboard's **Music** page. Press the block button next to a song that's
playing or waiting, or add one yourself:

| Block by | |
| --- | --- |
| **Exact track** | this one track, however its link is written (YouTube, Spotify, SoundCloud) |
| **Title and artist** | every upload of the song by this artist, on every site |
| **Exact title** | every song with exactly this title. "Hello" doesn't block "Hello World" |
| **Keyword** | every song with these words in its title or artist |

- It works right away, for everything: `/play`, the dashboard, playlists, albums and the queue. A blocked song
  that's playing is skipped. From a playlist, the other songs still play.
- For Spotify links, the YouTube upload the bot would play is checked too.
- Upper and lower case, extra spaces and additions like "(Official Video)" don't matter. Live versions, remixes and
  covers count as different songs, so block those separately or with a keyword.

## Levels and XP

People earn XP for chatting. The owner can change it with `/rank`, or on the dashboard's **Members** and **Ranking**
pages.

- Adding or removing XP moves the level up or down by itself. Levels never go below 1, or XP below 0.
- **Keep the XP when the level changes** decides whether someone's XP stays or starts at 0. XP that doesn't fit in the
  new level is lowered to the most that does.
- Changes only count in the selected server and aren't announced in Discord.

## Swear filter

A message with a swear word is deleted and posted again with the word starred out, and its author gets a warning. By
default, the third warning is a **kick**. Change that in the dashboard's settings. The owner isn't filtered.

## Presence

The dashboard's **Presence** page sets what people see next to the bot's name in Discord, the same in every server.
Streaming needs a Twitch or YouTube link; Discord doesn't accept others. These variables in the text turn into real
numbers and are kept up to date:

| | |
| --- | --- |
| `{servers}` | number of servers |
| `{members}` | members in all servers together (someone in two servers counts twice) |
| `{channels}` | channels in all servers together |
| `{voice}`, `{players}` | voice channels the bot is in, servers where music is playing |
| `{uptime}` | how long the bot has been running |
| `{ping}` | connection delay to Discord in ms (`?` until it's been measured, up to a minute) |
| `{commands}`, `{version}` | number of slash commands, the bot's version |

**Take turns:** save a few presets, then turn this on. They're shown in order or at random, every 60 seconds unless
you change it (at least 10 seconds). Discord allows 5 changes in 20 seconds; if you're faster, the bot waits and
then sends the newest one.

## Welcome messages

If your server has a text channel called `member-log`, the bot greets new members there.

## Problems?

| problem | fix |
| --- | --- |
| "No bot token" | put your token in `config.json` |
| "Couldn't reach Discord" | check your internet; some networks and countries block Discord, and then the bot can't connect from there either |
| "Login failed" | reset the token, or turn on the two intents from the [first step](install.md#1-create-the-bot-everyone) |
| Windows: "didn't install correctly" | restart the PC, then run `install.bat` again |
| Windows: antivirus blocks `potatobot.exe` | it was just built on your PC, so antivirus programs don't know it; allow it if you trust the code |
| "Only the bot owner can use this command" | `OWNER_ID` must be **your** user ID, not the bot's; then restart |
| Songs stop playing | YouTube changed something: update the programs in the dashboard's settings, or run the installer again |
| "I can't do that" on moderation commands | move the bot's role higher, and check its permissions |
| The dashboard's port is a different one each time | another program uses its port: change `panel_port` in `config.json` |
