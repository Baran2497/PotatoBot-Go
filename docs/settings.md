# All settings

They're all in `config.json`. You can change the most important ones in the dashboard. Restart the bot after
changing them. What you leave out has a default.

| key | meaning |
| --- | --- |
| `TOKEN` | bot token. The `DISCORD_TOKEN` environment variable overrides it |
| `OWNER_ID` | your Discord user ID. The owner can use every command, isn't filtered, and chooses the [moderators](using.md#moderators) |
| `maximum_leaderboard` | how many people the leaderboard shows (at least 10) |
| `embedcolor` | color of messages and rank cards |
| `xp_cooldown_seconds` | minimum time between messages that earn XP |
| `max_warnings` | swear warnings before the punishment |
| `swear_punishment` | `kick`, `ban`, `timeout` or `none` |
| `timeout_minutes` | how long a `timeout` punishment lasts |
| `music_volume` | starting volume, 0-200 (100 = original audio) |
| `panel_port` | the dashboard's port |
| `panel_bind` | `127.0.0.1` = this computer only (and the tunnel), `0.0.0.0` = your network too, without encryption |
| `panel_tunnel` | `true` = a free public address for the [dashboard](dashboard.md#from-the-internet) |
| `panel_url` | [your own address](hosting.md#your-own-address) for the dashboard, if you have one. Turns the tunnel off. The `PANEL_URL` environment variable overrides it |
| `discord_client_secret` | for [Log in with Discord](dashboard.md#log-in-with-discord). Keep it secret |
| `features` | switches parts on (`true`) and off (`false`): `music`, `ranking`, `filter`, `moderation`, `welcome` (message and role for new members), `roles` (pick-your-own roles), `reminders`, `dashboard` (for members: `/panel`, the tunnel and their logins; yours stays) and `example` |
| `brand` | `name`, `emoji`, `link` and `fact`: [make it yours](make-it-yours.md) |

The bot's status in Discord is in `data/presence.json`; change it on the dashboard's **Presence** page. Ranks,
warnings and server settings are in the database `data/enmap.sqlite`.
