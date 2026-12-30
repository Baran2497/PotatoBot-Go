# Keep it running

The bot is online as long as its window is open and the computer is awake. For a bot that's always there, use a
computer that stays on: an old laptop, a small server at home, or a rented one.

> Run only **one** copy of the bot with the same token. Two copies get in each other's way.

## On a Linux server

Install it as described in [install.md](install.md#linux), then run `./start.command` inside `tmux`, so it goes on
when you log out. It restarts the bot after a crash.

To open the dashboard, use `/panel` in Discord. If you need the rights of someone at the computer, for example to
change the token, forward the port over SSH and open the link that `start.command` shows:

```sh
ssh -L 8080:127.0.0.1:8080 you@your-server
```

## Docker

Everything the bot needs is in the image. Your settings and data stay outside, in the folder `data`.

> These files are new: only the project's automatic tests build them, and nobody has run a real bot with them yet. Please
> tell us how it went.

```sh
git clone https://github.com/Baran2497/PotatoBot-Go.git
cd PotatoBot-Go
mkdir -p data
cp config.example.json data/config.json
```

Put your token and owner ID in `data/config.json`, then:

```sh
docker compose up -d --build
docker compose logs -f
```

- **The dashboard:** type `/panel` in Discord. If it should only open on this computer, set `"panel_bind": "0.0.0.0"`
  and `"panel_tunnel": false` in `data/config.json`. The link from `/panel` then starts with `http://localhost:8080`.
- The token and the owner can only be changed in `data/config.json`, because nobody sits "at the computer" of a
  container.
- **"permission denied" on Linux?** The bot runs as user 1000: `sudo chown -R 1000:1000 data`
- **Update, also when songs stop playing:** `git pull`, then `docker compose build --pull --no-cache` and
  `docker compose up -d`

## Your own address

Instead of the changing Cloudflare address, you can use your own domain. Put a web server with `https` in front, for
example [Caddy](https://caddyserver.com), which takes care of the certificate:

```
bot.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

Then set `"panel_url": "https://bot.example.com"` in `config.json` and restart. That turns the free tunnel off. With
another web server, make sure it passes on the `Host` header and adds `X-Forwarded-For`.

Don't open the port to the internet without `https` in front: others could read along.

## Backup, moving and updating

- Everything that's yours is `config.json` and the folder `data`. Stop the bot before you copy them.
- **Move:** install the bot on the new computer, copy both over, and stop the old one.
- **Update:** download the new version, copy both into it, and start it. Old databases and settings keep working. New
  settings have defaults, so `config.json` doesn't have to change.
