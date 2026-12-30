package moderation

// /mod lock and unlock. What a channel had before is remembered, so unlocking puts
// that back, and moderators can't open channels that are read-only on purpose.

import (
	"errors"
	"maps"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/storage"
)

const mayType = discord.PermissionSendMessages

// remember changes what's saved about a channel's lock (nil = nothing).
func (b *Moderation) remember(g, ch snowflake.ID, before *string) {
	b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) {
		locked := maps.Clone(s.Locked) // the old one may be in use
		if locked == nil {
			locked = map[snowflake.ID]string{}
		}
		if before == nil {
			delete(locked, ch)
		} else {
			locked[ch] = *before
		}
		s.Locked = locked
	})
}

// inLockdown: ending the lockdown puts this channel back as it was when it began, so
// what's remembered about its lock must stay the same until then.
func inLockdown(s storage.GuildSettings, ch snowflake.ID) bool {
	if s.Lockdown == nil {
		return false
	}
	_, ok := s.Lockdown.Channels[ch.String()]
	return ok
}

// setLock locks or unlocks a channel. readOnly: it's unlocked, but nobody could type
// there before it was locked either.
func (b *Moderation) setLock(g, ch snowflake.ID, r ModRequest) (readOnly bool, err error) {
	b.lockdownMu.Lock()
	defer b.lockdownMu.Unlock()
	gc, ok := b.Client.Caches.Channel(ch)
	if !ok { // without its current permissions we'd overwrite them
		return false, errors.New("I can only lock channels, not threads. Pick one with the `channel` option.")
	}
	settings := b.DB.Settings(uint64(g))
	before, locked := settings.Locked[ch]
	keep := inLockdown(settings, ch)
	cur, _ := gc.PermissionOverwrites().Role(g)
	allow, deny := cur.Allow.Remove(mayType), cur.Deny.Remove(mayType)

	if r.Action == "lock" {
		deny = deny.Add(mayType)
		if !keep && (!locked || !cur.Deny.Has(mayType)) {
			now := ""
			switch {
			case cur.Deny.Has(mayType):
				now = "deny"
			case cur.Allow.Has(mayType):
				now = "allow"
			}
			b.remember(g, ch, &now) // first, so a crash can't leave a lock only the owner can undo
			defer func() {
				if err != nil && locked {
					b.remember(g, ch, &before)
				} else if err != nil {
					b.remember(g, ch, nil)
				}
			}()
		}
	} else {
		if !locked && !r.By.Owner {
			return false, errors.New("That channel wasn't locked with `/mod lock`, so only the bot owner can unlock it.")
		}
		if keep && !r.By.Owner {
			return false, errors.New("The server is on lockdown. End that first, or ask the bot owner.")
		}
		switch before {
		case "allow":
			allow = allow.Add(mayType)
		case "deny":
			deny, readOnly = deny.Add(mayType), true
		}
	}

	if allow == 0 && deny == 0 {
		if err = b.Client.Rest.DeletePermissionOverwrite(ch, g, r.By.Why("")); alreadyGone(err) {
			err = nil
		}
	} else {
		err = b.setOverwrite(ch, g, false, allow, deny, r.By.Why(""))
	}
	if err != nil {
		return false, errors.New(noPerm)
	}
	if r.Action == "unlock" && locked && !keep {
		b.remember(g, ch, nil)
	}
	return readOnly, nil
}

// forgetLock: someone opened a locked channel in Discord itself. If it's made
// read-only there later, that isn't a lock moderators may undo.
func (b *Moderation) forgetLock(e *events.GuildChannelUpdate) {
	if _, locked := b.DB.Settings(uint64(e.GuildID)).Locked[e.ChannelID]; locked {
		b.forgetIfOpen(e.GuildID, e.Channel)
	}
}

// forgetLocks is the same for what happened while the bot was off.
func (b *Moderation) forgetLocks(e *events.GuildReady) {
	for id := range b.DB.Settings(uint64(e.GuildID)).Locked {
		if ch, ok := b.Client.Caches.Channel(id); ok {
			b.forgetIfOpen(e.GuildID, ch)
		}
	}
}

func (b *Moderation) forgetIfOpen(g snowflake.ID, ch discord.GuildChannel) {
	b.lockdownMu.Lock()
	defer b.lockdownMu.Unlock()
	if cur, _ := ch.PermissionOverwrites().Role(g); !cur.Deny.Has(mayType) && !inLockdown(b.DB.Settings(uint64(g)), ch.ID()) {
		b.remember(g, ch.ID(), nil)
	}
}
