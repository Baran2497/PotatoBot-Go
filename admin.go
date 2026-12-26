package main

// Owner-only admin commands (HandleSlash already checked the owner).

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"
)

var lockPerms = discord.PermissionSendMessages | discord.PermissionSendMessagesInThreads

const noPerm = "I can't do that (I'm missing a permission, or their role is higher than mine)."

func permStr(p discord.Permissions) string { return strconv.FormatUint(uint64(p), 10) }
func parsePerm(s string) discord.Permissions {
	n, _ := strconv.ParseUint(s, 10, 64)
	return discord.Permissions(n)
}

// setOverwrite writes an exact allow/deny overwrite (role or member).
func (b *Bot) setOverwrite(channel, id snowflake.ID, member bool, allow, deny discord.Permissions) error {
	if member {
		return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.MemberPermissionOverwriteUpdate{Allow: &allow, Deny: &deny})
	}
	return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.RolePermissionOverwriteUpdate{Allow: &allow, Deny: &deny})
}

func (b *Bot) restoreOverwrite(channel, id snowflake.ID, member bool, saved *SavedOverwrite) error {
	var err error
	if saved == nil {
		err = b.Client.Rest.DeletePermissionOverwrite(channel, id)
	} else {
		err = b.setOverwrite(channel, id, member, parsePerm(saved.Allow), parsePerm(saved.Deny))
	}
	if alreadyGone(err) {
		return nil
	}
	return err
}

// alreadyGone: the channel or overwrite was deleted since, so there's nothing left to restore.
func alreadyGone(err error) bool {
	return rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownChannel, rest.JSONErrorCodeUnknownPermissionOverwrite)
}

// onlyChanged keeps the channels lockdown really changed. One the bot can't
// edit has nothing to restore, and trying would keep "off" from ever finishing.
func onlyChanged(channels map[string]SavedChannel, writes map[string]int) map[string]SavedChannel {
	kept := map[string]SavedChannel{}
	for id, sc := range channels {
		if writes[id] > 0 {
			kept[id] = sc
		}
	}
	return kept
}

type lockable struct {
	id   snowflake.ID
	name string
	ows  discord.PermissionOverwrites
}

// text-like channels (text, news, forum, voice/stage chat)
func (b *Bot) lockableChannels(guild snowflake.ID) []lockable {
	var out []lockable
	for ch := range b.Client.Caches.ChannelsForGuild(guild) {
		switch ch.Type() {
		case discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildForum,
			discord.ChannelTypeGuildVoice, discord.ChannelTypeGuildStageVoice:
			out = append(out, lockable{ch.ID(), ch.Name(), ch.PermissionOverwrites()})
		}
	}
	return out
}

func (c *SCtx) lockdown() {
	b, g := c.b, c.guild
	on := c.OptStr("state") == "on"
	me := b.Client.ID()
	mine := b.GuildPerms(g, me)
	if !mine.Has(discord.PermissionManageRoles) || !mine.Has(discord.PermissionManageChannels) {
		c.Fail("I need the **Manage Roles** and **Manage Channels** permissions for lockdown.")
		return
	}
	everyone := g // the @everyone role has the server's id
	state := b.DB.Settings(uint64(g)).Lockdown
	if on && state != nil {
		c.Fail("The server is already on lockdown.")
		return
	}
	if !on && state == nil {
		c.Fail("The server isn't on lockdown.")
		return
	}
	c.Defer(false) // touches every channel, can take a few seconds
	var failed []string

	if on {
		// the owner and the bot keep talking during lockdown (admins already can)
		var exempt []snowflake.ID
		for _, u := range []snowflake.ID{c.user.ID, me} {
			if !b.GuildPerms(g, u).Has(discord.PermissionAdministrator) {
				exempt = append(exempt, u)
			}
		}
		role, ok := b.Client.Caches.Role(g, everyone)
		if !ok { // without the current permissions, "off" couldn't restore them
			c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(errors.New("I haven't finished loading this server yet, try again in a moment"))}})
			return
		}
		rolePerms := role.Permissions
		saved := Lockdown{RolePerms: permStr(rolePerms), Channels: map[string]SavedChannel{}}
		channels := b.lockableChannels(g)
		for _, ch := range channels {
			sc := SavedChannel{Members: map[string]*SavedOverwrite{}}
			if cur, ok := ch.ows.Role(everyone); ok {
				sc.Everyone = &SavedOverwrite{Allow: permStr(cur.Allow), Deny: permStr(cur.Deny), Type: 0}
			}
			for _, u := range exempt {
				if mo, ok := ch.ows.Member(u); ok {
					sc.Members[u.String()] = &SavedOverwrite{Allow: permStr(mo.Allow), Deny: permStr(mo.Deny), Type: 1}
				} else {
					sc.Members[u.String()] = nil
				}
			}
			saved.Channels[ch.id.String()] = sc
		}
		// save everything first, so "off" can always restore even if something fails halfway
		b.DB.UpdateSettings(uint64(g), func(s *GuildSettings) { cp := saved; s.Lockdown = &cp })
		newPerms := rolePerms.Remove(lockPerms)
		if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &newPerms}, rest.WithReason("Server lockdown")); err != nil {
			b.DB.UpdateSettings(uint64(g), func(s *GuildSettings) { s.Lockdown = nil })
			c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(fmt.Errorf("couldn't change the @everyone role: %v", err))}})
			return
		}
		writes := map[string]int{} // successful changes per channel
		for _, ch := range channels {
			cur, _ := ch.ows.Role(everyone)
			ok := true
			set := func(id snowflake.ID, member bool, allow, deny discord.Permissions) {
				if b.setOverwrite(ch.id, id, member, allow, deny) == nil {
					writes[ch.id.String()]++
				} else {
					ok = false
				}
			}
			for _, u := range exempt {
				mo, _ := ch.ows.Member(u)
				set(u, true, mo.Allow.Add(discord.PermissionSendMessages), mo.Deny.Remove(discord.PermissionSendMessages))
			}
			set(everyone, false, cur.Allow.Remove(lockPerms), cur.Deny.Add(lockPerms))
			if !ok {
				failed = append(failed, ch.name)
			}
		}
		changed := Lockdown{RolePerms: saved.RolePerms, Channels: onlyChanged(saved.Channels, writes)}
		b.DB.UpdateSettings(uint64(g), func(s *GuildSettings) { s.Lockdown = &changed })
	} else {
		perms := parsePerm(state.RolePerms)
		left := map[string]SavedChannel{} // what couldn't be restored
		if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &perms}, rest.WithReason("Lockdown lifted")); err != nil {
			failed = append(failed, "@everyone role")
		}
		for cid, sc := range state.Channels {
			id, err := snowflake.Parse(cid)
			if err != nil {
				continue
			}
			ok := b.restoreOverwrite(id, everyone, false, sc.Everyone) == nil
			for uid, ow := range sc.Members {
				if u, err := snowflake.Parse(uid); err == nil {
					ok = b.restoreOverwrite(id, u, true, ow) == nil && ok
				}
			}
			if !ok {
				failed = append(failed, "<#"+cid+">")
				left[cid] = sc
			}
		}
		// keep what's left, so "off" can be run again instead of losing the old permissions
		var remaining *Lockdown
		if len(failed) > 0 {
			remaining = &Lockdown{RolePerms: state.RolePerms, Channels: left}
		}
		b.DB.UpdateSettings(uint64(g), func(s *GuildSettings) { s.Lockdown = remaining })
	}

	e := b.Embed("🔒 **The server is now on lockdown.** Only the owner and admins can type.").WithColor(0xff3b30)
	if !on {
		e = b.Embed("🔓 **The server is no longer on lockdown.**").WithColor(0x34c759)
		if len(failed) > 0 {
			e = b.Embed("⚠️ **Lockdown is only partly lifted.** Check my permissions (and that my role is high enough), then run `/lockdown off` again.").WithColor(0xff9500)
		}
	}
	if len(failed) > 0 {
		e = e.AddField("Couldn't update", strings.Join(failed[:min(len(failed), 20)], ", "), false)
	}
	c.Send(reply{embeds: []discord.Embed{e}})
}

// target: the member to moderate (not the owner, not the bot).
func (c *SCtx) target() (discord.User, bool) {
	b := c.b
	u, _ := c.OptUser("user")
	switch {
	case b.IsOwner(u.ID):
		c.Fail("You can't use that on the bot owner.")
	case u.ID == b.Client.ID():
		c.Fail("I can't do that to myself.")
	default:
		if _, err := b.Client.Rest.GetMember(c.guild, u.ID); err != nil {
			c.Fail("That user isn't in this server.")
			return u, false
		}
		return u, true
	}
	return u, false
}

func (c *SCtx) reason() string {
	if r := strings.TrimSpace(c.OptStr("reason")); r != "" {
		return r
	}
	return "No reason given"
}

func (c *SCtx) mod() {
	b, g := c.b, c.guild
	switch s := c.Sub(); s {
	case "kick", "ban":
		u, ok := c.target()
		if !ok {
			return
		}
		r := c.reason()
		var err error
		if s == "kick" {
			err = b.Client.Rest.RemoveMember(g, u.ID, rest.WithReason(r))
		} else {
			err = b.Client.Rest.AddBan(g, u.ID, 0, rest.WithReason(r))
		}
		switch {
		case err != nil:
			c.Fail(noPerm)
		case s == "kick":
			c.OK(fmt.Sprintf("👢 Kicked **%s**. Reason: %s", Tag(u), r))
		default:
			c.OK(fmt.Sprintf("🔨 Banned **%s**. Reason: %s", Tag(u), r))
		}

	case "unban":
		id := ParseID(c.OptStr("user_id"))
		if id == 0 {
			c.Fail("That isn't a user id. (Right-click the user → Copy User ID, with Developer Mode on.)")
		} else if err := b.Client.Rest.DeleteBan(g, id); err != nil {
			c.Fail("That user isn't banned.")
		} else {
			c.OK(fmt.Sprintf("Unbanned <@%d>.", id))
		}

	case "timeout":
		u, ok := c.target()
		if !ok {
			return
		}
		mins, _ := c.OptInt("minutes")
		until := time.Now().Add(time.Duration(mins) * time.Minute)
		if _, err := b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewPtr(until)}, rest.WithReason(c.reason())); err != nil {
			c.Fail(noPerm)
		} else {
			c.OK(fmt.Sprintf("🔇 Timed out **%s** for %d minute(s).", Tag(u), mins))
		}

	case "untimeout":
		u, ok := c.target()
		if !ok {
			return
		}
		if _, err := b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewNilPtr[time.Time]()}); err != nil {
			c.Fail(noPerm)
		} else {
			c.OK(fmt.Sprintf("🔊 Removed timeout from **%s**.", Tag(u)))
		}

	case "purge":
		n, _ := c.OptInt("amount")
		c.Defer(true)
		msgs, err := b.Client.Rest.GetMessages(c.channel, 0, 0, 0, n)
		if err != nil {
			c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(errors.New(noPerm))}})
			return
		}
		cutoff := time.Now().Add(-14*24*time.Hour + time.Minute) // Discord can't bulk delete older ones
		var ids []snowflake.ID
		for _, m := range msgs {
			if m.ID.Time().After(cutoff) {
				ids = append(ids, m.ID)
			}
		}
		switch len(ids) {
		case 0:
		case 1:
			err = b.Client.Rest.DeleteMessage(c.channel, ids[0])
		default:
			err = b.Client.Rest.BulkDeleteMessages(c.channel, ids)
		}
		if err != nil {
			c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(errors.New(noPerm))}})
			return
		}
		note := ""
		if len(ids) < len(msgs) {
			note = fmt.Sprintf(" (%d were older than 14 days, which Discord doesn't allow)", len(msgs)-len(ids))
		}
		c.OK(fmt.Sprintf("🧹 Deleted %d message(s)%s.", len(ids), note))

	case "slowmode":
		secs, _ := c.OptInt("seconds")
		ch := c.OptChannel("channel")
		if _, err := b.Client.Rest.UpdateChannel(ch, discord.GuildTextChannelUpdate{RateLimitPerUser: &secs}); err != nil {
			c.Fail(noPerm)
		} else if secs > 0 {
			c.OK(fmt.Sprintf("Slowmode in <#%d> set to %ds.", ch, secs))
		} else {
			c.OK(fmt.Sprintf("Slowmode off in <#%d>.", ch))
		}

	case "lock", "unlock":
		ch := c.OptChannel("channel")
		gc, ok := b.Client.Caches.Channel(ch)
		if !ok { // without its current permissions we'd overwrite them
			c.Fail("I can only lock channels, not threads. Pick one with the `channel` option.")
			return
		}
		cur, _ := gc.PermissionOverwrites().Role(g)
		allow, deny := cur.Allow.Remove(discord.PermissionSendMessages), cur.Deny.Remove(discord.PermissionSendMessages)
		if s == "lock" {
			deny = deny.Add(discord.PermissionSendMessages)
		}
		var err error
		if allow == 0 && deny == 0 {
			err = b.Client.Rest.DeletePermissionOverwrite(ch, g)
		} else {
			err = b.setOverwrite(ch, g, false, allow, deny)
		}
		switch {
		case err != nil:
			c.Fail(noPerm)
		case s == "lock":
			c.OK(fmt.Sprintf("🔒 Locked <#%d>.", ch))
		default:
			c.OK(fmt.Sprintf("🔓 Unlocked <#%d>.", ch))
		}

	case "say":
		ch := c.OptChannel("channel")
		if _, err := b.Client.Rest.CreateMessage(ch, discord.NewMessageCreate().WithContent(c.OptStr("message"))); err != nil {
			c.Fail("I can't send messages there.")
		} else {
			c.Send(reply{content: fmt.Sprintf("Sent in <#%d>.", ch), ephemeral: true})
		}
	}
}

func (c *SCtx) filter() {
	b, g := c.b, c.guild
	switch s := c.Sub(); s {
	case "warnings":
		u, _ := c.OptUser("user")
		c.Send(reply{embeds: []discord.Embed{b.Embed(fmt.Sprintf("**%s** has %d swear warning(s).", Tag(u), b.DB.Warnings(uint64(g), uint64(u.ID))))}, ephemeral: true})
	case "clearwarnings":
		u, _ := c.OptUser("user")
		b.DB.SetWarnings(uint64(g), uint64(u.ID), 0)
		c.OK(fmt.Sprintf("Cleared the swear warnings of **%s**.", Tag(u)))
	case "block", "allow":
		word := NormalizeToken(c.OptStr("word"))
		if word == "" {
			c.Fail("That word has no letters in it.")
			return
		}
		block := s == "block"
		b.DB.UpdateSettings(uint64(g), func(st *GuildSettings) {
			add, remove := &st.FilterAllow, &st.FilterBlock
			if block {
				add, remove = &st.FilterBlock, &st.FilterAllow
			}
			has := false
			for _, w := range *add {
				has = has || w == word
			}
			if !has {
				*add = append(*add, word)
			}
			kept := (*remove)[:0]
			for _, w := range *remove {
				if w != word {
					kept = append(kept, w)
				}
			}
			*remove = kept
		})
		if block {
			// only you see this, so the word isn't posted in chat
			c.Send(reply{embeds: []discord.Embed{b.Embed(fmt.Sprintf("`%s` is now blocked by the filter.", word))}, ephemeral: true})
		} else {
			c.Send(reply{embeds: []discord.Embed{b.Embed(fmt.Sprintf("`%s` is now allowed.", word))}, ephemeral: true})
		}
	}
}
