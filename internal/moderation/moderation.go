// Package moderation has the owner's tools: /mod and /lockdown.
package moderation

// Owner-only admin commands (HandleSlash already checked the owner).

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

// Moderation is the owner's tools: /mod and /lockdown.
type Moderation struct {
	*core.Bot
	lockdownMu sync.Mutex
}

func New(b *core.Bot) *Moderation { return &Moderation{Bot: b} }

func (b *Moderation) Feature() core.Feature {
	who := core.OptUser("user", "Who", true)
	return core.Feature{
		Name: "moderation",
		Commands: []core.Command{
			core.OwnerCmd("lockdown", "Stop everyone except the owner and admins from typing anywhere", b.lockdown,
				discord.ApplicationCommandOptionString{Name: "state", Description: "Turn lockdown on or off", Required: true,
					Choices: []discord.ApplicationCommandOptionChoiceString{{Name: "on", Value: "on"}, {Name: "off", Value: "off"}}}),
			core.OwnerCmd("mod", "Moderation tools", b.mod,
				core.Sub("kick", "Kick a member", who, core.OptStr("reason", "Why", false)),
				core.Sub("ban", "Ban a member", who, core.OptStr("reason", "Why", false)),
				core.Sub("unban", "Unban someone", core.OptStr("user_id", "Their user id", true)),
				core.Sub("timeout", "Time out a member", who, core.OptInt("minutes", "How long (max 40320 = 28 days)", true, 1, 40320), core.OptStr("reason", "Why", false)),
				core.Sub("untimeout", "Remove a timeout", who),
				core.Sub("purge", "Delete recent messages in this channel", core.OptInt("amount", "How many (1-100)", true, 1, 100)),
				core.Sub("slowmode", "Set slowmode (0 = off)", core.OptInt("seconds", "0 to 21600", true, 0, 21600), core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("lock", "Stop everyone from typing in a channel", core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("unlock", "Let everyone type in a channel again", core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("say", "Make the bot say something", core.OptStr("message", "What to say", true), core.OptChannel("channel", "Where (default: this channel)")),
			),
		},
		Help: map[string][]string{
			core.HelpOwner: {
				"`/lockdown on|off` — stop everyone typing anywhere",
				"`/mod kick` `ban` `unban` `timeout` `untimeout` `purge` `slowmode` `lock` `unlock` `say`",
			},
		},
	}
}

var lockPerms = discord.PermissionSendMessages | discord.PermissionSendMessagesInThreads

const noPerm = "I can't do that (I'm missing a permission, or their role is higher than mine)."

func permStr(p discord.Permissions) string { return strconv.FormatUint(uint64(p), 10) }
func parsePerm(s string) discord.Permissions {
	n, _ := strconv.ParseUint(s, 10, 64)
	return discord.Permissions(n)
}

// setOverwrite writes an exact allow/deny overwrite (role or member).
func (b *Moderation) setOverwrite(channel, id snowflake.ID, member bool, allow, deny discord.Permissions) error {
	if member {
		return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.MemberPermissionOverwriteUpdate{Allow: &allow, Deny: &deny})
	}
	return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.RolePermissionOverwriteUpdate{Allow: &allow, Deny: &deny})
}

func (b *Moderation) restoreOverwrite(channel, id snowflake.ID, member bool, saved *storage.SavedOverwrite) error {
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
func onlyChanged(channels map[string]storage.SavedChannel, writes map[string]int) map[string]storage.SavedChannel {
	kept := map[string]storage.SavedChannel{}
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
func (b *Moderation) lockableChannels(guild snowflake.ID) []lockable {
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

func (b *Moderation) lockdown(c *core.Ctx) {
	on := c.Data.String("state") == "on"
	if err := b.canLockdown(c.Guild, on); err != nil {
		c.Fail(err.Error())
		return
	}
	c.Defer(false) // touches every channel, can take a few seconds
	failed, err := b.SetLockdown(c.Guild, c.User.ID, on)
	if err != nil {
		c.Fail(err.Error())
		return
	}
	e := b.Embed("🔒 **The server is now on lockdown.** Only the owner and admins can type.").WithColor(0xff3b30)
	if !on {
		e = b.Embed("🔓 **The server is no longer on lockdown.**").WithColor(0x34c759)
		if len(failed) > 0 {
			e = b.Embed("⚠️ " + PartlyLifted).WithColor(0xff9500)
		}
	}
	if len(failed) > 0 {
		e = e.AddField("Couldn't update", strings.Join(failed[:min(len(failed), 20)], ", "), false)
	}
	c.Send(core.Reply{Embeds: []discord.Embed{e}})
}

const PartlyLifted = "**Lockdown is only partly lifted.** Check my permissions (and that my role is high enough), then turn it off again."

func (b *Moderation) canLockdown(g snowflake.ID, on bool) error {
	mine := b.GuildPerms(g, b.Client.ID())
	state := b.DB.Settings(uint64(g)).Lockdown
	switch {
	case !mine.Has(discord.PermissionManageRoles) || !mine.Has(discord.PermissionManageChannels):
		return errors.New("I need the **Manage Roles** and **Manage Channels** permissions for lockdown.")
	case on && state != nil:
		return errors.New("The server is already on lockdown.")
	case !on && state == nil:
		return errors.New("The server isn't on lockdown.")
	}
	return nil
}

// SetLockdown turns lockdown on or off. actor (0 = nobody) keeps being able to
// type. Returns what couldn't be changed.
func (b *Moderation) SetLockdown(g, actor snowflake.ID, on bool) ([]string, error) {
	b.lockdownMu.Lock()
	defer b.lockdownMu.Unlock()
	if err := b.canLockdown(g, on); err != nil {
		return nil, err
	}
	if on {
		return b.startLockdown(g, actor)
	}
	return b.liftLockdown(g), nil
}

func (b *Moderation) startLockdown(g, actor snowflake.ID) (failed []string, err error) {
	everyone := g // the @everyone role has the server's id
	// the owner and the bot keep talking during lockdown (admins already can)
	var exempt []snowflake.ID
	for _, u := range []snowflake.ID{actor, b.Client.ID()} {
		if u != 0 && !b.GuildPerms(g, u).Has(discord.PermissionAdministrator) {
			exempt = append(exempt, u)
		}
	}
	role, ok := b.Client.Caches.Role(g, everyone)
	if !ok { // without the current permissions, "off" couldn't restore them
		return nil, errors.New("I haven't finished loading this server yet, try again in a moment")
	}
	save := func(l storage.Lockdown) {
		b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) { s.Lockdown = &l })
	}
	before := storage.Lockdown{RolePerms: permStr(role.Permissions), Channels: map[string]storage.SavedChannel{}}
	channels := b.lockableChannels(g)
	for _, ch := range channels {
		sc := storage.SavedChannel{Members: map[string]*storage.SavedOverwrite{}}
		if cur, ok := ch.ows.Role(everyone); ok {
			sc.Everyone = &storage.SavedOverwrite{Allow: permStr(cur.Allow), Deny: permStr(cur.Deny), Type: 0}
		}
		for _, u := range exempt {
			sc.Members[u.String()] = nil
			if mo, ok := ch.ows.Member(u); ok {
				sc.Members[u.String()] = &storage.SavedOverwrite{Allow: permStr(mo.Allow), Deny: permStr(mo.Deny), Type: 1}
			}
		}
		before.Channels[ch.id.String()] = sc
	}
	save(before) // everything first, so "off" can always restore even if something fails halfway

	newPerms := role.Permissions.Remove(lockPerms)
	if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &newPerms}, rest.WithReason("Server lockdown")); err != nil {
		b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) { s.Lockdown = nil })
		return nil, fmt.Errorf("couldn't change the @everyone role: %v", err)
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
	save(storage.Lockdown{RolePerms: before.RolePerms, Channels: onlyChanged(before.Channels, writes)})
	return failed, nil
}

func (b *Moderation) liftLockdown(g snowflake.ID) (failed []string) {
	everyone := g
	state := b.DB.Settings(uint64(g)).Lockdown
	perms := parsePerm(state.RolePerms)
	if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &perms}, rest.WithReason("Lockdown lifted")); err != nil {
		failed = append(failed, "@everyone role")
	}
	left := map[string]storage.SavedChannel{} // what couldn't be restored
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
	var remaining *storage.Lockdown
	if len(failed) > 0 {
		remaining = &storage.Lockdown{RolePerms: state.RolePerms, Channels: left}
	}
	b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) { s.Lockdown = remaining })
	return failed
}

// target: the member to moderate (not the owner, not the bot).
func (b *Moderation) target(g, id snowflake.ID) (discord.User, error) {
	switch {
	case b.IsOwner(id):
		return discord.User{}, errors.New("You can't use that on the bot owner.")
	case id == b.Client.ID():
		return discord.User{}, errors.New("I can't do that to myself.")
	}
	m, err := b.Client.Rest.GetMember(g, id)
	if err != nil {
		return discord.User{}, errors.New("That user isn't in this server.")
	}
	return m.User, nil
}

func (b *Moderation) mod(c *core.Ctx) {
	r := ModRequest{Action: c.Sub(), User: c.Data.User("user").ID, Reason: c.Data.String("reason"), Channel: c.Channel, Message: c.Data.String("message"),
		Minutes: c.Data.Int("minutes"), Amount: c.Data.Int("amount"), Seconds: c.Data.Int("seconds")}
	switch r.Action {
	case "unban":
		if r.User = core.ParseID(c.Data.String("user_id")); r.User == 0 {
			c.Fail("That isn't a user id. (Right-click the user → Copy User ID, with Developer Mode on.)")
			return
		}
	case "slowmode", "lock", "unlock", "say":
		r.Channel = c.OptChannel("channel")
	}
	c.Defer(true) // Discord can take a while. Private: what goes wrong is nobody else's business
	text, err := b.Mod(c.Guild, r)
	switch {
	case err != nil || r.Action == "purge":
		c.Result(text, err)
	case r.Action == "say":
		c.Send(core.Reply{Content: text})
	default:
		c.Public(text)
	}
}

// ModRequest is one moderation action, from /mod or the dashboard.
type ModRequest struct {
	Action                   string // the /mod subcommand
	User, Channel            snowflake.ID
	Reason, Message          string
	Minutes, Amount, Seconds int
}

// Mod does a moderation action and returns what to tell the user.
func (b *Moderation) Mod(g snowflake.ID, r ModRequest) (string, error) {
	reason := strings.TrimSpace(r.Reason)
	if reason == "" {
		reason = "No reason given"
	}
	reason = core.Truncate(reason, 400)
	ch := r.Channel
	switch r.Action {
	case "kick", "ban", "timeout", "untimeout":
		u, err := b.target(g, r.User)
		if err != nil {
			return "", err
		}
		var text string
		switch r.Action {
		case "kick":
			err = b.Client.Rest.RemoveMember(g, u.ID, rest.WithReason(reason))
			text = fmt.Sprintf("👢 Kicked **%s**. Reason: %s", core.Tag(u), reason)
		case "ban":
			err = b.Client.Rest.AddBan(g, u.ID, 0, rest.WithReason(reason))
			text = fmt.Sprintf("🔨 Banned **%s**. Reason: %s", core.Tag(u), reason)
		case "timeout":
			until := time.Now().Add(time.Duration(r.Minutes) * time.Minute)
			_, err = b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewPtr(until)}, rest.WithReason(reason))
			text = fmt.Sprintf("🔇 Timed out **%s** for %d minute(s).", core.Tag(u), r.Minutes)
		case "untimeout":
			_, err = b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewNilPtr[time.Time]()})
			text = fmt.Sprintf("🔊 Removed timeout from **%s**.", core.Tag(u))
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		return text, nil

	case "unban":
		if err := b.Client.Rest.DeleteBan(g, r.User); err != nil {
			if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownBan) {
				return "", errors.New("That user isn't banned.")
			}
			return "", errors.New(noPerm)
		}
		return fmt.Sprintf("Unbanned <@%d>.", r.User), nil

	case "purge":
		msgs, err := b.Client.Rest.GetMessages(ch, 0, 0, 0, r.Amount)
		if err != nil {
			return "", errors.New(noPerm)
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
			err = b.Client.Rest.DeleteMessage(ch, ids[0])
		default:
			err = b.Client.Rest.BulkDeleteMessages(ch, ids)
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		note := ""
		if len(ids) < len(msgs) {
			note = fmt.Sprintf(" (%d were older than 14 days, which Discord doesn't allow)", len(msgs)-len(ids))
		}
		return fmt.Sprintf("🧹 Deleted %d message(s)%s.", len(ids), note), nil

	case "slowmode":
		if _, err := b.Client.Rest.UpdateChannel(ch, discord.GuildTextChannelUpdate{RateLimitPerUser: &r.Seconds}); err != nil {
			return "", errors.New(noPerm)
		}
		if r.Seconds > 0 {
			return fmt.Sprintf("Slowmode in <#%d> set to %ds.", ch, r.Seconds), nil
		}
		return fmt.Sprintf("Slowmode off in <#%d>.", ch), nil

	case "lock", "unlock":
		gc, ok := b.Client.Caches.Channel(ch)
		if !ok { // without its current permissions we'd overwrite them
			return "", errors.New("I can only lock channels, not threads. Pick one with the `channel` option.")
		}
		cur, _ := gc.PermissionOverwrites().Role(g)
		allow, deny := cur.Allow.Remove(discord.PermissionSendMessages), cur.Deny.Remove(discord.PermissionSendMessages)
		if r.Action == "lock" {
			deny = deny.Add(discord.PermissionSendMessages)
		}
		var err error
		if allow == 0 && deny == 0 {
			if err = b.Client.Rest.DeletePermissionOverwrite(ch, g); alreadyGone(err) {
				err = nil
			}
		} else {
			err = b.setOverwrite(ch, g, false, allow, deny)
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		if r.Action == "lock" {
			return fmt.Sprintf("🔒 Locked <#%d>.", ch), nil
		}
		return fmt.Sprintf("🔓 Unlocked <#%d>.", ch), nil

	case "say":
		if _, err := b.Client.Rest.CreateMessage(ch, discord.NewMessageCreate().WithContent(r.Message)); err != nil {
			return "", errors.New("I can't send messages there.")
		}
		return fmt.Sprintf("Sent in <#%d>.", ch), nil
	}
	return "", errors.New("unknown action")
}
