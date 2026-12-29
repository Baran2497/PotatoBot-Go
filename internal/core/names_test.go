package core

import (
	"math"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/storage"
)

func TestNumbersAndNames(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", 123456: "123,456", -5: "-5", -999: "-999", -1234: "-1,234",
		math.MinInt64: "-9,223,372,036,854,775,808"} {
		if got := FmtNum(n); got != want {
			t.Errorf("FmtNum(%d) = %s", n, got)
		}
	}
	for n, want := range map[uint64]string{0: "0:00", 185: "3:05", 3723: "1:02:03"} {
		if got := FmtDuration(n); got != want {
			t.Errorf("FmtDuration(%d) = %s", n, got)
		}
	}
	e := storage.NewEntry(1, 2)
	e.OldMessage, e.UserTag = "hi", "tester"
	e.SetPoints(1000)
	if e.Level != 3 || e.Points != 200 || e.NeededPoints != 400 {
		t.Errorf("set XP: %+v", e)
	}
	e.XPCounter = 2
	e.Reset()
	if e.Level != 1 || e.Points != 0 || e.OldMessage != "" || e.XPCounter != 2 || e.UserTag != "tester" {
		t.Errorf("reset: %+v", e)
	}
	u := discord.User{Username: "bob", Discriminator: "0"}
	nick, empty, global := "Bobby", "", "Bob"
	for _, c := range []struct {
		user         discord.User
		nick         *string
		tag, display string
	}{
		{u, nil, "bob", "bob"},
		{discord.User{Username: "bob"}, &empty, "bob", "bob"},
		{discord.User{Username: "bob", Discriminator: "1234", GlobalName: &global}, nil, "bob#1234", "Bob"},
		{discord.User{Username: "bob", Discriminator: "0", GlobalName: &empty}, &nick, "bob", "Bobby"},
	} {
		if got := Tag(c.user); got != c.tag {
			t.Errorf("Tag = %q, want %q", got, c.tag)
		}
		m := discord.Message{Author: c.user, Member: &discord.Member{Nick: c.nick}}
		if got := DisplayName(m); got != c.display {
			t.Errorf("DisplayName = %q, want %q", got, c.display)
		}
		if got := MemberName(discord.Member{User: c.user, Nick: c.nick}); got != c.display {
			t.Errorf("MemberName = %q, want %q", got, c.display)
		}
	}
}
