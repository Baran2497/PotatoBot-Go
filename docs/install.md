# Install it by hand

The [quick start](../README.md#quick-start) is easier: the dashboard then guides you through everything. This page is
for those who prefer a terminal, and for Linux.

## 1. Create the bot (everyone)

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

## 2. Install it on your computer

### Windows

For 64-bit Windows 10 or 11 on an Intel or AMD processor.

1. On [this project's GitHub page](https://github.com/Baran2497/PotatoBot-Go), press **Code → Download ZIP**.
2. Right-click the ZIP → **Extract All**. Don't run anything from inside the ZIP.
3. Open the extracted folder and double-click **`install.bat`**.
   - If Windows says "Windows protected your PC", press **More info → Run anyway**.
   - Say **Yes** when an installer asks for permission. You need a few GB of free space, and it can take
     a while: it downloads Go, yt-dlp, deno, ffmpeg, cloudflared, a C compiler (MSYS2) and Discord's voice
     library, then builds the bot.
4. Wait for **Done!**

### macOS

Download and extract the ZIP (**Code → Download ZIP**) or clone it. In Terminal:

```sh
git clone https://github.com/Baran2497/PotatoBot-Go.git
cd PotatoBot-Go
./install.command
```

It uses [Homebrew](https://brew.sh) to install Go, yt-dlp, deno, ffmpeg, Opus, pkg-config and cloudflared,
downloads Discord's voice library, and builds the bot.

### Linux

Install Go 1.27.5 or newer, a C compiler, `pkg-config`, the Opus development package
(`libopus-dev` on Debian/Ubuntu), `ffmpeg`, a recent `yt-dlp`, `deno`, `curl`, `unzip`, and optionally
`cloudflared`. Then, in the project folder:

```sh
go mod download
sh "$(go list -m -f '{{.Dir}}' github.com/disgoorg/godave)/scripts/libdave_install.sh" v1.1.0
cp config.example.json config.json
```

## 3. Add your token and owner ID

Open `config.json` in a text editor (Windows: right-click → **Open with → Notepad**) and replace the two
placeholders. Keep the quotes around them.

| | what it is | where to get it |
| --- | --- | --- |
| `TOKEN` | your bot's password | [Discord Developer Portal](https://discord.com/developers/applications) → your application → **Bot** → **Reset Token** |
| `OWNER_ID` | **your own** Discord user ID, which makes you the bot's owner | Discord → Settings → Advanced → turn on **Developer Mode**, then right-click your name → **Copy User ID** |

> **Never share your token or `config.json`.** Anyone with the token controls your bot. If it ever leaks, press
> **Reset Token** right away.

## 4. Start it

| Windows | macOS | Linux |
| --- | --- | --- |
| double-click **`start.bat`** | double-click **`start.command`**, or run `./start.command` | `./start.command` |

It also shows a link to the [dashboard](dashboard.md). Type `/ping` in your server to check that it works. The bot is online as long as that window is open and the
computer is awake. It restarts itself after a crash. Press **Ctrl+C** to stop it (on Windows, answer `Y` if
it asks to terminate the batch job).
