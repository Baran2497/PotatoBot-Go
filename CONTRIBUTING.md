# Contributing

Thank you for helping! Open an issue for bugs and ideas, or send a pull request. For something big, open an issue
first, so nobody works for nothing.

**Never post** your token, `config.json`, the `data` folder or `/panel` links.

[How it's built](docs/ARCHITECTURE.md) shows where things are, and [Add a command or
feature](docs/add-a-feature.md) how to extend it.

## What makes a good change

- One purpose, and as little new code as solves the problem. Use what's there before adding a package.
- A test, if there's logic in it that can break.
- Existing bots keep working: the same commands, settings and data. New settings have a default that changes nothing.
- It works on Windows, macOS and Linux.

## Checks

GitHub runs these for every pull request. To run them yourself (macOS and Linux):

```sh
export PKG_CONFIG_PATH="$HOME/.local/lib/pkgconfig:$(brew --prefix 2>/dev/null)/lib/pkgconfig"
gofmt -l .
go vet -tags nolibopusfile ./...
go test -race -tags nolibopusfile ./...
```

On Windows, run `scripts\windows-env.bat` in a Command Prompt first, and leave out `-race`.

Always build with `-tags nolibopusfile`. The tests use a pretend Discord and need no token. Two more need the
internet: `AUDIO_TEST=1` streams real songs, `NET_TEST=1` checks Spotify links.

After a change in `web/` or `internal/api`, run `web/build.sh` and commit `web/dist` too. That needs Rust, see
[Change the website](docs/dashboard.md#change-the-website).
