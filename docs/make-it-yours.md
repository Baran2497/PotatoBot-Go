# Make it yours

To change only the name and colours, you don't need your own copy on GitHub. For your own code, press **Use this
template** on the [project's page](https://github.com/Baran2497/PotatoBot-Go), or **Fork** if that button isn't there or
if you want to send changes back.

## Name, emoji, colour and links

In the dashboard: **Settings → Make it yours**. Or in `config.json`:

| | |
|---|---|
| `brand.name` | the name in the dashboard and in messages |
| `brand.emoji` | shown next to the name |
| `brand.link` | your bot's website or source code |
| `brand.fact` | what `/facts` says. Empty: there's no such command |
| `embedcolor` | the colour of messages and rank cards, like `#118fff` |

The bot's own name and picture in Discord are changed in the
[Developer Portal](https://discord.com/developers/applications). What people see below its name, like "Listening
to…", is on the dashboard's **Presence** page.

If you share your version, change the defaults too: `defaultBrand` in `internal/config/features.go`, and
`config.example.json`. Please keep the `LICENSE` file with its names; that's all the licence asks.

## The dashboard's design

All colours, sizes and the font are at the top of [`web/style.css`](../web/style.css), once for light and once for
dark. The icon is [`web/icon.svg`](../web/icon.svg). After a change, [build the
website](dashboard.md#change-the-website).

## Rank cards

They're drawn in `internal/ranking/card.go`, with the fonts in `internal/ranking/fonts`.

## What it does

Switch features on and off in **Settings → What the bot does**, or [add your own](add-a-feature.md).
