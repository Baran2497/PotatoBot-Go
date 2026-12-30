package core

// All commands are Discord slash commands: type "/" in Discord to see them,
// with their options shown as you type.
//
// Everyone:   /level /leaderboard /help /facts, /rank view, and all music commands
// Moderators: /lockdown, /mod (except "say"), /filter warnings and clearwarnings
//             (whoever has a role chosen with /staff, see staff.go)
// Owner only: /staff, /mod say, /filter block and allow, /rank (except "view")
//             (only the bot owner, OWNER_ID in config.json; they can use everything)

import (
	"errors"
	"log"
	"runtime/debug"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
)

/* ---------------- option helpers ---------------- */

func OptUser(name, desc string, required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionUser{Name: name, Description: desc, Required: required}
}
func OptInt(name, desc string, required bool, minV, maxV int) discord.ApplicationCommandOption {
	o := discord.ApplicationCommandOptionInt{Name: name, Description: desc, Required: required, MinValue: new(minV)}
	if maxV > 0 {
		o.MaxValue = new(maxV)
	}
	return o
}
func OptStr(name, desc string, required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionString{Name: name, Description: desc, Required: required}
}
func OptChannel(name, desc string) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionChannel{Name: name, Description: desc,
		ChannelTypes: []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildVoice}}
}
func OptRole(name, desc string) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionRole{Name: name, Description: desc, Required: true}
}
func Sub(name, desc string, opts ...discord.ApplicationCommandOption) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionSubCommand{Name: name, Description: desc, Options: opts}
}
func Cmd(name, desc string, run func(*Ctx), opts ...discord.ApplicationCommandOption) Command {
	return Command{SlashCommandCreate: discord.SlashCommandCreate{Name: name, Description: desc, Options: opts}, Run: run}
}

// ownerCmd is a command that only the bot owner can use.
func OwnerCmd(name, desc string, run func(*Ctx), opts ...discord.ApplicationCommandOption) Command {
	c := Cmd(name, desc+OwnerTag, run, opts...)
	c.Owner = true
	return c
}

const OwnerTag = " (owner only)"

// ModCmd is a command that moderators can use too, but only the subcommands in
// mods ("" = a command without any). The others stay owner only: add OwnerTag to
// their descriptions.
func ModCmd(name, desc string, run func(*Ctx), mods []string, opts ...discord.ApplicationCommandOption) Command {
	c := Cmd(name, desc+" (moderators only)", run, opts...)
	c.Owner, c.Mods = true, mods
	return c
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
	if _, err := b.Client.Rest.SetGuildCommands(b.Client.ApplicationID, guild, b.SlashDefinitions()); err != nil {
		log.Printf("Couldn't register slash commands in %d: %v", guild, err)
	}
}

/* ---------------- one command call ---------------- */

type Ctx struct {
	b        *Bot
	Event    *events.ApplicationCommandInteractionCreate
	Data     discord.SlashCommandInteractionData
	Guild    snowflake.ID
	Channel  snowflake.ID
	User     discord.User
	By       Actor // User, with their roles and rights at this moment
	deferred bool  // shows "thinking…"
	Answered bool  // set this yourself after answering through Event, with a form for example
}

func (c *Ctx) Sub() string {
	if c.Data.SubCommandName != nil {
		return *c.Data.SubCommandName
	}
	return ""
}

// OptChannel: this channel, if none was chosen.
func (c *Ctx) OptChannel(name string) snowflake.ID {
	if ch, ok := c.Data.OptChannel(name); ok {
		return ch.ID
	}
	return c.Channel
}

// Defer shows "thinking…" right away, for anything that may take a moment.
func (c *Ctx) Defer(ephemeral bool) {
	if !c.deferred {
		if err := c.Event.DeferCreateMessage(ephemeral); err != nil {
			log.Printf("/%s: couldn't acknowledge the command: %v", c.Data.CommandName(), err)
		}
		c.deferred = true
	}
}

// Working shows everyone what's going on; the next Send replaces it.
func (c *Ctx) Working(text string) {
	c.OK(text)
	c.deferred, c.Answered = true, false
}

type Reply struct {
	Content   string
	Embeds    []discord.Embed
	Files     []*discord.File
	Rows      []discord.LayoutComponent
	Mention   snowflake.ID
	Ephemeral bool
}

func (c *Ctx) Send(r Reply) {
	mentions := &discord.AllowedMentions{}
	if r.Mention != 0 {
		mentions.Users = []snowflake.ID{r.Mention}
	}
	var err error
	if c.deferred {
		upd := discord.NewMessageUpdate().WithEmbeds(r.Embeds...).AddFiles(r.Files...).WithAllowedMentions(mentions)
		if r.Content != "" {
			upd = upd.WithContent(r.Content)
		}
		if r.Rows != nil {
			upd = upd.WithComponents(r.Rows...)
		}
		_, err = c.b.Client.Rest.UpdateInteractionResponse(c.Event.ApplicationID(), c.Event.Token(), upd)
	} else {
		m := discord.NewMessageCreate().WithEmbeds(r.Embeds...).WithFiles(r.Files...).
			WithEphemeral(r.Ephemeral).WithAllowedMentions(mentions)
		if r.Content != "" {
			m = m.WithContent(r.Content)
		}
		if r.Rows != nil {
			m = m.WithComponents(r.Rows...)
		}
		err = c.Event.CreateMessage(m)
	}
	c.Answered = true
	if err != nil {
		log.Printf("/%s reply failed: %v", c.Data.CommandName(), err)
	}
}

// Public shows everyone the answer after Defer(true), when only what goes wrong
// should be private. Discord can't make a private answer public, so that one is
// deleted and a new message follows.
func (c *Ctx) Public(text string) {
	app, token := c.Event.ApplicationID(), c.Event.Token()
	if err := c.b.Client.Rest.DeleteInteractionResponse(app, token); err != nil {
		log.Printf("/%s: couldn't make the answer public: %v", c.Data.CommandName(), err)
		c.OK(text) // only for them, but better than none
		return
	}
	c.Answered = true
	if _, err := c.b.Client.Rest.CreateFollowupMessage(app, token, discord.NewMessageCreate().
		WithEmbeds(c.b.Embed(text)).WithAllowedMentions(&discord.AllowedMentions{})); err != nil {
		log.Printf("/%s reply failed: %v", c.Data.CommandName(), err)
	}
}

// OK replies with a normal message; Fail with a red one only the user sees
// (or everyone, after Defer(false)).
func (c *Ctx) OK(text string)   { c.Send(Reply{Embeds: []discord.Embed{c.b.Embed(text)}}) }
func (c *Ctx) Fail(text string) { c.Result("", errors.New(text)) }
func (c *Ctx) Result(text string, err error) {
	if err != nil {
		c.Send(Reply{Embeds: []discord.Embed{c.b.ErrEmbed(err)}, Ephemeral: true})
	} else {
		c.OK(text)
	}
}

// OwnerOnly refuses everyone except the bot owner (OWNER_ID in config.json).
func (c *Ctx) OwnerOnly() bool {
	if c.b.IsOwner(c.User.ID) {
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
	c := &Ctx{b: b, Event: e, Data: e.SlashCommandInteractionData(), Guild: *gid, Channel: e.Channel().ID(), User: e.User(),
		By: Actor{Owner: b.IsOwner(e.User().ID)}}
	if m := e.Member(); m != nil {
		c.By.Member = m.Member
	}
	name := c.Data.CommandName()
	if s := c.Sub(); s != "" {
		name += " " + s
	}
	log.Printf("/%s by %s", name, Tag(c.User))

	// Every command must get an answer, or Discord shows "thinking…" forever /
	// "The application did not respond".
	defer func() {
		if r := recover(); r != nil {
			log.Printf("/%s crashed: %v\n%s", name, r, debug.Stack())
			c.Fail("Something went wrong running that command. It's been logged in the bot's terminal.")
			return
		}
		if !c.Answered {
			log.Printf("/%s: unknown command or option, Discord may be showing an outdated version", name)
			c.Fail("I don't know that command. Discord may be showing an old version of it — press Ctrl+R (Cmd+R on Mac) in Discord to refresh the command list.")
		}
	}()

	run, ok := b.Commands[c.Data.CommandName()]
	if ok && c.mayRun(run) {
		run.Run(c)
	}
}
