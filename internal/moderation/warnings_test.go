package moderation

import (
	"fmt"
	"strings"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

func TestModeratorWarnings(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	coretest.AddMember(b, 5, "other", coretest.ModRole)
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = logs })
	b.DB.SetWarnings(coretest.Guild, coretest.Member, 2)
	const thinking = `ANSWER 5 {"flags":64}`
	run := func(want, command string, user snowflake.ID, opts ...any) string {
		t.Helper()
		got := coretest.Slash(t, b, calls, coretest.Moderator, command, append([]any{"user", user}, opts...)...)
		if !strings.Contains(got, want) {
			t.Errorf("/%s %v: no %q in\n%s", command, opts, want, got)
		}
		return got
	}
	const alice = snowflake.ID(coretest.Member)

	got := run("Warned **alice** (warning #1). Reason: be nice", "mod warn", alice, "reason", " be nice ")
	if !strings.HasPrefix(got, thinking) || !strings.Contains(got, "/channels/300000000000000007/messages") || !strings.Contains(got, "Warned (#1)") || !strings.Contains(got, "mona") {
		t.Errorf("not logged: %s", got)
	}
	if strings.Contains(got, "/guilds/100000000000000001/bans") || strings.Contains(got, "DELETE /guilds") || strings.Contains(got, "PATCH /guilds") {
		t.Errorf("punished: %s", got)
	}
	if got := run("Reason: ", "mod warn", alice, "reason", "[prize](https://x.test) @everyone"); strings.Contains(got, "[prize](") || strings.Contains(got, ` @everyone`) {
		t.Errorf("a link in the answer: %s", got)
	}
	run("Say why", "mod warn", alice, "reason", "  ")
	got = run("has 2 warning(s) from moderators.\\nThe swear filter counts 2 of its own", "mod history", alice)
	if !strings.Contains(got, `"flags":64`) || strings.Contains(got, "/messages") || strings.Index(got, "#2") > strings.Index(got, "#1") || !strings.Contains(got, "by <@200000000000000004>") {
		t.Errorf("history: %s", got)
	}

	// whom it can be used on
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = 0 })
	for user, why := range map[snowflake.ID]string{coretest.Owner: "bot owner", coretest.Bot: "to myself", 5: "another moderator", coretest.Moderator: "on yourself"} {
		for _, c := range []string{"mod warn", "mod unwarn"} {
			run(why, c, user, "reason", "x", "number", 1)
		}
		run("has 0 warning(s)", "mod history", user)
	}

	// removing one keeps the other numbers, and none comes back
	run("Removed warning #2 of **alice**", "mod unwarn", alice, "number", 2)
	run("no warning #2", "mod unwarn", alice, "number", 2)
	run("(warning #3)", "mod warn", alice, "reason", "again")
	if n := b.DB.Warnings(coretest.Guild, coretest.Member); n != 2 {
		t.Errorf("the filter's count changed: %d", n)
	}

	// 50 at most, and all can still be read
	for i := 2; i < maxWarnings; i++ {
		run("Warned", "mod warn", alice, "reason", fmt.Sprint("reason ", i, strings.Repeat(" ä", 190)))
	}
	run("50 warnings already", "mod warn", alice, "reason", "one more")
	if got := run("The rest is in the file", "mod history", alice); strings.Contains(got, "#1**") || !strings.Contains(got, "#50**") {
		t.Errorf("a long history: %.500s", got)
	}

	// a damaged row isn't replaced by an empty one
	if err := b.DB.Put("modwarnings", storage.Key(coretest.Guild, coretest.Member), "{broken"); err != nil {
		t.Fatal(err)
	}
	run("couldn't read or save", "mod warn", alice, "reason", "x")
	run("couldn't read or save", "mod history", alice)
}
