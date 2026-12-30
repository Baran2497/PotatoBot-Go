package core_test

import (
	"bytes"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// Whom a moderator may moderate. Discord only compares the bot with them.
func TestTarget(t *testing.T) {
	const someone, low, same, high, admin, mod2, gone = 200000000000000010, 1, 2, 3, 4, 6, 7
	b, _ := coretest.Discord(t)
	coretest.AddModerator(b) // position 5
	for id, r := range map[snowflake.ID]discord.Role{
		low: {Position: 4}, same: {Position: 5}, high: {Position: 6}, mod2: {Position: 1},
		admin: {Position: 1, Permissions: discord.PermissionAdministrator},
	} {
		r.ID, r.GuildID = id, coretest.Guild
		b.Client.Caches.AddRole(r)
	}
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.ModRoles = append(s.ModRoles, mod2) })
	mona, _ := b.Client.Caches.Member(coretest.Guild, coretest.Moderator)
	moderator, owner := core.Actor{Member: mona}, core.Actor{Owner: true}
	coretest.AddMember(b, coretest.ServerBoss, "serverboss")

	for _, c := range []struct {
		what   string
		target snowflake.ID
		roles  []snowflake.ID
		refuse string // what a moderator is told, "" = allowed
	}{
		{"no roles", someone, nil, ""},
		{"a lower role", someone, []snowflake.ID{low}, ""},
		{"an equal role", someone, []snowflake.ID{low, same}, "isn't below yours"},
		{"a higher role", someone, []snowflake.ID{high, low}, "isn't below yours"},
		{"an administrator", someone, []snowflake.ID{admin}, "administrator"},
		{"another moderator with a lower role", someone, []snowflake.ID{mod2}, "another moderator"},
		{"a role that can't be read", someone, []snowflake.ID{low, gone}, "couldn't check"},
		{"themselves", coretest.Moderator, []snowflake.ID{coretest.ModRole}, "yourself"},
		{"the server's owner", coretest.ServerBoss, nil, "server's owner"},
	} {
		coretest.AddMember(b, c.target, "x", c.roles...)
		if u, err := b.Target(coretest.Guild, moderator, c.target); (err == nil) != (c.refuse == "") || err != nil && !strings.Contains(err.Error(), c.refuse) || err == nil && u.ID != c.target {
			t.Errorf("%s, by a moderator: %v", c.what, err)
		}
		if _, err := b.Target(coretest.Guild, owner, c.target); err != nil {
			t.Errorf("%s, by the owner: %v", c.what, err)
		}
	}
	for _, by := range []core.Actor{moderator, owner} {
		for _, id := range []snowflake.ID{coretest.Owner, coretest.Bot} {
			if _, err := b.Target(coretest.Guild, by, id); err == nil {
				t.Errorf("%d can be moderated", id)
			}
		}
	}

	// the bot remembers no roles for them, but Discord knows they're above
	coretest.AddMember(b, someone, "x")
	path, status, body := "", 0, ""
	coretest.Answer(b, func(call string) (int, string) {
		if strings.HasSuffix(call, path) {
			return status, body
		}
		return 0, ""
	})
	path, status, body = "/members/200000000000000010", 200, `{"user":{"id":"200000000000000010","username":"x"},"roles":["3"]}`
	if _, err := b.Target(coretest.Guild, moderator, someone); err == nil {
		t.Error("old roles count")
	}
	// Discord doesn't answer
	for _, path = range []string{"/members/200000000000000010", "/guilds/100000000000000001"} {
		status, body = 500, "{}"
		if _, err := b.Target(coretest.Guild, moderator, someone); err == nil {
			t.Errorf("allowed without knowing their roles (%s)", path)
		}
	}
}

func TestStaff(t *testing.T) {
	const botRole, linked, second = 1, 2, 3
	const secret, closed = 300000000000000003, 300000000000000004
	b, calls := coretest.Discord(t)
	b.Use(b.Basics())
	coretest.AddModerator(b)
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.ModRoles = nil })
	b.Client.Caches.AddRole(discord.Role{ID: botRole, GuildID: coretest.Guild, Name: "potato", Managed: true})
	b.Client.Caches.AddRole(discord.Role{ID: linked, GuildID: coretest.Guild, Name: "linked", Tags: &discord.RoleTag{GuildConnections: true}})
	b.Client.Caches.AddRole(discord.Role{ID: second, GuildID: coretest.Guild, Name: "Helpers"})
	b.Client.Caches.AddRole(discord.Role{ID: 9, GuildID: coretest.Other, Name: "elsewhere"})
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionEmbedLinks})
	coretest.AddChannel(t, b, coretest.Guild, secret, "mod-log", `{"id":"100000000000000001","type":0,"allow":"0","deny":"1024"},{"id":"200000000000000001","type":1,"allow":"1024","deny":"0"}`)
	coretest.AddChannel(t, b, coretest.Guild, closed, "closed", `{"id":"200000000000000001","type":1,"allow":"0","deny":"2048"}`)
	run := func(want, command string, opts ...any) {
		t.Helper()
		got := coretest.Slash(t, b, calls, coretest.Owner, "staff "+command, opts...)
		if !strings.Contains(got, want) || !strings.Contains(got, `"flags":64`) {
			t.Errorf("/staff %s %v: no %q in\n%s", command, opts, want, got)
		}
	}
	role := func(id snowflake.ID) []any { return []any{"role", coretest.RoleID(id)} }

	run("only you can moderate", "show")
	run("the whole server", "add", role(coretest.Guild)...)
	run("belongs to a bot", "add", role(botRole)...)
	run("belongs to a bot", "add", role(linked)...)
	run("isn't in this server", "add", role(9)...)
	run("isn't a moderator role", "remove", role(second)...)
	run("**Mods** can moderate", "add", role(coretest.ModRole)...)
	run("already", "add", role(coretest.ModRole)...)
	run("can't post", "log", "channel", coretest.ChannelID(closed))
	run("isn't in this server", "log", "channel", coretest.ChannelID(coretest.FarChannel))
	if s := b.DB.Settings(coretest.Guild); !slices.Equal(s.ModRoles, []snowflake.ID{coretest.ModRole}) || s.LogChannel != 0 {
		t.Errorf("settings: %+v", s)
	}
	run("Everyone in the server can read", "log", "channel", coretest.ChannelID(coretest.Channel))
	run("Everyone in the server can read", "show")
	run("POST /channels/300000000000000003/messages", "log", "channel", coretest.ChannelID(secret))
	if w := b.StaffWarnings(coretest.Guild); len(w) > 0 {
		t.Errorf("warnings: %v", w)
	}
	run("New moderator role: Helpers", "add", role(second)...)

	// both get deleted in Discord
	b.Client.Caches.RemoveRole(coretest.Guild, second)
	b.Client.Caches.RemoveChannel(secret)
	run("A moderator role was deleted", "show")
	run("The log channel was deleted", "show")
	run("**Mods** can't moderate", "remove", role(coretest.ModRole)...)
	if s := b.DB.Settings(coretest.Guild); len(s.ModRoles) > 0 {
		t.Errorf("deleted roles stay: %+v", s)
	}
	run("log is off", "log")
	if got := coretest.Slash(t, b, calls, coretest.Owner, "staff log"); strings.Contains(got, "POST /channels") {
		t.Errorf("logged while it's off:\n%s", got)
	}
}

func TestLog(t *testing.T) {
	b, calls := coretest.Discord(t)
	post := func(e core.LogEntry) string {
		b.LogAction(coretest.Guild, e)
		b.Logging.Wait()
		return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(strings.Join(calls(), "\n"))
	}
	alice := discord.User{ID: coretest.Member, Username: "alice"}
	if got := post(core.LogEntry{What: "x", User: alice}); got != "" {
		t.Errorf("no log channel, but: %s", got)
	}
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = coretest.Channel })
	mona := core.Actor{Member: discord.Member{User: discord.User{ID: coretest.Moderator, Username: "mona_*"}}}

	got := post(core.LogEntry{What: "Banned", User: alice, By: mona, Channel: coretest.Channel, Reason: "a\n# b [x](https://x.test) <@5> @everyone \u202e||"})
	for _, w := range []string{"POST /channels/300000000000000001/messages", "**Banned**", "alice (`200000000000000003`)", `mona\\_\\* (`, "<#300000000000000001>",
		`a \\# b \\[x\\]\\(https://x.test\\) \\<\\@5\\> \\@everyone \\|\\|"`, `"allowed_mentions":{"parse":null`} {
		if !strings.Contains(got, w) {
			t.Errorf("no %s in\n%s", w, got)
		}
	}
	if got := post(core.LogEntry{What: "x", User: discord.User{ID: 5}}); !strings.Contains(got, "Swear filter") || !strings.Contains(got, `looked\\_up`) {
		t.Errorf("by the filter, to someone who's gone:\n%s", got)
	}
	if got := post(core.LogEntry{What: "x", By: core.Actor{Owner: true}}); !strings.Contains(got, "The bot's owner") {
		t.Errorf("by an owner without an id:\n%s", got)
	}

	// Discord's limits: 1024 characters in a field, 6000 in all
	for _, long := range []string{strings.Repeat("*", 9000), strings.Repeat("🥔\n", 9000)} {
		if n := utf8.RuneCountInString(core.Clean(long, 400)); n > 1024 {
			t.Errorf("a field of %d characters", n)
		}
		mona.User.Username, alice.Username = long, long
		if got := post(core.LogEntry{What: core.Clean(long, 100), User: alice, By: mona, Reason: long, Message: long}); utf8.RuneCountInString(got) > 6000 {
			t.Errorf("%d characters", utf8.RuneCountInString(got))
		}
	}

	// stopping the bot waits for what's on its way
	arrived := make(chan bool, 1)
	coretest.Answer(b, func(string) (int, string) { time.Sleep(50 * time.Millisecond); arrived <- true; return 0, "" })
	b.LogAction(coretest.Guild, core.LogEntry{What: "x"})
	if b.Close(); len(arrived) != 1 {
		t.Error("stopped before the log arrived")
	}

	// one line in the bot's own log if it fails
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	coretest.Answer(b, func(string) (int, string) { return 403, `{"code":50001,"message":"Missing\nAccess"}` })
	post(core.LogEntry{What: "x"})
	if s := out.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, "Couldn't post to the moderation log") {
		t.Errorf("log: %q", s)
	}
}
