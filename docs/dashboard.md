# The dashboard

One website for everything: music, members, moderation, ranks, the bot's status, settings, and starting and
stopping the bot. It works on phones, and changes show up by themselves.

It's served by the program you start (`gui.*` or `start.*`), not by the bot. So it also works while the bot is off.

## Who gets in

Nobody has a password. There are three ways in:

- **At the bot's computer:** the start window opens the dashboard, or shows a link.
- **From anywhere:** type `/panel` in Discord. The bot answers with a link that only you see. It works once, within
  10 minutes, and keeps you logged in for 12 hours.
- **Log in with Discord:** optional, see [below](#log-in-with-discord).

| | members | owner | owner, at the bot's computer |
|---|---|---|---|
| see and control the music, in servers they're in | ✓ | ✓ | ✓ |
| members, moderation, ranks, roles, welcome message, filter, song blacklist, presence | | ✓ | ✓ |
| settings, log, start and stop the bot | | ✓ | ✓ |
| change the token or the owner, install programs, close everything | | | ✓ |

The owner is the user in `OWNER_ID`. [Moderators](using.md#moderators) use commands in Discord; here they can do the
same as other members. Members lose access as soon as they leave the server, and only
see voice channels they can join. The dashboard never
shows the token, not even a part of it.

**Settings → Log everyone else out** ends all other logins and unused links at once. Restarting the start window
does too.

## Choose moderators

On the **Moderation** page, the card **Moderators and log** has the roles that can moderate the selected server, and the
channel where that's logged. It's the same as [`/staff`](using.md#moderators) in Discord, and it shows what's wrong, for
example when everyone can read the log channel. What you do on the dashboard is logged there too.

## Roles and the welcome message

You set these up for each server, and only here:

- **Ranking** page: [roles for reaching a level](using.md#roles-for-levels).
- **Welcome** page: the [welcome message and the role for new members](using.md#new-members), and the message where people
  [pick their own roles](using.md#pick-your-own-roles).

The bot's role must be **above** the roles it gives. Roles it can't give are refused with the reason, and if something is
wrong later, the page says so. Changes are written in the moderation log.

## From the internet

While `panel_tunnel` is on (the default), a free Cloudflare tunnel gives the dashboard a public `https` address. It
opens when the bot has logged in, and is a new one after each start. Nothing has to be opened in your router.
Cloudflare passes the traffic on, so it could technically read it.

Everyone who finds the address sees the login page, and nothing else. **A `/panel` link is like a key until it's
used:** don't post it anywhere.

- To keep members out, switch off **Settings → What the bot does → Dashboard for members**. That ends their logins and
  the public address.
- To keep the dashboard on your computer, switch it off under **Settings → Open it from anywhere**.
- For a fixed address, use [your own domain](hosting.md#your-own-address).

## Log in with Discord

This needs a fixed `https` address, because Discord has to know it beforehand.

1. Set up [your own address](hosting.md#your-own-address), so `panel_url` is set.
2. [Developer Portal](https://discord.com/developers/applications) → your application → **OAuth2** → **Redirects**:
   add `https://your-address/login/back`.
3. On the same page, press **Reset Secret** and put the secret in `config.json` as `discord_client_secret`. Treat it
   like the token.

The login page then has a **Log in with Discord** button. The bot only learns the person's Discord ID and name.

## How it's protected

- Go checks every single request: who is it, and may they do this? The website only hides what you can't use. The
  bot checks again that members are in the server they ask about.
- Login codes and sessions are long random numbers. They're only kept in memory, and only as hashes. The cookie
  can't be read by scripts and isn't sent along by other websites.
- Requests from the tunnel arrive at a port of their own, so they can't pass as someone at the computer.
- Requests from other websites and for unknown addresses are refused. The page can't be put in a frame, and only
  runs its own scripts. Requests have a size limit, and there's a limit for how many you can send.

The tests for this are in `launcher/site_test.go`.

## Change the website

The website is written in Rust with [Leptos](https://leptos.dev), in `web/`. The finished files are in `web/dist`
and are part of the project, so **you only need Rust to change it**. Once:

1. Install [Rust](https://rustup.rs), then run `rustup target add wasm32-unknown-unknown`.
2. Install [Trunk](https://trunkrs.dev): `cargo install --locked trunk`

After each change:

```sh
web/build.sh
```

It checks, tests and builds. Commit `web/dist` together with your change. On Windows, try it in Git Bash; it was only tested on macOS so far.

To see the website with made-up data, without a bot (macOS and Linux):

```sh
DEMO=8090 go test ./launcher -run TestDemo -timeout 0
```

It prints login links for the owner and for a member. Start it again after each build.

**A new button that does something new** needs four small steps: name the action in `internal/api/api.go`, with who
may use it. Answer it in `internal/dashboard/control.go` (or in `launcher/site.go` if it has nothing to do with the
running bot). Add the same name to `web/src/api.rs`. Then use it on a page. The tests compare both sides and fail if
they don't match.
