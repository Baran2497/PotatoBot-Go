package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/dashboard"
	"potatobot/internal/music"
	"potatobot/internal/storage"
)

// newApp is the bot with all its features, not connected to anything.
func newApp(b *core.Bot) *dashboard.Dashboard {
	d, features := newFeatures(b)
	b.Use(features...)
	return d
}

type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

// SLASH_OUT=/path also writes every complete answer, to compare two versions.
func TestSlashCommands(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	b.HTTP = &http.Client{Transport: offline{}}
	b.Cfg.PanelPort = 8080
	alice := snowflake.ID(coretest.Member)
	var dump strings.Builder
	run := func(by snowflake.ID, want, not, command string, opts ...any) {
		t.Helper()
		got := coretest.Slash(t, b.Bot, calls, by, command, opts...)
		fmt.Fprintf(&dump, "/%s %v by %d\n%s\n\n", command, opts, by, got)
		if !strings.Contains(got, want) {
			t.Errorf("/%s %v: no %q in\n%s", command, opts, want, got)
		}
		if not != "" && strings.Contains(got, not) {
			t.Errorf("/%s %v: %q in\n%s", command, opts, not, got)
		}
	}
	const private = `"flags":64`
	noOwner, noMod := `Only the bot owner can use this command.`, `Only moderators and the bot owner can use this command.`

	run(coretest.Member, `Type `, "Owner only", "help")
	run(coretest.Owner, `Owner only`, "", "help")
	run(coretest.Member, "Cam Loves Candy", private, "facts")
	run(coretest.Member, "Nobody has any points yet", "", "leaderboard")
	run(coretest.Member, `+file {"embeds":[{"title":"Ranking of: alice"`, private, "level")
	run(coretest.Owner, `+file {"embeds":[{"title":"Ranking of: alice"`, private, "rank view", "user", alice)
	run(coretest.Member, "Bots don't have levels.", "", "rank view", "user", snowflake.ID(coretest.Bot))
	run(coretest.Member, "Top 1/1 ranking:", "lb:", "leaderboard")

	// ranks: owner only, and everyone else is refused before anything happens
	for c, no := range map[string]string{"rank addxp": noOwner, "rank resetall": noOwner, "filter block": noOwner, "mod ban": noMod, "lockdown": noMod} {
		run(coretest.Member, no, "ANSWER 5", c, "user", alice)
	}
	run(coretest.Owner, "Added `5` XP to `alice`.", "leveled", "rank addxp", "user", alice, "amount", 5)
	run(coretest.Owner, "🎉 <@200000000000000003> leveled up to **level 4**!", "leveled down", "rank addlevels", "user", alice, "amount", 3)
	run(coretest.Owner, "you've leveled down to Level", "🎉", "rank removelevels", "user", alice, "amount", 1)
	run(coretest.Owner, "with `7` XP.", "", "rank change", "user", alice, "level", 9, "xp", 7)
	run(coretest.Owner, "Set `alice` to level `2`.", "", "rank change", "user", alice, "level", 2)
	run(coretest.Owner, "Removed `10` XP", "", "rank removexp", "user", alice, "amount", 10)
	run(coretest.Owner, "Set `alice` to `1,000` XP.", "", "rank setxp", "user", alice, "amount", 1000)
	run(coretest.Owner, "at `2.5x` speed", "+file", "rank xpmultiplier", "user", alice, "multiplier", 2.5)
	run(coretest.Owner, "Reset the rank of `alice`.", "", "rank reset", "user", alice)
	run(coretest.Owner, "bots don't have ranks", "", "rank addxp", "user", snowflake.ID(coretest.Bot), "amount", 5)
	run(coretest.Owner, "at `2x` speed", "", "rank serverxp", "multiplier", 2.0)
	run(coretest.Owner, "Nothing was reset.", "", "rank resetall", "confirm", false)
	run(coretest.Owner, "Added `1` members to the ranking.", "", "rank registerall")
	run(coretest.Owner, "Gave `1` members between 1 and 1 XP.", "", "rank giverandom", "max", 1)
	run(coretest.Owner, "between 1 and 5 XP.", "", "rank giverandom")
	run(coretest.Owner, "Reset the rank of `1` members.", "", "rank resetall", "confirm", true)
	for i := range uint64(12) { // a second page
		b.DB.UpdateEntry(coretest.Guild, 1000+i, fmt.Sprint("user", i), func(e *storage.Entry) { e.SetLevel(int64(20 + i)) })
	}
	run(coretest.Member, "lb:1:200000000000000003", "", "leaderboard")

	// moderation
	run(coretest.Owner, "Kicked **alice**. Reason: spam", "", "mod kick", "user", alice, "reason", " spam ")
	run(coretest.Owner, "Banned **alice**. Reason: No reason given", "", "mod ban", "user", alice)
	run(coretest.Owner, "You can't use that on the bot owner.", "", "mod ban", "user", snowflake.ID(coretest.Owner))
	run(coretest.Owner, "Unbanned", "", "mod unban", "user_id", "200000000000000003")
	run(coretest.Owner, "That isn't a user id.", "DELETE", "mod unban", "user_id", "alice")
	run(coretest.Owner, "Timed out **alice** for 5 minute(s).", "", "mod timeout", "user", alice, "minutes", 5)
	run(coretest.Owner, "Removed timeout", "", "mod untimeout", "user", alice)
	run(coretest.Owner, "Deleted 2 message(s) (1 were older", "", "mod purge", "amount", 3)
	run(coretest.Owner, "Locked", "", "mod lock")
	run(coretest.Owner, "Unlocked", "", "mod unlock")
	run(coretest.Owner, "Sent in", "", "mod say", "message", "hi")
	run(coretest.Owner, "The server isn't on lockdown.", "ANSWER 5", "lockdown", "state", "off")
	run(coretest.Owner, "**The server is now on lockdown.**", "", "lockdown", "state", "on")
	run(coretest.Owner, "already on lockdown", "ANSWER 5", "lockdown", "state", "on")
	run(coretest.Owner, "no longer on lockdown", "", "lockdown", "state", "off")

	// filter: the answers are private, so the word isn't posted in chat
	run(coretest.Owner, "is now blocked by the filter.", "", "filter block", "word", "Potato")
	run(coretest.Owner, private, "", "filter allow", "word", "potato")
	run(coretest.Owner, "That word has no letters in it.", "", "filter block", "word", "?")
	if s := b.DB.Settings(coretest.Guild); len(s.FilterBlock) != 0 || len(s.FilterAllow) != 1 {
		t.Errorf("filter lists: %+v", s)
	}
	b.DB.SetWarnings(coretest.Guild, coretest.Member, 2)
	run(coretest.Owner, "has 2 swear warning(s).", "", "filter warnings", "user", alice)
	run(coretest.Owner, "Cleared the swear warnings", "", "filter clearwarnings", "user", alice)

	// music without a voice connection
	for _, c := range []string{"skip", "pause", "resume", "stop", "shuffle"} {
		run(coretest.Member, "nothing is playing", "", c)
	}
	run(coretest.Member, "I'm not in a voice channel", "", "leave")
	run(coretest.Member, "join a voice channel first", "", "play", "song", "x")
	run(coretest.Member, "Volume set to **50%**", private, "volume", "percent", 50)
	run(coretest.Member, "Nothing is playing.", "", "queue")
	run(coretest.Member, "The dashboard isn't running.", "", "panel")
	b.ServeControl(strings.NewReader(`{"op":"site","request":{"text":"http://localhost:8080"}}`), io.Discard, func() bool { return true })
	run(coretest.Member, private, "", "panel")
	run(coretest.Member, "I don't know that command.", "", "nonsense")

	list := []*music.TrackInfo{}
	for i := range 14 {
		s := music.FakeTrack(fmt.Sprintf("Song [%d]", i), "", "https://x.test/")
		if i%2 == 0 {
			s.Duration, s.Artist = new(uint64(100+i)), new("Someone")
		}
		list = append(list, s)
	}
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionsAll})
	_, stop := b.Fake(coretest.Guild, coretest.Channel, map[string][]*music.TrackInfo{"https://1.1.1.1/list": list})
	defer stop()
	if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, coretest.Channel, "https://1.1.1.1/list"); err != nil {
		t.Fatal(err)
	}
	run(coretest.Member, "…and 3 more", "", "nowplaying")
	run(coretest.Member, "Removed [Song 2](https://x.test/)", "", "remove", "number", 2)
	run(coretest.Member, "there's no song #13 in the queue", "", "remove", "number", 13)
	run(coretest.Member, "Paused.", "", "pause")
	run(coretest.Member, "Skipped [Song 0]", "", "skip")
	run(coretest.Member, "Stopped the music", "", "stop")

	if out := os.Getenv("SLASH_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(dump.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func message(text string) discord.Message {
	return discord.Message{ID: 7, ChannelID: coretest.Channel, Content: text, Author: discord.User{ID: coretest.Member, Username: "alice"}}
}
