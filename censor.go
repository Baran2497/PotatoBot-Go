package main

// Swear & slur censoring — applies to everyone except the bot owner.

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"
)

const webhookName = "PotatoBot Censor"

func (b *Bot) getWebhook(channel snowflake.ID) (discord.IncomingWebhook, error) {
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
	for _, w := range hooks {
		if iw, ok := w.(discord.IncomingWebhook); ok && iw.Token != "" && iw.User != nil && iw.User.ID == b.Client.ID() {
			found = &iw
			break
		}
	}
	if found == nil {
		found, err = b.Client.Rest.CreateWebhook(channel, discord.WebhookCreate{Name: webhookName})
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
func (b *Bot) downloadAttachments(m discord.Message) []attachment {
	var files []attachment
	for _, a := range m.Attachments {
		resp, err := b.HTTP.Get(a.URL)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachment+1))
		resp.Body.Close()
		if err == nil && resp.StatusCode == 200 && len(data) <= maxAttachment {
			files = append(files, attachment{a.Filename, data})
		}
	}
	return files
}

// repost the censored text (as the user, through a webhook) so the chat still makes sense
func (b *Bot) repost(m discord.Message, censored string, files []attachment, canWebhook bool) {
	name := Truncate(DisplayName(m), 80)
	if strings.TrimSpace(censored) == "" {
		censored = "​"
	}
	if canWebhook {
		base, thread := m.ChannelID, snowflake.ID(0)
		if th, ok := b.Client.Caches.GuildThread(m.ChannelID); ok && th.ParentID() != nil {
			base, thread = *th.ParentID(), m.ChannelID
		}
		if hook, err := b.getWebhook(base); err == nil {
			_, err = b.Client.Rest.CreateWebhookMessage(hook.ID(), hook.Token, discord.WebhookMessageCreate{
				Content:  Truncate(censored, 2000), // starring words out makes the text longer
				Username: name, AvatarURL: AvatarURL(m.Author),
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
	text := Truncate(fmt.Sprintf("**%s:** %s", name, censored), 2000)
	_, err := b.Client.Rest.CreateMessage(m.ChannelID, discord.NewMessageCreate().WithContent(text).
		WithAllowedMentions(&discord.AllowedMentions{}).WithFiles(newFiles(files)...))
	if err != nil {
		log.Printf("Could not repost censored message: %v", err)
	}
}

// punish after too many warnings; returns the message to post
func (b *Bot) punish(guild snowflake.ID, u discord.User) string {
	max := b.Cfg.MaxWarnings
	reason := rest.WithReason(fmt.Sprintf("Swearing / slurs (%d warnings)", max))
	var err error
	var text string
	switch b.Cfg.SwearPunishment {
	case "none":
		return ""
	case "ban":
		err = b.Client.Rest.AddBan(guild, u.ID, 0, reason)
		text = fmt.Sprintf("**%s** has been banned for foul language.", Tag(u))
	case "timeout":
		until := time.Now().Add(time.Duration(b.Cfg.TimeoutMinutes) * time.Minute)
		_, err = b.Client.Rest.UpdateMember(guild, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewPtr(until)}, reason)
		text = fmt.Sprintf("<@%d> has been timed out for %d minutes for foul language.", u.ID, b.Cfg.TimeoutMinutes)
	default:
		err = b.Client.Rest.RemoveMember(guild, u.ID, reason)
		text = fmt.Sprintf("**%s** has been kicked for foul language.", Tag(u))
	}
	if err != nil {
		log.Printf("Punishment failed: %v", err)
		return fmt.Sprintf("<@%d> reached %d warnings, but I don't have permission to %s them.", u.ID, max, b.Cfg.SwearPunishment)
	}
	return text
}

// Censor checks a message; returns true if it was censored.
func (b *Bot) Censor(guild snowflake.ID, m discord.Message) bool {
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

	var wg sync.WaitGroup
	wg.Add(2)
	// clean up: delete the original and post the censored copy at the same time
	go func() {
		defer wg.Done()
		if !canDelete {
			log.Printf("Missing Manage Messages permission in channel %d; can't censor.", m.ChannelID)
			return
		}
		files := b.downloadAttachments(m)
		var inner sync.WaitGroup
		inner.Add(1)
		go func() {
			defer inner.Done()
			if err := b.Client.Rest.DeleteMessage(m.ChannelID, m.ID); err != nil {
				log.Printf("Could not delete message: %v", err)
			}
		}()
		b.repost(m, censored, files, canWebhook)
		inner.Wait()
	}()
	// warn (or punish), also in parallel
	go func() {
		defer wg.Done()
		max := int64(b.Cfg.MaxWarnings)
		limit := max
		if b.Cfg.SwearPunishment == "none" {
			limit = 0
		}
		count := b.DB.AddWarning(uint64(guild), uint64(m.Author.ID), limit)
		var text string
		if limit > 0 && count >= limit {
			text = b.punish(guild, m.Author)
		} else {
			who := fmt.Sprintf("<@%d>", m.Author.ID)
			if b.Cfg.SwearPunishment == "none" {
				text = fmt.Sprintf("%s, watch your language! (warning %d)", who, count)
			} else {
				verb := map[string]string{"timeout": "timed out", "ban": "banned"}[b.Cfg.SwearPunishment]
				if verb == "" {
					verb = "kicked"
				}
				text = fmt.Sprintf("%s, watch your language! Warning **%d/%d** — %d more and you will be %s.", who, count, max, max-count, verb)
			}
		}
		if text != "" {
			_, _ = b.Client.Rest.CreateMessage(m.ChannelID, discord.NewMessageCreate().WithContent(text).
				WithAllowedMentions(&discord.AllowedMentions{Users: []snowflake.ID{m.Author.ID}}))
		}
	}()
	wg.Wait()
	return true
}
