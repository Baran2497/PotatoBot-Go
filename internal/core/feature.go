package core

import (
	"log"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"
)

// Feature is one part of the bot, with everything that belongs to it. The list
// of all features is in features.go.
type Feature struct {
	Name     string          // its switch in config.Switches; "" = always on
	Intents  gateway.Intents // what Discord has to tell the bot
	Commands []Command
	Help     map[string][]string // lines for /help, by section
	Events   []bot.EventListener
	// Message gets every new or edited message from a person. Features see it in
	// the order of the list, until one says it's handled (deleted, for example).
	Message func(guild snowflake.ID, m discord.Message, edited bool) (handled bool)
	Stop    func() // when the bot shuts down
}

// Command is one slash command. Discord's rules: a name of 1-32 small letters, a
// description of 1-100 characters, up to 25 options, the required ones first.
type Command struct {
	discord.SlashCommandCreate
	Owner bool     // only for the bot owner
	Mods  []string // except these subcommands, which moderators can use too; see ModCmd
	Run   func(c *Ctx)
}

// Sections of /help. A feature can also have one of its own.
const (
	HelpEveryone = "Everyone"
	HelpMods     = "Moderators" // only they and the owner see it
	HelpOwner    = "Owner only" // only the owner sees it
)

// Use adds the features that are switched on. Call it once, before connecting.
func (b *Bot) Use(features ...Feature) {
	b.features = nil
	b.Commands = map[string]Command{}
	for _, f := range features {
		if f.Name != "" && !b.Cfg.On(f.Name) {
			continue
		}
		b.features = append(b.features, f)
		for _, c := range f.Commands {
			b.Commands[c.Name] = c
		}
	}
}

func (b *Bot) SlashDefinitions() []discord.ApplicationCommandCreate {
	var out []discord.ApplicationCommandCreate
	for _, f := range b.features {
		for _, c := range f.Commands {
			out = append(out, c.SlashCommandCreate)
		}
	}
	return out
}

// HandleMessage passes a message on to the features.
func (b *Bot) HandleMessage(guild snowflake.ID, m discord.Message, edited bool) {
	if m.Author.Bot || m.WebhookID != nil {
		return
	}
	for _, f := range b.features {
		if f.Message != nil && f.Message(guild, m, edited) {
			return
		}
	}
}

// Intents is what the features need to hear from Discord.
func (b *Bot) Intents() gateway.Intents {
	var all gateway.Intents
	for _, f := range b.features {
		all |= f.Intents
	}
	return all
}

// Listeners are the events of all features.
func (b *Bot) Listeners() []bot.EventListener {
	var out []bot.EventListener
	for _, f := range b.features {
		out = append(out, f.Events...)
	}
	return out
}

// Close ends what the features are still doing, and gives the moderation logs a
// moment to arrive.
func (b *Bot) Close() {
	defer func() {
		logged := make(chan struct{})
		go func() { b.Logging.Wait(); close(logged) }()
		select {
		case <-logged:
		case <-time.After(3 * time.Second): // launcher/ doesn't wait forever
			log.Print("Stopped before everything was in the moderation log.")
		}
	}()
	for _, f := range b.features {
		if f.Stop != nil {
			f.Stop()
		}
	}
}

func (b *Bot) help(c *Ctx) {
	var sections []string
	lines := map[string][]string{}
	add := func(name string) {
		if _, ok := lines[name]; !ok {
			sections = append(sections, name)
			lines[name] = nil
		}
	}
	add(HelpEveryone)
	for _, f := range b.features {
		for section, text := range f.Help {
			if section != HelpOwner && section != HelpMods {
				add(section)
			}
			lines[section] = append(lines[section], text...)
		}
	}
	if b.isMod(c.Guild, c.By) {
		sections = append(sections, HelpMods)
	}
	if c.By.Owner {
		sections = append(sections, HelpOwner)
	}
	e := b.Embed("Type `/` to see every command and its options as you type.").WithTitle("Commands")
	for _, s := range sections {
		if len(lines[s]) > 0 {
			e = e.AddField(s, strings.Join(lines[s], "\n"), false)
		}
	}
	c.Send(Reply{Embeds: []discord.Embed{e}, Ephemeral: true})
}
