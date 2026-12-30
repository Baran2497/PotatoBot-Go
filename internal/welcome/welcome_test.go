package welcome

import (
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

const post, give = "POST /channels/300000000000000001/messages", "PUT /guilds/100000000000000001/members/200000000000000009/roles/7"

func TestWelcome(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := New(plain)
	plain.Use(b.Feature())
	coretest.RaiseBot(plain)
	coretest.AddRole(plain, 7, "Newcomers", 1, 0)
	coretest.AddRole(plain, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages)
	g, _ := b.Client.Caches.Guild(coretest.Guild)
	g.Name, g.MemberCount = "@everyone {user} <@&7>", 1234
	b.Client.Caches.AddGuild(g)
	who := discord.Member{GuildID: coretest.Guild, User: discord.User{ID: 200000000000000009, Username: "newbie"}}
	generic := func(m discord.Member) *events.GenericGuildMember {
		return &events.GenericGuildMember{GenericEvent: events.NewGenericEvent(b.Client, 0, 0), GuildID: coretest.Guild, Member: m}
	}
	join := func(m discord.Member) string {
		calls()
		coretest.Emit(plain, &events.GuildMemberJoin{GenericGuildMember: generic(m)})
		return strings.Join(calls(), "\n")
	}
	ok := func(text string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	boss := core.Actor{Owner: true}

	// nothing chosen: as it always was
	if got := join(who); got != "" {
		t.Errorf("without member-log: %s", got)
	}
	coretest.AddChannel(t, plain, coretest.Guild, 5, "member-log", "")
	if got := join(who); !strings.HasPrefix(got, `POST /channels/5/messages {"content":"Welcome to the server, \u003c@200000000000000009\u003e"`) {
		t.Errorf("member-log: %s", got)
	}

	// only a role: member-log stays
	ok(b.SetNewRole(coretest.Guild, boss, 7))
	if got := join(who); !strings.Contains(got, give) || !strings.Contains(got, "/channels/5/") {
		t.Errorf("only a role: %s", got)
	}

	// both. Only the new member is pinged, and the server's name can't change anything
	ok(b.SetGreeting(coretest.Guild, boss, storage.Greeting{On: true, Channel: coretest.Channel, Text: " Hi {user}, @everyone! {server} has {members} "}))
	got := join(who)
	for _, want := range []string{give, post, `"content":"Hi \u003c@200000000000000009\u003e, @everyone! \\@everyone {user} \\\u003c\\@\u00267\\\u003e has 1,234"`, `"allowed_mentions":{"parse":null,"roles":null,"users":["200000000000000009"]`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}

	// the role waits for the rules, the message doesn't
	who.Pending = true
	if got := join(who); strings.Contains(got, give) || !strings.Contains(got, post) {
		t.Errorf("before the rules: %s", got)
	}
	update := func(before, after bool) string {
		old, now := who, who
		old.Pending, now.Pending = before, after
		calls()
		coretest.Emit(plain, &events.GuildMemberUpdate{GenericGuildMember: generic(now), OldMember: old})
		return strings.Join(calls(), "\n")
	}
	if got := update(true, true) + update(false, false); got != "" {
		t.Errorf("other changes: %s", got)
	}
	if got := update(true, false); !strings.Contains(got, give) {
		t.Errorf("after the rules: %s", got)
	}
	who.Pending = false

	// not for bots
	robot := who
	robot.User.Bot = true
	if got := join(robot); got != "" {
		t.Errorf("a bot: %s", got)
	}

	// one of them failing or being off doesn't stop the other
	coretest.AddRole(plain, 7, "Newcomers", 1, discord.PermissionKickMembers)
	if got := join(who); strings.Contains(got, give) || !strings.Contains(got, post) || len(b.WelcomeProblems(coretest.Guild)) != 1 {
		t.Errorf("a risky role: %s", got)
	}
	coretest.AddRole(plain, 7, "Newcomers", 1, 0)
	ok(b.SetGreeting(coretest.Guild, boss, storage.Greeting{Text: "later"}))
	if got := join(who); !strings.Contains(got, give) || strings.Contains(got, "/messages") {
		t.Errorf("switched off: %s", got)
	}
	ok(b.SetNewRole(coretest.Guild, boss, 0))
	if got := join(who); got != "" {
		t.Errorf("all off: %s", got)
	}
}

func TestChoosingAWelcome(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := New(plain)
	coretest.RaiseBot(plain)
	coretest.AddRole(plain, 7, "Admins", 1, discord.PermissionAdministrator)
	coretest.AddRole(plain, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages)
	coretest.AddChannel(t, plain, coretest.Guild, 5, "secret", `{"id":"100000000000000001","type":0,"allow":"0","deny":"1024"}`)
	for want, g := range map[string]storage.Greeting{
		"too long":                {On: true, Channel: coretest.Channel, Text: strings.Repeat("ä", 2001)},
		"too long for Discord":    {On: true, Channel: coretest.Channel, Text: strings.Repeat("{user}", 90)}, // 540 letters, but 2070 when sent
		"too long for Discord.":   {Text: strings.Repeat("{server}", 11)},
		"Write a message":         {On: true, Channel: coretest.Channel, Text: " \n"},
		"isn't in this server":    {On: true, Channel: coretest.FarChannel, Text: "hi"},
		"I can't post in <#5>":    {On: true, Channel: 5, Text: "hi"},
		"nobody can write in it.": {On: true, Text: "hi"},
	} {
		if _, err := b.SetGreeting(coretest.Guild, core.Actor{Owner: true}, g); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("no %q: %v", want, err)
		}
	}
	for _, role := range []snowflake.ID{7, 8, coretest.Guild} {
		if _, err := b.SetNewRole(coretest.Guild, core.Actor{Owner: true}, role); err == nil {
			t.Errorf("role %d was accepted", role)
		}
	}
	if s := b.DB.Settings(coretest.Guild); s.Greeting != nil || s.NewRole != 0 {
		t.Errorf("saved: %+v", s)
	}
}
