package ranking

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

func TestXPForChatting(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := New(plain)
	b.HTTP = &http.Client{Transport: offline{}}
	b.Cfg.XPCooldownSeconds = 60
	say := func(user snowflake.ID, text string) int64 {
		before := b.DB.Entry(coretest.Guild, uint64(user))
		b.HandleXP(coretest.Guild, discord.Message{ID: 7, ChannelID: coretest.Channel, Content: text, Author: discord.User{ID: user, Username: "alice"}})
		after := b.DB.Entry(coretest.Guild, uint64(user))
		if after.UserTag != "alice" {
			t.Errorf("the name wasn't saved: %+v", after)
		}
		return after.Points + 1000*after.Level - before.Points - 1000*before.Level
	}
	if xp := say(coretest.Member, "Hello there"); xp < 1 || xp > 5 {
		t.Errorf("first message: %d XP", xp)
	}
	if xp := say(coretest.Member, "something else"); xp != 0 {
		t.Errorf("inside the cooldown: %d XP", xp)
	}
	b.Cfg.XPCooldownSeconds = 0
	if xp := say(coretest.Member, " SOMETHING\n\u00a0else"); xp != 0 {
		t.Errorf("the same text again: %d XP", xp)
	}
	if xp := say(coretest.Member, "new"); xp < 1 {
		t.Errorf("a new message: %d XP", xp)
	}
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.GlobalXPMultiplier = 0 })
	if xp := say(coretest.Member, "newer"); xp != 0 {
		t.Errorf("without server XP: %d XP", xp)
	}
	if c := calls(); len(c) > 0 {
		t.Errorf("sent %v", c)
	}
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.GlobalXPMultiplier = 1 })
	b.DB.UpdateEntry(coretest.Guild, coretest.Member, "", func(e *storage.Entry) { e.SetLevel(3); e.AddPoints(399) })
	say(coretest.Member, "level up!")
	got := strings.Join(calls(), "\n")
	for _, want := range []string{"POST /channels/300000000000000001/messages", "leveled up to **level 4**!", `"message_reference":{"message_id":"7"`, `"users":["200000000000000003"]`, "LevelUp.png"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %.900s", want, got)
		}
	}
}
