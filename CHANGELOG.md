# What's new

## December 2026, still a public beta

**One dashboard for everything**

- `gui.bat` / `gui.command` opens it and guides you through the installation. It has music, members, moderation, ranks,
  the bot's status, settings and the log. It works on phones, and it's made with Rust.
- It's reachable from the internet through a free Cloudflare address, which you can switch off. `/panel` gives each
  person a private link that works once. Members control the music in servers they're in, and only you control the rest.
- With your own address, people can also [log in with Discord](docs/dashboard.md#log-in-with-discord).

**Music**

- Songs start sooner. Measured on one Mac, before and after, without the time to join the voice channel: a link 2.7 →
  1.6 seconds, a search 3.4 → 2.3, a Spotify link 5.5 → 3.1, and `/skip` 4.1 → 0.1. That's the middle of 4 or 5
  songs each. Yours will differ: it depends on the computer, the connection and YouTube.
- Block songs for each server: one track, a title, or a keyword.
- If the bot is in more than one server, the dashboard's Home page shows what each one is playing. Choose one to open
  its music.
- Links to private addresses, like your router's page, are now also refused when a public website leads there.

**Your own bot**

- Switch off what you don't need, and change the name, emoji, colour and links:
  [make it yours](docs/make-it-yours.md).
- The code is split into features, with [a small one to copy](docs/add-a-feature.md).
- Files for [Docker](docs/hosting.md#docker). They're new, and nobody has run a real bot with them yet.

**Moderators**

- Choose roles that can moderate, for each server, with `/staff` or on the dashboard. They can use `/mod` (except
  `say`), `/lockdown`, and see and clear swear warnings, but not against you, admins, each other or higher roles.
- Choose a channel for the moderation log: who did what, to whom and why.
- If you choose nothing, everything stays as it was: only you can moderate. [How it works](docs/using.md#moderators)

- Moderators can give warnings with a reason: `/mod warn`, `history` and `unwarn`. They never punish anyone by
  themselves.
- Moderators can only `/mod unlock` a channel that was locked with `/mod lock`, so they can't open your announcements.
  It puts back what the channel had before. Channels locked before this update can only be unlocked by you.

**Roles and new members**, on the dashboard, for each server

- [Roles for reaching a level](docs/using.md#roles-for-levels).
- Your own [welcome message, and a role for new members](docs/using.md#new-members).
- A message with buttons where people [pick their own roles](docs/using.md#pick-your-own-roles).
- The bot's role must be **above** the roles it gives. It never gives roles that can moderate or manage things.
- If you choose nothing, everything stays as it was.

**For everyone**

- [Playlists](docs/using.md#playlists): `/playlist save` keeps the queue, `/playlist play` brings it back.
- [Reminders](docs/using.md#reminders): `/remind me when:2h text:…`.

**Smaller things**

- The bot copies its database once a day and keeps 7 copies. [How to restore one](docs/using.md#backups).
- The bot's status in Discord is set on the dashboard, with live numbers and presets that take turns.
- `/mod` answers right away. What goes wrong is still only shown to you.
- The database and `config.json` can only be read by your own account on the computer (macOS and Linux).

### If you already use PotatoBot

1. Stop the bot. Extract the new version into a **new folder**, and copy your `config.json` and `data` folder into it.
2. Start it with `gui.*` or `start.*`. The first start takes longer, because it builds the bot.

Your commands, ranks, warnings and settings stay as they are, and `config.json` doesn't have to change. Good to know:

- Old links to the music panel don't work anymore. Type `/panel` for a new one.
- The dashboard belongs to the start window now. If you start the `potatobot` program yourself, for example as a
  service, start `start.command` instead. Otherwise `/panel` has nothing to open.
- **Owners:** the dashboard on the internet can now do more than play music. The login is explained
  [here](docs/dashboard.md#who-gets-in). To keep it on your computer, set `"panel_tunnel": false`.
