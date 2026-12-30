// Package filter removes swear words and slurs, and warns whoever writes them.
package filter

// Swear & slur censoring — applies to everyone except the bot owner, also to moderators.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

// Filter removes swear words and warns whoever writes them.
type Filter struct {
	*core.Bot
	hookMu   sync.Mutex
	webhooks map[snowflake.ID]discord.IncomingWebhook
}

func New(b *core.Bot) *Filter {
	return &Filter{Bot: b, webhooks: map[snowflake.ID]discord.IncomingWebhook{}}
}

func (b *Filter) Feature() core.Feature {
	who := core.OptUser("user", "Who", true)
	return core.Feature{
		Name:    "filter",
		Intents: gateway.IntentGuildMessages | gateway.IntentMessageContent, // content: switch it on in the Developer Portal
		Commands: []core.Command{
			core.ModCmd("filter", "Swear filter tools", b.command, []string{"warnings", "clearwarnings"},
				core.Sub("warnings", "See someone's swear warnings", who),
				core.Sub("clearwarnings", "Clear someone's swear warnings", who),
				core.Sub("block", "Add a word to the filter"+core.OwnerTag, core.OptStr("word", "The word", true)),
				core.Sub("allow", "Stop the filter blocking a word"+core.OwnerTag, core.OptStr("word", "The word", true)),
			),
		},
		Help: map[string][]string{
			core.HelpMods: {
				"`/filter warnings` `clearwarnings` — someone's swear warnings",
			},
			core.HelpOwner: {
				"`/filter block` `allow` — the filter's words",
			},
		},
		Message: func(guild snowflake.ID, m discord.Message, _ bool) bool { return b.Censor(guild, m) },
	}
}

func (b *Filter) getWebhook(channel snowflake.ID) (discord.IncomingWebhook, error) {
	b.hookMu.Lock()
	h, ok := b.webhooks[channel]
	b.hookMu.Unlock()
	if ok {
		return h, nil
	}
	hooks, err := b.Client.Rest.GetWebhooks(channel)
	if err != nil {
		return discord.IncomingWebhook{}, err
	}
	var found *discord.IncomingWebhook
	for _, w := range hooks { // one from before the last restart
		if iw, ok := w.(discord.IncomingWebhook); ok && iw.Token != "" && iw.User != nil && iw.User.ID == b.Client.ID() {
			found = &iw
			break
		}
	}
	if found == nil {
		found, err = b.Client.Rest.CreateWebhook(channel, discord.WebhookCreate{Name: b.Cfg.Brand.Name + " Censor"})
		if err != nil {
			return discord.IncomingWebhook{}, err
		}
	}
	b.hookMu.Lock()
	b.webhooks[channel] = *found
	b.hookMu.Unlock()
	return *found, nil
}

const maxAttachment = 25 << 20

type attachment struct {
	name string
	data []byte
}

// newFiles makes fresh readers: an upload uses them up, so every attempt needs its own.
func newFiles(atts []attachment) []*discord.File {
	var files []*discord.File
	for _, a := range atts {
		files = append(files, discord.NewFile(a.name, "", bytes.NewReader(a.data)))
	}
	return files
}

// download attachments before the message (and its files) is deleted
func (b *Filter) downloadAttachments(m discord.Message) []attachment {
	var files []attachment
	left := maxAttachment // for all of them together
	for _, a := range m.Attachments {
		resp, err := b.HTTP.Get(a.URL)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, int64(left)+1))
		resp.Body.Close()
		if err == nil && resp.StatusCode == 200 && len(data) <= left {
			left -= len(data)
			files = append(files, attachment{a.Filename, data})
		}
	}
	return files
}

// repost the censored text (as the user, through a webhook) so the chat still makes sense
func (b *Filter) repost(m discord.Message, censored string, files []attachment, canWebhook bool) {
	name := core.Truncate(core.DisplayName(m), 80)
	if canWebhook {
		base, thread := m.ChannelID, snowflake.ID(0)
		if th, ok := b.Client.Caches.GuildThread(m.ChannelID); ok && th.ParentID() != nil {
			base, thread = *th.ParentID(), m.ChannelID
		}
		if hook, err := b.getWebhook(base); err == nil {
			_, err = b.Client.Rest.CreateWebhookMessage(hook.ID(), hook.Token, discord.WebhookMessageCreate{
				Content:  core.Truncate(censored, 2000), // starring words out makes the text longer
				Username: name, AvatarURL: core.AvatarURL(m.Author),
				AllowedMentions: &discord.AllowedMentions{}, Files: newFiles(files),
			}, rest.CreateWebhookMessageParams{ThreadID: thread})
			if err == nil {
				return
			}
			b.hookMu.Lock()
			delete(b.webhooks, base)
			b.hookMu.Unlock()
			log.Printf("Censor webhook failed, falling back to a normal message: %v", err)
		}
	}
	text := core.Truncate(fmt.Sprintf("**%s:** %s", name, censored), 2000)
	_, err := b.Client.Rest.CreateMessage(m.ChannelID, discord.NewMessageCreate().WithContent(text).
		WithAllowedMentions(&discord.AllowedMentions{}).WithFiles(newFiles(files)...))
	if err != nil {
		log.Printf("Could not repost censored message: %v", err)
	}
}

// warn counts a warning, or punishes when that was one too many. It returns both
// for the log; punished is "" if that didn't happen.
func (b *Filter) warn(guild snowflake.ID, m discord.Message) (warning, punished string) {
	var text string
	if limit := int64(b.Cfg.MaxWarnings); b.Cfg.SwearPunishment == "none" {
		count := b.DB.AddWarning(uint64(guild), uint64(m.Author.ID), 0)
		warning = fmt.Sprintf("warning %d", count)
		text = fmt.Sprintf("<@%d>, watch your language! (warning %d)", m.Author.ID, count)
	} else if count := b.DB.AddWarning(uint64(guild), uint64(m.Author.ID), limit); count >= limit {
		warning = fmt.Sprintf("warning %d of %d", count, limit)
		text, punished = b.punish(guild, m.Author)
	} else {
		warning = fmt.Sprintf("warning %d of %d", count, limit)
		next := map[string]string{"kick": "kicked", "timeout": "timed out", "ban": "banned"}[b.Cfg.SwearPunishment]
		text = fmt.Sprintf("<@%d>, watch your language! Warning **%d/%d** — %d more and you will be %s.", m.Author.ID, count, limit, limit-count, next)
	}
	_, _ = b.Client.Rest.CreateMessage(m.ChannelID, discord.NewMessageCreate().WithContent(text).
		WithAllowedMentions(&discord.AllowedMentions{Users: []snowflake.ID{m.Author.ID}}))
	return warning, punished
}

func (b *Filter) punishReason() string {
	return fmt.Sprintf("Swearing / slurs (%d warnings)", b.Cfg.MaxWarnings)
}

// punish returns the message to post, and what was done for the log.
func (b *Filter) punish(guild snowflake.ID, u discord.User) (text, done string) {
	reason := rest.WithReason(b.punishReason())
	var err error
	switch b.Cfg.SwearPunishment {
	case "ban":
		err = b.Client.Rest.AddBan(guild, u.ID, 0, reason)
		done = "🔨 Banned"
		text = fmt.Sprintf("**%s** has been banned for foul language.", core.Tag(u))
	case "timeout":
		until := time.Now().Add(time.Duration(b.Cfg.TimeoutMinutes) * time.Minute)
		_, err = b.Client.Rest.UpdateMember(guild, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewPtr(until)}, reason)
		done = fmt.Sprintf("🔇 Timed out for %d minute(s)", b.Cfg.TimeoutMinutes)
		text = fmt.Sprintf("<@%d> has been timed out for %d minutes for foul language.", u.ID, b.Cfg.TimeoutMinutes)
	case "kick":
		err = b.Client.Rest.RemoveMember(guild, u.ID, reason)
		done = "👢 Kicked"
		text = fmt.Sprintf("**%s** has been kicked for foul language.", core.Tag(u))
	}
	if err != nil {
		log.Printf("Punishment failed: %v", err)
		return fmt.Sprintf("<@%d> reached %d warnings, but I don't have permission to %s them.", u.ID, b.Cfg.MaxWarnings, b.Cfg.SwearPunishment), ""
	}
	return text, done
}

// Censor checks a message; returns true if it was censored.
func (b *Filter) Censor(guild snowflake.ID, m discord.Message) bool {
	if m.Author.Bot || m.WebhookID != nil || b.IsOwner(m.Author.ID) || m.Content == "" {
		return false
	}
	s := b.DB.Settings(uint64(guild))
	flagged, censored := CheckMessage(m.Content, s.FilterBlock, s.FilterAllow)
	if !flagged {
		return false
	}
	perms, known := b.BotPermsIn(guild, m.ChannelID)
	canDelete := !known || perms.Has(discord.PermissionManageMessages)
	canWebhook := !known || perms.Has(discord.PermissionManageWebhooks)

	// everything at the same time, so the message is gone as soon as possible
	var wg sync.WaitGroup
	var warning, punished string
	what := "🤬 Message removed"
	wg.Go(func() { warning, punished = b.warn(guild, m) })
	if canDelete {
		wg.Go(func() {
			files := b.downloadAttachments(m) // they're gone after deleting
			wg.Go(func() {
				if err := b.Client.Rest.DeleteMessage(m.ChannelID, m.ID); err != nil {
					log.Printf("Could not delete message: %v", err)
					what = notRemoved
				}
			})
			b.repost(m, censored, files, canWebhook)
		})
	} else {
		log.Printf("Missing Manage Messages permission in channel %d; can't censor.", m.ChannelID)
		what = notRemoved
	}
	wg.Wait()
	entries := []core.LogEntry{{What: fmt.Sprintf("%s (%s)", what, warning), User: m.Author, Channel: m.ChannelID,
		Message: strings.ReplaceAll(censored, `\*`, "*")}} // the log does that itself
	if punished != "" {
		entries = append(entries, core.LogEntry{What: punished, User: m.Author, Reason: b.punishReason()})
	}
	b.LogAction(guild, entries...)
	return true
}

const notRemoved = "🤬 Swearing in a message I couldn't remove"

func (b *Filter) command(c *core.Ctx) {
	g := c.Guild
	switch s := c.Sub(); s {
	case "warnings":
		u := c.Data.User("user")
		c.Send(core.Reply{Embeds: []discord.Embed{b.Embed(fmt.Sprintf("**%s** has %d swear warning(s).", core.Tag(u), b.DB.Warnings(uint64(g), uint64(u.ID))))}, Ephemeral: true})
	case "clearwarnings":
		u := c.Data.User("user")
		c.Defer(true) // checking them can take a while. Private: only what works is for everyone
		if err := b.ClearWarnings(g, c.By, u); err != nil {
			c.Fail(err.Error())
			return
		}
		c.Public(fmt.Sprintf("Cleared the swear warnings of **%s**.", core.Tag(u)))
	case "block", "allow":
		text, err := b.FilterWord(g, c.By, s, c.Data.String("word"))
		if err != nil {
			c.Fail(err.Error())
			return
		}
		// only you see this, so the word isn't posted in chat
		c.Send(core.Reply{Embeds: []discord.Embed{b.Embed(text)}, Ephemeral: true})
	}
}

// ClearWarnings forgets someone's swear warnings.
func (b *Filter) ClearWarnings(g snowflake.ID, by core.Actor, u discord.User) error {
	if !by.Owner { // the owner can do it for everyone, also for people who left
		if _, err := b.Target(g, by, u.ID); err != nil {
			return err
		}
	}
	b.DB.SetWarnings(uint64(g), uint64(u.ID), 0)
	b.LogAction(g, core.LogEntry{What: "🧽 Swear warnings cleared", User: u, By: by})
	return nil
}

// FilterWord puts a word on the server's "block" or "allow" list, or takes it
// off both ("remove").
func (b *Filter) FilterWord(g snowflake.ID, by core.Actor, action, word string) (string, error) {
	if word = NormalizeToken(word); word == "" {
		return "", errors.New("That word has no letters in it.")
	}
	text, what := fmt.Sprintf("`%s` is off this server's list.", word), "Word taken off the filter's lists"
	b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) {
		same := func(w string) bool { return w == word }
		s.FilterBlock, s.FilterAllow = slices.DeleteFunc(s.FilterBlock, same), slices.DeleteFunc(s.FilterAllow, same)
		switch action {
		case "block":
			s.FilterBlock = append(s.FilterBlock, word)
			text = fmt.Sprintf("`%s` is now blocked by the filter.", word)
			what = "Word blocked"
		case "allow":
			s.FilterAllow = append(s.FilterAllow, word)
			text = fmt.Sprintf("`%s` is now allowed.", word)
			what = "Word allowed"
		}
	})
	b.LogAction(g, core.LogEntry{What: fmt.Sprintf("📝 %s: ||%s||", what, core.Clean(word, 100)), By: by}) // hidden until it's clicked
	return text, nil
}
