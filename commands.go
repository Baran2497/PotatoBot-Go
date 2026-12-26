package main

// All commands are Discord slash commands: type "/" in Discord to see them,
// with their options shown as you type.
//
// Everyone:   /level /leaderboard /help /facts, /rank view, and all music commands
// Owner only: /rank (everything except "view"), /lockdown, /mod, /filter
//             (only the bot owner, OWNER_ID in config.json, can use these)

import (
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
)

/* ---------------- option helpers ---------------- */

func optUser(name, desc string, required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionUser{Name: name, Description: desc, Required: required}
}
func optInt(name, desc string, required bool, minV, maxV int) discord.ApplicationCommandOption {
	o := discord.ApplicationCommandOptionInt{Name: name, Description: desc, Required: required, MinValue: ptr(minV)}
	if maxV > 0 {
		o.MaxValue = ptr(maxV)
	}
	return o
}
func optStr(name, desc string, required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionString{Name: name, Description: desc, Required: required}
}
func optChannel(name, desc string) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionChannel{Name: name, Description: desc,
		ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildVoice}}
}
func sub(name, desc string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionSubCommand{Name: name, Description: desc, Options: opts}
}
func cmd(name, desc string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandCreate {
	return discord.SlashCommandCreate{Name: name, Description: desc, Options: opts}
}

const ownerTag = " (owner only)"

func slashDefinitions() []discord.ApplicationCommandCreate {
	who := optUser("user", "Who", true)
	return []discord.ApplicationCommandCreate{
		// everyone
		cmd("level", "Show your level, XP and progress (or someone else's)", optUser("user", "Whose level to show", false)),
		cmd("leaderboard", "Show the server leaderboard"),
		cmd("help", "Show all commands"),
		cmd("ping", "Check that the bot is working and how fast it answers"),
		cmd("facts", "🥔"),

		// ranks: "view" for everyone, the rest owner only
		cmd("rank", "View or change ranks",
			sub("view", "Show someone's rank card", optUser("user", "Whose rank to show", false)),
			sub("change", "Set someone's level"+ownerTag, who, optInt("level", "Their new level", true, 1, 0),
				optInt("xp", "XP into that level (default 0)", false, 0, 0)),
			sub("addlevels", "Add levels to someone"+ownerTag, who, optInt("amount", "How many levels", true, 1, 0)),
			sub("removelevels", "Remove levels from someone"+ownerTag, who, optInt("amount", "How many levels", true, 1, 0)),
			sub("addxp", "Give someone XP"+ownerTag, who, optInt("amount", "How much XP", true, 1, maxPointsEdit)),
			sub("removexp", "Take XP from someone"+ownerTag, who, optInt("amount", "How much XP", true, 1, 0)),
			sub("setxp", "Set someone's XP (levels them up if it's more than the level needs)"+ownerTag, who,
				optInt("amount", "Their XP", true, 0, maxPointsEdit)),
			sub("xpmultiplier", "How fast someone earns XP (1 = normal, 2 = double, 0 = none)"+ownerTag, who,
				discord.ApplicationCommandOptionFloat{Name: "multiplier", Description: "0 to 100", Required: true, MinValue: ptr(0.0), MaxValue: ptr(100.0)}),
			sub("serverxp", "How fast everyone in this server earns XP"+ownerTag,
				discord.ApplicationCommandOptionFloat{Name: "multiplier", Description: "0 to 100 (1 = normal)", Required: true, MinValue: ptr(0.0), MaxValue: ptr(100.0)}),
			sub("reset", "Reset someone's rank"+ownerTag, who),
			sub("resetall", "Reset EVERYONE's rank in this server"+ownerTag,
				discord.ApplicationCommandOptionBool{Name: "confirm", Description: "Set to True to really reset everyone", Required: true}),
			sub("registerall", "Add every member to the ranking"+ownerTag),
			sub("giverandom", "Give everyone a random amount of XP"+ownerTag, optInt("max", "Most XP one person can get (default 5)", false, 1, 1_000_000)),
		),

		// owner only: server-wide
		cmd("lockdown", "Stop everyone except the owner and admins from typing anywhere"+ownerTag,
			discord.ApplicationCommandOptionString{Name: "state", Description: "Turn lockdown on or off", Required: true,
				Choices: []discord.ApplicationCommandOptionChoiceString{{Name: "on", Value: "on"}, {Name: "off", Value: "off"}}}),
		cmd("mod", "Moderation tools"+ownerTag,
			sub("kick", "Kick a member", who, optStr("reason", "Why", false)),
			sub("ban", "Ban a member", who, optStr("reason", "Why", false)),
			sub("unban", "Unban someone", optStr("user_id", "Their user id", true)),
			sub("timeout", "Time out a member", who, optInt("minutes", "How long (max 40320 = 28 days)", true, 1, 40320), optStr("reason", "Why", false)),
			sub("untimeout", "Remove a timeout", who),
			sub("purge", "Delete recent messages in this channel", optInt("amount", "How many (1-100)", true, 1, 100)),
			sub("slowmode", "Set slowmode (0 = off)", optInt("seconds", "0 to 21600", true, 0, 21600), optChannel("channel", "Which channel (default: this one)")),
			sub("lock", "Stop everyone from typing in a channel", optChannel("channel", "Which channel (default: this one)")),
			sub("unlock", "Let everyone type in a channel again", optChannel("channel", "Which channel (default: this one)")),
			sub("say", "Make the bot say something", optStr("message", "What to say", true), optChannel("channel", "Where (default: this channel)")),
		),
		cmd("filter", "Swear filter tools"+ownerTag,
			sub("warnings", "See someone's swear warnings", who),
			sub("clearwarnings", "Clear someone's swear warnings", who),
			sub("block", "Add a word to the filter", optStr("word", "The word", true)),
			sub("allow", "Stop the filter blocking a word", optStr("word", "The word", true)),
		),

		// music (everyone)
		cmd("play", "Play a song — a name, or a YouTube / SoundCloud / Spotify link", optStr("song", "Song name or link", true)),
		cmd("skip", "Skip the current song"),
		cmd("pause", "Pause the music"),
		cmd("resume", "Resume the music"),
		cmd("stop", "Stop the music and clear the queue"),
		cmd("queue", "Show the queue"),
		cmd("nowplaying", "Show what's playing"),
		cmd("shuffle", "Shuffle the queue"),
		cmd("leave", "Make the bot leave the voice channel"),
		cmd("volume", "Change the volume (100 = original quality)", optInt("percent", "0 to 200", true, 0, 200)),
		cmd("remove", "Remove a song from the queue", optInt("number", "Its number in /queue", true, 1, 0)),
		cmd("panel", "Get your link to the web music panel"),
	}
}

// ClearGlobalCommands removes commands registered globally by older bot
// programs on this application. They'd show up next to ours in the "/" menu
// (some with the same names) and the bot can't answer them.
func (b *Bot) ClearGlobalCommands() {
	if _, err := b.Client.Rest.SetGlobalCommands(b.Client.ApplicationID, []discord.ApplicationCommandCreate{}); err != nil {
		log.Printf("Couldn't clear old global commands: %v", err)
	}
}

// RegisterSlash registers the commands in one server (instant, unlike global
// commands). This also replaces any old commands.
func (b *Bot) RegisterSlash(guild snowflake.ID) {
	if _, err := b.Client.Rest.SetGuildCommands(b.Client.ApplicationID, guild, slashDefinitions()); err != nil {
		log.Printf("Couldn't register slash commands in %d: %v", guild, err)
	}
}

/* ---------------- one command call ---------------- */

type SCtx struct {
	sentAfterDefer bool
	b              *Bot
	e              *events.ApplicationCommandInteractionCreate
	data           discord.SlashCommandInteractionData
	guild          snowflake.ID
	channel        snowflake.ID
	user           discord.User
	deferred       bool
	responded      bool
}

// answered: after a "thinking…" message, was the real answer sent?
func (c *SCtx) answered() bool { return c.sentAfterDefer }

func (c *SCtx) Sub() string {
	if c.data.SubCommandName != nil {
		return *c.data.SubCommandName
	}
	return ""
}

func (c *SCtx) OptUser(name string) (discord.User, bool) { return c.data.OptUser(name) }
func (c *SCtx) OptInt(name string) (int, bool)           { return c.data.OptInt(name) }
func (c *SCtx) OptStr(name string) string                { s, _ := c.data.OptString(name); return s }
func (c *SCtx) OptChannel(name string) snowflake.ID {
	if ch, ok := c.data.OptChannel(name); ok {
		return ch.ID
	}
	return c.channel
}

// Defer shows "thinking…" right away, for anything that may take a moment.
func (c *SCtx) Defer(ephemeral bool) {
	if !c.deferred {
		if err := c.e.DeferCreateMessage(ephemeral); err != nil {
			log.Printf("/%s: couldn't acknowledge the command: %v", c.data.CommandName(), err)
		}
		c.deferred, c.responded = true, true
	}
}

type reply struct {
	content   string
	embeds    []discord.Embed
	files     []*discord.File
	rows      []discord.LayoutComponent
	mention   snowflake.ID
	ephemeral bool
}

func (c *SCtx) Send(r reply) {
	mentions := &discord.AllowedMentions{}
	if r.mention != 0 {
		mentions.Users = []snowflake.ID{r.mention}
	}
	var err error
	if c.deferred {
		upd := discord.NewMessageUpdate().WithEmbeds(r.embeds...).AddFiles(r.files...).WithAllowedMentions(mentions)
		if r.content != "" {
			upd = upd.WithContent(r.content)
		}
		if r.rows != nil {
			upd = upd.WithComponents(r.rows...)
		}
		_, err = c.b.Client.Rest.UpdateInteractionResponse(c.e.ApplicationID(), c.e.Token(), upd)
		c.sentAfterDefer = true
	} else {
		m := discord.NewMessageCreate().WithEmbeds(r.embeds...).WithFiles(r.files...).
			WithEphemeral(r.ephemeral).WithAllowedMentions(mentions)
		if r.content != "" {
			m = m.WithContent(r.content)
		}
		if r.rows != nil {
			m = m.WithComponents(r.rows...)
		}
		err = c.e.CreateMessage(m)
	}
	c.responded = true
	if err != nil {
		log.Printf("/%s reply failed: %v", c.data.CommandName(), err)
	}
}

// OK replies with a normal message; Fail with a red one only the user sees.
func (c *SCtx) OK(text string) { c.Send(reply{embeds: []discord.Embed{c.b.Embed(text)}}) }
func (c *SCtx) Fail(text string) {
	c.Send(reply{embeds: []discord.Embed{c.b.ErrEmbed(errors.New(text))}, ephemeral: true})
}
func (c *SCtx) Result(text string, err error) {
	if err != nil {
		c.Fail(err.Error())
	} else {
		c.OK(text)
	}
}

// OwnerOnly refuses everyone except the bot owner (OWNER_ID in config.json).
func (c *SCtx) OwnerOnly() bool {
	if c.b.IsOwner(c.user.ID) {
		return true
	}
	c.Fail("⛔ Only the bot owner can use this command.")
	return false
}

/* ---------------- router ---------------- */

func (b *Bot) HandleSlash(e *events.ApplicationCommandInteractionCreate) {
	gid := e.GuildID()
	if gid == nil {
		_ = e.CreateMessage(discord.NewMessageCreate().WithContent("Use my commands in a server.").WithEphemeral(true))
		return
	}
	c := &SCtx{b: b, e: e, data: e.SlashCommandInteractionData(), guild: *gid, channel: e.Channel().ID(), user: e.User()}
	name := c.data.CommandName()
	if s := c.Sub(); s != "" {
		name += " " + s
	}
	log.Printf("/%s by %s", name, Tag(c.user))

	// Every command must get an answer, or Discord shows "thinking…" forever /
	// "The application did not respond".
	defer func() {
		if r := recover(); r != nil {
			log.Printf("/%s crashed: %v\n%s", name, r, debug.Stack())
			c.Fail("Something went wrong running that command. It's been logged in the bot's terminal.")
			return
		}
		if !c.responded || c.deferred && !c.answered() {
			log.Printf("/%s: unknown command or option, Discord may be showing an outdated version", name)
			c.Fail("I don't know that command. Discord may be showing an old version of it — press Ctrl+R (Cmd+R on Mac) in Discord to refresh the command list.")
		}
	}()

	switch c.data.CommandName() {
	case "ping":
		took := time.Since(e.ID().Time())
		c.OK(fmt.Sprintf("🏓 Pong! Answered in **%d ms** (connection to Discord: %d ms).", took.Milliseconds(), b.Client.Gateway.Latency().Milliseconds()))
	case "level":
		c.rankView()
	case "leaderboard":
		embed, rows := b.leaderboardPage(c.guild, 0, c.user.ID)
		c.Send(reply{embeds: []discord.Embed{embed}, rows: rows})
	case "help":
		c.help()
	case "facts":
		c.Send(reply{content: "Cam Loves Candy"})
	case "rank":
		c.rank()
	case "lockdown":
		if c.OwnerOnly() {
			c.lockdown()
		}
	case "mod":
		if c.OwnerOnly() {
			c.mod()
		}
	case "filter":
		if c.OwnerOnly() {
			c.filter()
		}
	default:
		c.music()
	}
}

func (c *SCtx) help() {
	b := c.b
	everyone := []string{
		"`/level [user]` — your level, XP and progress bar",
		"`/rank view [user]` — someone's rank card",
		"`/leaderboard` — the server leaderboard",
		"`/ping` — check the bot is working",
	}
	music := []string{
		"`/play <song or link>` — YouTube, SoundCloud, Spotify and more",
		"`/skip` `/pause` `/resume` `/stop` `/shuffle` `/leave`",
		"`/queue` `/nowplaying` `/remove <number>` `/volume <0-200>`",
		"`/panel` — your link to the web music panel",
	}
	e := b.Embed("Type `/` to see every command and its options as you type.").WithTitle("Commands").
		AddField("Everyone", strings.Join(everyone, "\n"), false).
		AddField("Music 🎶", strings.Join(music, "\n"), false)
	if b.IsOwner(c.user.ID) {
		e = e.AddField("Owner only", strings.Join([]string{
			"`/rank change <user> <level> [xp]` — set someone's level",
			"`/rank addlevels` `removelevels` `addxp` `removexp` `setxp` `reset`",
			"`/rank xpmultiplier` `serverxp` `registerall` `giverandom` `resetall`",
			"`/lockdown on|off` — stop everyone typing anywhere",
			"`/mod kick` `ban` `unban` `timeout` `untimeout` `purge` `slowmode` `lock` `unlock` `say`",
			"`/filter warnings` `clearwarnings` `block` `allow`",
		}, "\n"), false)
	}
	c.Send(reply{embeds: []discord.Embed{e}, ephemeral: true})
}

func (c *SCtx) music() {
	b, g := c.b, c.guild
	var text string
	var err error
	switch c.data.CommandName() {
	case "play":
		c.Defer(false) // looking a song up can take a few seconds
		name := GlobalOrUsername(c.user)
		if m := c.e.Member(); m != nil {
			name = MemberName(m.Member)
		}
		text, err = b.Play(g, c.user.ID, name, c.channel, 0, c.OptStr("song"))
	case "skip":
		text, err = b.Skip(g)
	case "pause":
		text, err = b.Pause(g)
	case "resume":
		text, err = b.Resume(g)
	case "stop":
		text, err = b.Stop(g)
	case "shuffle":
		text, err = b.Shuffle(g)
	case "leave":
		text, err = b.Leave(g)
	case "volume":
		n, _ := c.OptInt("percent")
		text, err = b.SetVolume(g, n)
	case "remove":
		n, _ := c.OptInt("number")
		text, err = b.Remove(g, n)
	case "queue", "nowplaying":
		c.Send(reply{embeds: []discord.Embed{b.QueueEmbed(g)}})
		return
	case "panel":
		if !b.PanelRunning() {
			c.Fail("The music panel isn't running. The bot's terminal says why.")
			return
		}
		// the link logs you in, so only you can see it
		c.Send(reply{embeds: []discord.Embed{b.PanelEmbed(b.PanelLink(g, c.user.ID))}, ephemeral: true})
		return
	default:
		return
	}
	if err != nil && c.deferred {
		c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(err)}})
		return
	}
	c.Result(text, err)
}
