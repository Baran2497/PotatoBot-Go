package moderation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
)

// server is a bot whose changes to @everyone in the channels "really" happen.
type server struct {
	*testing.T
	b     *core.Bot
	calls func() []string
}

func newServer(t *testing.T) server {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	return server{t, b, calls}
}

func (s server) set(allow, deny discord.Permissions) {
	s.Helper()
	was, _ := s.b.Client.Caches.Channel(coretest.Channel)
	coretest.AddChannel(s.T, s.b, coretest.Guild, coretest.Channel, "news", fmt.Sprintf(`{"id":"%d","type":0,"allow":"%d","deny":"%d"}`, coretest.Guild, allow, deny))
	now, _ := s.b.Client.Caches.Channel(coretest.Channel)
	coretest.Emit(s.b, &events.GuildChannelUpdate{GenericGuildChannel: &events.GenericGuildChannel{GenericEvent: events.NewGenericEvent(s.b.Client, 0, 0),
		ChannelID: coretest.Channel, Channel: now, GuildID: coretest.Guild}, OldChannel: was})
}

func (s server) is() string {
	ch, _ := s.b.Client.Caches.Channel(coretest.Channel)
	o, _ := ch.PermissionOverwrites().Role(coretest.Guild)
	text := "open"
	if o.Deny.Has(mayType) {
		text = "closed"
	} else if o.Allow.Has(mayType) {
		text = "allowed"
	}
	if o.Deny.Has(discord.PermissionAddReactions) { // something else that was set there
		text += "+"
	}
	return text
}

// run uses a command, applies what it did, and compares how the channel is then.
func (s server) run(by snowflake.ID, command, want, now string, opts ...any) {
	s.Helper()
	got := coretest.Slash(s.T, s.b, s.calls, by, command, opts...)
	path := fmt.Sprintf(" /channels/%d/permissions/%d ", coretest.Channel, coretest.Guild)
	for line := range strings.Lines(got) {
		if body, ok := strings.CutPrefix(line, "PUT"+path); ok {
			var o struct{ Allow, Deny discord.Permissions }
			if err := json.Unmarshal([]byte(body), &o); err != nil {
				s.Fatal(err)
			}
			s.set(o.Allow, o.Deny)
		} else if strings.HasPrefix(line, "DELETE"+strings.TrimRight(path, " ")) {
			s.set(0, 0)
		}
	}
	if !strings.Contains(got, want) || s.is() != now {
		s.Errorf("/%s: the channel is %s, not %s, or no %q in\n%s", command, s.is(), now, want, got)
	}
}

func TestUnlock(t *testing.T) {
	const mona, boss, not = coretest.Moderator, coretest.Owner, "wasn't locked with"
	react := discord.PermissionAddReactions

	t.Run("a read-only channel", func(t *testing.T) {
		s := newServer(t)
		s.set(0, mayType|react)
		s.run(mona, "mod unlock", not, "closed+")
		s.run(mona, "mod lock", "Locked", "closed+") // locking it first doesn't help
		s.run(mona, "mod lock", "Locked", "closed+")
		s.run(mona, "mod unlock", "read-only", "closed+")
		s.run(mona, "mod unlock", not, "closed+")
		s.run(boss, "mod lock", "Locked", "closed+")
		s.run(boss, "mod unlock", "Unlock it once more", "closed+")
		s.run(boss, "mod unlock", "Unlocked", "open+")
	})
	t.Run("what it had before", func(t *testing.T) {
		for now, before := range map[string][2]discord.Permissions{"open": {}, "allowed+": {mayType, react}, "open+": {0, react}} {
			s := newServer(t)
			s.set(before[0], before[1])
			closed := "closed" + strings.TrimLeft(now, "alowedpn")
			s.run(boss, "mod lock", "Locked", closed)
			s.run(mona, "mod lock", "Locked", closed) // again
			s.b = restart(t, s.b)
			s.run(mona, "mod unlock", "Unlocked", now)
			s.run(mona, "mod unlock", not, now)
		}
	})
	t.Run("changed in Discord", func(t *testing.T) {
		s := newServer(t)
		s.run(mona, "mod lock", "Locked", "closed")
		s.set(0, 0)       // the owner opens it there,
		s.set(0, mayType) // and makes it read-only another day
		s.run(mona, "mod unlock", not, "closed")
	})
	t.Run("opened while the bot was off", func(t *testing.T) {
		s := newServer(t)
		ready := func() {
			coretest.Emit(s.b, &events.GuildReady{GenericGuild: &events.GenericGuild{GenericEvent: events.NewGenericEvent(s.b.Client, 0, 0), GuildID: coretest.Guild}})
		}
		s.run(mona, "mod lock", "Locked", "closed")
		ready() // still locked
		s.run(mona, "mod unlock", "Unlocked", "open")
		s.run(mona, "mod lock", "Locked", "closed")
		coretest.AddChannel(t, s.b, coretest.Guild, coretest.Channel, "news", "") // without an event
		ready()
		s.set(0, mayType)
		s.run(mona, "mod unlock", not, "closed")
	})
	t.Run("it didn't work", func(t *testing.T) {
		s := newServer(t)
		s.set(0, mayType)
		refuse(s.b)
		s.run(mona, "mod lock", noPerm, "closed")
		if l := s.b.DB.Settings(coretest.Guild).Locked; len(l) != 0 {
			t.Errorf("remembered %v", l)
		}
		s = newServer(t)
		s.run(mona, "mod lock", "Locked", "closed")
		refuse(s.b)
		s.run(mona, "mod unlock", noPerm, "closed")
		if l := s.b.DB.Settings(coretest.Guild).Locked; len(l) != 1 {
			t.Errorf("forgot it: %v", l)
		}
	})
	t.Run("lockdown", func(t *testing.T) {
		s := newServer(t)
		s.set(0, mayType)
		s.run(mona, "lockdown", "now on lockdown", "closed", "state", "on")
		s.run(mona, "mod unlock", not, "closed")
		s.run(mona, "mod lock", "Locked", "closed")
		s.run(mona, "mod unlock", not, "closed")
		s.run(mona, "lockdown", "no longer", "closed", "state", "off")
		s.run(mona, "mod unlock", not, "closed")

		s = newServer(t) // a lock from before the lockdown is still one after it
		s.run(mona, "mod lock", "Locked", "closed")
		s.run(mona, "lockdown", "now on lockdown", "closed", "state", "on")
		s.run(mona, "mod unlock", "on lockdown", "closed")
		s.run(boss, "mod unlock", "Unlocked", "open")
		s.run(mona, "lockdown", "no longer", "closed", "state", "off")
		s.run(mona, "mod unlock", "Unlocked", "open")
	})
}

// restart is the same server with a bot that knows only what's in the database.
func restart(t *testing.T, b *core.Bot) *core.Bot {
	again := core.New(b.Cfg, b.DB)
	again.Client = b.Client
	again.Use(New(again).Feature())
	t.Cleanup(again.Logging.Wait)
	return again
}
