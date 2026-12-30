# Add your own command or feature

A **feature** is a folder in `internal/` with everything that belongs together: its commands, what it does with
messages, its lines in `/help` and its tests. [`internal/example`](../internal/example) is a complete one in
under 40 lines. It's a dice, `/roll`, and it's switched off. To see it work, set `"example": true` under `features` in
`config.json` and restart the bot.

You need [Go and the other tools](install.md) on your computer. Rust is only needed to change the
[dashboard](dashboard.md#change-the-website).

## Add a command to a feature

Commands are in the list that `Feature()` returns. This adds `/coin` to the example:

```go
Commands: []core.Command{
	core.Cmd("roll", ...),
	core.Cmd("coin", "Flip a coin", e.coin),
},
```

```go
func (e *Example) coin(c *core.Ctx) {
	side := "Heads"
	if rand.IntN(2) == 0 {
		side = "Tails"
	}
	c.OK("🪙 " + side)
}
```

Restart the bot, and the command is there. What you'll use most:

| | |
|---|---|
| `core.Cmd` / `core.OwnerCmd` | a command for everyone / only for the bot's owner (checked for you) |
| `core.ModCmd` | a command for moderators too: say which subcommands. Before doing something to a member, ask `b.Target` whether they may |
| `b.LogAction` | write something in the server's moderation log |
| `core.OptStr`, `OptInt`, `OptUser`, `OptChannel` | what people can fill in. Read it with `c.Data.OptString("name")` and so on |
| `core.Sub` | a command inside a command, like `/mod kick`. `c.Sub()` says which one was used |
| `c.OK`, `c.Fail`, `c.Result(text, err)` | answer. `Fail` is only seen by the one who asked |
| `c.Send(core.Reply{...})` | answer with pictures, embeds or buttons |
| `c.Defer(false)` | call this **first** if the answer may take longer than 3 seconds, or Discord gives up |
| `c.Event` | everything else disgo can do, like forms. Set `c.Answered = true` if you answer with it |
| `c.Guild`, `c.Channel`, `c.User` | where, and who |

## Add a whole feature

1. Copy the folder `internal/example`, for example to `internal/quotes`, and rename what's in it. Give it its own
   `Name`.
2. Put it in the list in [`features.go`](../features.go). The order counts for messages: the first feature that
   says it's done with a message keeps it from the ones below.
3. Give it a switch in [`internal/config/features.go`](../internal/config/features.go): name, title, a sentence,
   and whether it's on by default. It then shows up in the dashboard's settings.
4. Run the [checks](../CONTRIBUTING.md#checks). They notice a forgotten switch, and a command Discord wouldn't
   accept.

A feature can also:

- **read messages:** set `Message`. Return `true` if you've dealt with it, for example deleted it. See
  `internal/filter`.
- **react to events** such as buttons, or somebody joining: `Events`. See `internal/ranking`.
- **ask Discord for more:** `Intents` says what your feature has to be told about.
- **clean up** when the bot stops: `Stop`.
- **remember things:** for a setting for each server, add a field to `GuildSettings` in
  `internal/storage/storage.go` and use `b.DB.Settings` and `b.DB.UpdateSettings`. For lists of your own, make a
  table next to the others there and use `Load`, `Put` and `Delete`, like `internal/music/blacklist.go`.

Two rules keep the bot healthy. Commands and events run at the same time, so data they share needs a
`sync.Mutex`. And never hold that lock while you wait for Discord or a website.

## Test it

`coretest.Discord` is a pretend Discord, so tests need no token and post nothing. `coretest.Slash` runs a command
the way Discord would and returns the answer. See
[`example_test.go`](../internal/example/example_test.go).

## Remove a feature

**Switch it off** in the dashboard's settings, or with `"music": false` under `features` in `config.json`. Its
commands disappear from Discord and it does nothing anymore. That's enough for almost everyone.

**To delete the code** too, take it out of `features.go`, `internal/config/features.go` and
`config.example.json`, then delete its folder. That's all for the example. The dashboard also uses music, ranking,
the filter and moderation, so for those you also have to remove their parts in `internal/dashboard`,
`internal/api/api.go` and `web/src/pages`. `go vet` and `web/build.sh` point out what's left.
