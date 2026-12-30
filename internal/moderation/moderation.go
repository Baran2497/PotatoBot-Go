// Package moderation has the tools for moderators and the owner: /mod and /lockdown.
package moderation

// HandleSlash already checked who uses a command. Whom it's used on is checked
// here, with Target and Sees from core/staff.go.

import (
	"errors"
	"fmt"
	"slices"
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

// Moderation is /mod and /lockdown.
type Moderation struct {
	*core.Bot
	lockdownMu sync.Mutex
	warnMu     sync.Mutex
}

func New(b *core.Bot) *Moderation { return &Moderation{Bot: b} }

func (b *Moderation) Feature() core.Feature {
	who := core.OptUser("user", "Who", true)
	return core.Feature{
		Name: "moderation",
		Commands: []core.Command{
			core.ModCmd("lockdown", "Stop everyone except the owner and admins from typing anywhere", b.lockdown, []string{""},
				discord.ApplicationCommandOptionString{Name: "state", Description: "Turn lockdown on or off", Required: true,
					Choices: []discord.ApplicationCommandOptionChoiceString{{Name: "on", Value: "on"}, {Name: "off", Value: "off"}}}),
			core.ModCmd("mod", "Moderation tools", b.mod,
				[]string{"kick", "ban", "unban", "timeout", "untimeout", "purge", "slowmode", "lock", "unlock", "warn", "history", "unwarn"},
				core.Sub("kick", "Kick a member", who, core.OptStr("reason", "Why", false)),
				core.Sub("ban", "Ban a member", who, core.OptStr("reason", "Why", false)),
				core.Sub("unban", "Unban someone", core.OptStr("user_id", "Their user id", true)),
				core.Sub("timeout", "Time out a member", who, core.OptInt("minutes", "How long (max 40320 = 28 days)", true, 1, 40320), core.OptStr("reason", "Why", false)),
				core.Sub("untimeout", "Remove a timeout", who),
				core.Sub("purge", "Delete recent messages in this channel", core.OptInt("amount", "How many (1-100)", true, 1, 100)),
				core.Sub("slowmode", "Set slowmode (0 = off)", core.OptInt("seconds", "0 to 21600", true, 0, 21600), core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("lock", "Stop everyone from typing in a channel", core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("unlock", "Let everyone type in a channel again", core.OptChannel("channel", "Which channel (default: this one)")),
				core.Sub("warn", "Warn a member. It's saved, but doesn't punish them", who, core.OptStr("reason", "Why", true)),
				core.Sub("history", "Show someone's warnings", who),
				core.Sub("unwarn", "Remove a warning", who, core.OptInt("number", "Its number in /mod history", true, 1, 0)),
				core.Sub("say", "Make the bot say something"+core.OwnerTag, core.OptStr("message", "What to say", true), core.OptChannel("channel", "Where (default: this channel)")),
			),
		},
		Help: map[string][]string{
			core.HelpMods: {
				"`/lockdown on|off` — stop everyone typing anywhere",
				"`/mod kick` `ban` `unban` `timeout` `untimeout` `purge` `slowmode` `lock` `unlock`",
				"`/mod warn` `history` `unwarn` — warnings you give people",
			},
			core.HelpOwner: {
				"`/mod say` — write as the bot",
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
func (b *Moderation) setOverwrite(channel, id snowflake.ID, member bool, allow, deny discord.Permissions, why rest.RequestOpt) error {
	if member {
		return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.MemberPermissionOverwriteUpdate{Allow: &allow, Deny: &deny}, why)
	}
	return b.Client.Rest.UpdatePermissionOverwrite(channel, id, discord.RolePermissionOverwriteUpdate{Allow: &allow, Deny: &deny}, why)
}

func (b *Moderation) restoreOverwrite(channel, id snowflake.ID, member bool, saved *storage.SavedOverwrite, why rest.RequestOpt) error {
	var err error
	if saved == nil {
		err = b.Client.Rest.DeletePermissionOverwrite(channel, id, why)
	} else {
		err = b.setOverwrite(channel, id, member, parsePerm(saved.Allow), parsePerm(saved.Deny), why)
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

// text-like channels (text, news, forum, voice/stage chat)
func (b *Moderation) lockableChannels(guild snowflake.ID) []discord.GuildChannel {
	var out []discord.GuildChannel
	for ch := range b.Client.Caches.ChannelsForGuild(guild) {
		switch ch.Type() {
		case discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildForum,
			discord.ChannelTypeGuildVoice, discord.ChannelTypeGuildStageVoice:
			out = append(out, ch)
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
	failed, err := b.SetLockdown(c.Guild, c.By, on)
	if err != nil {
		c.Fail(err.Error())
		return
	}
	e := b.Embed("🔒 **The server is now on lockdown.** Only the owner, admins and whoever started it can type.").WithColor(0xff3b30)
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

// SetLockdown turns lockdown on or off. The bot's owner and whoever starts it keep
// being able to type. Returns what couldn't be changed.
func (b *Moderation) SetLockdown(g snowflake.ID, by core.Actor, on bool) (failed []string, err error) {
	b.lockdownMu.Lock()
	defer b.lockdownMu.Unlock()
	if err := b.canLockdown(g, on); err != nil {
		return nil, err
	}
	what := "🔒 Lockdown started"
	if on {
		if failed, err = b.startLockdown(g, by); err != nil {
			return nil, err
		}
	} else if failed = b.liftLockdown(g, by); len(failed) > 0 {
		what = "⚠️ Lockdown partly lifted"
	} else {
		what = "🔓 Lockdown lifted"
	}
	b.LogAction(g, core.LogEntry{What: what, By: by})
	return failed, nil
}

func (b *Moderation) startLockdown(g snowflake.ID, by core.Actor) (failed []string, err error) {
	everyone := g // the @everyone role has the server's id
	inServer := func(u snowflake.ID) bool {
		if _, ok := b.Client.Caches.Member(g, u); ok {
			return true
		}
		_, err := b.Client.Rest.GetMember(g, u) // not everyone is known right after the start
		return err == nil
	}
	// they and the bot keep talking during lockdown (admins already can)
	var exempt []snowflake.ID
	for _, u := range []snowflake.ID{by.User.ID, snowflake.ID(b.Cfg.Owner()), b.Client.ID()} {
		if u != 0 && !slices.Contains(exempt, u) && inServer(u) && !b.GuildPerms(g, u).Has(discord.PermissionAdministrator) {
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
	// a moderator keeps typing where they can now, but doesn't get into read-only channels
	keeps := func(u snowflake.ID, ch discord.GuildChannel) bool {
		return by.Owner || u != by.User.ID || b.Client.Caches.MemberPermissionsInChannel(ch, by.Member).Has(discord.PermissionSendMessages)
	}
	before := storage.Lockdown{RolePerms: permStr(role.Permissions), Channels: map[string]storage.SavedChannel{}}
	channels := b.lockableChannels(g)
	for _, ch := range channels {
		sc := storage.SavedChannel{Members: map[string]*storage.SavedOverwrite{}}
		if cur, ok := ch.PermissionOverwrites().Role(everyone); ok {
			sc.Everyone = &storage.SavedOverwrite{Allow: permStr(cur.Allow), Deny: permStr(cur.Deny), Type: 0}
		}
		for _, u := range exempt {
			if !keeps(u, ch) {
				continue
			}
			sc.Members[u.String()] = nil
			if mo, ok := ch.PermissionOverwrites().Member(u); ok {
				sc.Members[u.String()] = &storage.SavedOverwrite{Allow: permStr(mo.Allow), Deny: permStr(mo.Deny), Type: 1}
			}
		}
		before.Channels[ch.ID().String()] = sc
	}
	save(before) // everything first, so "off" can always restore even if something fails halfway

	newPerms := role.Permissions.Remove(lockPerms)
	if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &newPerms}, by.Why("Server lockdown")); err != nil {
		b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) { s.Lockdown = nil })
		return nil, fmt.Errorf("couldn't change the @everyone role: %v", err)
	}
	writes := map[string]int{} // successful changes per channel
	for _, ch := range channels {
		cur, _ := ch.PermissionOverwrites().Role(everyone)
		ok := true
		set := func(id snowflake.ID, member bool, allow, deny discord.Permissions) {
			if b.setOverwrite(ch.ID(), id, member, allow, deny, by.Why("Server lockdown")) == nil {
				writes[ch.ID().String()]++
			} else {
				ok = false
			}
		}
		for _, u := range exempt {
			if !keeps(u, ch) {
				continue
			}
			mo, _ := ch.PermissionOverwrites().Member(u)
			set(u, true, mo.Allow.Add(discord.PermissionSendMessages), mo.Deny.Remove(discord.PermissionSendMessages))
		}
		set(everyone, false, cur.Allow.Remove(lockPerms), cur.Deny.Add(lockPerms))
		if !ok {
			failed = append(failed, ch.Name())
		}
	}
	save(storage.Lockdown{RolePerms: before.RolePerms, Channels: onlyChanged(before.Channels, writes)})
	return failed, nil
}

func (b *Moderation) liftLockdown(g snowflake.ID, by core.Actor) (failed []string) {
	everyone, why := g, by.Why("Lockdown lifted")
	state := b.DB.Settings(uint64(g)).Lockdown
	perms := parsePerm(state.RolePerms)
	if _, err := b.Client.Rest.UpdateRole(g, everyone, discord.RoleUpdate{Permissions: &perms}, why); err != nil {
		failed = append(failed, "@everyone role")
	}
	left := map[string]storage.SavedChannel{} // what couldn't be restored
	for cid, sc := range state.Channels {
		id, err := snowflake.Parse(cid)
		if err != nil {
			continue
		}
		ok := b.restoreOverwrite(id, everyone, false, sc.Everyone, why) == nil
		for uid, ow := range sc.Members {
			if u, err := snowflake.Parse(uid); err == nil {
				ok = b.restoreOverwrite(id, u, true, ow, why) == nil && ok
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

func (b *Moderation) mod(c *core.Ctx) {
	r := ModRequest{By: c.By, Action: c.Sub(), User: c.Data.User("user").ID, Reason: c.Data.String("reason"), Message: c.Data.String("message"),
		Minutes: c.Data.Int("minutes"), Amount: c.Data.Int("amount"), Seconds: c.Data.Int("seconds")}
	switch r.Action {
	case "history":
		b.history(c)
		return
	case "unwarn":
		r.Amount = c.Data.Int("number")
	case "unban":
		if r.User = core.ParseID(c.Data.String("user_id")); r.User == 0 {
			c.Fail("That isn't a user id. (Right-click the user → Copy User ID, with Developer Mode on.)")
			return
		}
	case "purge", "slowmode", "lock", "unlock", "say":
		if r.Channel = c.OptChannel("channel"); !c.Sees("channel") {
			c.Fail("You can't see that channel.")
			return
		}
		if !c.By.Owner && r.Channel == b.DB.Settings(uint64(c.Guild)).LogChannel { // or they could empty or silence the log
			c.Fail("Only the bot owner can do that in the log channel.")
			return
		}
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
	By                       core.Actor
	Action                   string // the /mod subcommand
	User, Channel            snowflake.ID
	Reason, Message          string
	Minutes, Amount, Seconds int
}

// Mod does a moderation action, logs it, and returns what to tell the user.
func (b *Moderation) Mod(g snowflake.ID, r ModRequest) (string, error) {
	reason := strings.TrimSpace(r.Reason)
	if reason == "" {
		reason = "No reason given"
	}
	reason = core.Truncate(reason, 400)
	ch := r.Channel
	entry := core.LogEntry{By: r.By, Channel: ch}
	done := func(what, text string) (string, error) {
		entry.What = what
		b.LogAction(g, entry)
		return text, nil
	}
	switch r.Action {
	case "kick", "ban", "timeout", "untimeout":
		u, err := b.Target(g, r.By, r.User)
		if err != nil {
			return "", err
		}
		entry.User, entry.Reason = u, reason
		if !r.By.Owner { // everyone sees the answer: a moderator can't put links in the bot's mouth
			reason = core.Clean(reason, 400)
		}
		var what, text string
		switch r.Action {
		case "kick":
			err = b.Client.Rest.RemoveMember(g, u.ID, r.By.Why(entry.Reason))
			what = "👢 Kicked"
			text = fmt.Sprintf("👢 Kicked **%s**. Reason: %s", core.Tag(u), reason)
		case "ban":
			err = b.Client.Rest.AddBan(g, u.ID, 0, r.By.Why(entry.Reason))
			what = "🔨 Banned"
			text = fmt.Sprintf("🔨 Banned **%s**. Reason: %s", core.Tag(u), reason)
		case "timeout":
			until := time.Now().Add(time.Duration(r.Minutes) * time.Minute)
			_, err = b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewPtr(until)}, r.By.Why(entry.Reason))
			what = fmt.Sprintf("🔇 Timed out for %d minute(s)", r.Minutes)
			text = fmt.Sprintf("🔇 Timed out **%s** for %d minute(s).", core.Tag(u), r.Minutes)
		case "untimeout":
			_, err = b.Client.Rest.UpdateMember(g, u.ID, discord.MemberUpdate{CommunicationDisabledUntil: omit.NewNilPtr[time.Time]()}, r.By.Why(""))
			what, entry.Reason = "🔊 Timeout removed", "" // it can't be given one
			text = fmt.Sprintf("🔊 Removed timeout from **%s**.", core.Tag(u))
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		return done(what, text)

	case "warn", "unwarn":
		u, err := b.Target(g, r.By, r.User)
		if err != nil {
			return "", err
		}
		entry.User = u
		if r.Action == "unwarn" {
			w, err := b.unwarn(g, u.ID, r.Amount)
			if err != nil {
				return "", err
			}
			entry.Reason = w.Reason
			return done(fmt.Sprintf("🧽 Warning #%d removed", w.Number), fmt.Sprintf("🧽 Removed warning #%d of **%s**.", w.Number, core.Tag(u)))
		}
		if strings.TrimSpace(r.Reason) == "" {
			return "", errors.New("Say why.")
		}
		number, err := b.warn(g, u.ID, r.By.User.ID, reason)
		if err != nil {
			return "", err
		}
		entry.Reason = reason
		if !r.By.Owner { // like above
			reason = core.Clean(reason, 400)
		}
		return done(fmt.Sprintf("⚠️ Warned (#%d)", number), fmt.Sprintf("⚠️ Warned **%s** (warning #%d). Reason: %s", core.Tag(u), number, reason))

	case "unban":
		if err := b.Client.Rest.DeleteBan(g, r.User, r.By.Why("")); err != nil {
			if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownBan) {
				return "", errors.New("That user isn't banned.")
			}
			return "", errors.New(noPerm)
		}
		entry.User.ID = r.User
		return done("🕊️ Unbanned", fmt.Sprintf("Unbanned <@%d>.", r.User))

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
			err = b.Client.Rest.DeleteMessage(ch, ids[0], r.By.Why(""))
		default:
			err = b.Client.Rest.BulkDeleteMessages(ch, ids, r.By.Why(""))
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		note := ""
		if len(ids) < len(msgs) {
			note = fmt.Sprintf(" (%d were older than 14 days, which Discord doesn't allow)", len(msgs)-len(ids))
		}
		return done(fmt.Sprintf("🧹 Deleted %d message(s)", len(ids)), fmt.Sprintf("🧹 Deleted %d message(s)%s.", len(ids), note))

	case "slowmode":
		if _, err := b.Client.Rest.UpdateChannel(ch, discord.GuildTextChannelUpdate{RateLimitPerUser: &r.Seconds}, r.By.Why("")); err != nil {
			return "", errors.New(noPerm)
		}
		if r.Seconds > 0 {
			return done(fmt.Sprintf("🐢 Slowmode set to %d second(s)", r.Seconds), fmt.Sprintf("Slowmode in <#%d> set to %ds.", ch, r.Seconds))
		}
		return done("🐢 Slowmode off", fmt.Sprintf("Slowmode off in <#%d>.", ch))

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
			if err = b.Client.Rest.DeletePermissionOverwrite(ch, g, r.By.Why("")); alreadyGone(err) {
				err = nil
			}
		} else {
			err = b.setOverwrite(ch, g, false, allow, deny, r.By.Why(""))
		}
		if err != nil {
			return "", errors.New(noPerm)
		}
		if r.Action == "lock" {
			return done("🔒 Channel locked", fmt.Sprintf("🔒 Locked <#%d>.", ch))
		}
		return done("🔓 Channel unlocked", fmt.Sprintf("🔓 Unlocked <#%d>.", ch))

	case "say":
		if _, err := b.Client.Rest.CreateMessage(ch, discord.NewMessageCreate().WithContent(r.Message)); err != nil {
			return "", errors.New("I can't send messages there.")
		}
		return done("💬 Wrote as the bot", fmt.Sprintf("Sent in <#%d>.", ch))
	}
	return "", errors.New("unknown action")
}
