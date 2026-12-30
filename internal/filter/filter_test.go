package filter

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// The swear filter deletes the message, posts a censored copy, and warns or punishes.
func TestCensoring(t *testing.T) {
	const post = "POST /channels/300000000000000001/messages "
	for _, c := range []struct {
		punishment string
		warnings   int64 // before this message
		want       []string
		not        string
	}{
		{"kick", 0, []string{"watch your language! Warning **1/3** — 2 more and you will be kicked."}, "/members/"},
		{"ban", 1, []string{"Warning **2/3** — 1 more and you will be banned."}, "/bans/"},
		{"timeout", 1, []string{"1 more and you will be timed out."}, "/members/"},
		{"none", 7, []string{"watch your language! (warning 8)"}, "more"},
		{"kick", 2, []string{"DELETE /guilds/100000000000000001/members/200000000000000003", "**alice** has been kicked for foul language."}, "watch"},
		{"ban", 2, []string{"PUT /guilds/100000000000000001/bans/200000000000000003", "**alice** has been banned for foul language."}, "watch"},
		{"timeout", 2, []string{"PATCH /guilds/100000000000000001/members/200000000000000003", "has been timed out for 10 minutes for foul language."}, "watch"},
	} {
		plain, calls := coretest.Discord(t)
		b := New(plain)
		b.Cfg.MaxWarnings, b.Cfg.TimeoutMinutes, b.Cfg.SwearPunishment = 3, 10, c.punishment
		b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionManageMessages | discord.PermissionManageWebhooks})
		b.DB.SetWarnings(coretest.Guild, coretest.Member, c.warnings)
		m := discord.Message{ID: 7, ChannelID: coretest.Channel, Content: "you sh1t @everyone", Author: discord.User{ID: coretest.Member, Username: "alice"}}
		if !b.Censor(coretest.Guild, m) {
			t.Fatal("not censored")
		}
		got := strings.Join(calls(), "\n")
		want := append(c.want, "DELETE /channels/300000000000000001/messages/7",
			`POST /webhooks/500000000000000001/hook {"content":"you \\*\\*\\*\\* @everyone","username":"alice"`, `"allowed_mentions":{"parse":null`)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s after %d: no %q in\n%s", c.punishment, c.warnings, w, got)
			}
		}
		if strings.Contains(got, c.not) || strings.Count(got, post) != 1 {
			t.Errorf("%s after %d: %q, or not one message, in\n%s", c.punishment, c.warnings, c.not, got)
		}
		for name, m := range map[string]discord.Message{
			"clean": {Author: m.Author, Content: "hello"}, "bot": {Author: discord.User{ID: 5, Bot: true}, Content: m.Content},
			"owner": {Author: discord.User{ID: coretest.Owner}, Content: m.Content}, "webhook": {Author: m.Author, Content: m.Content, WebhookID: new(snowflake.ID(1))},
		} {
			if b.Censor(coretest.Guild, m) || len(calls()) > 0 {
				t.Errorf("%s: censored", name)
			}
		}
	}

	// without the permissions: no copy, but still a warning; and a failed webhook falls back to a normal message
	plain, calls := coretest.Discord(t)
	b := New(plain)
	b.Cfg.MaxWarnings, b.Cfg.SwearPunishment = 3, "kick"
	m := discord.Message{ID: 7, ChannelID: coretest.Channel, Content: "fuck", Author: discord.User{ID: coretest.Member, Username: "alice"}}
	b.Censor(coretest.Guild, m)
	if got := calls(); len(got) != 1 || !strings.Contains(got[0], "Warning **1/3**") {
		t.Errorf("without permissions: %v", got)
	}
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionManageMessages})
	b.Censor(coretest.Guild, m)
	if got := strings.Join(calls(), "\n"); !strings.Contains(got, post+`{"content":"**alice:** \\*\\*\\*\\*"`) {
		t.Errorf("without webhooks:\n%s", got)
	}
}

// One message can't make the bot hold hundreds of megabytes: its files share one limit.
func TestAttachmentLimit(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := New(plain)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, 10<<20)) }))
	defer files.Close()
	m := discord.Message{}
	for range 10 {
		m.Attachments = append(m.Attachments, discord.Attachment{Filename: "x", URL: files.URL})
	}
	if got := b.downloadAttachments(m); len(got) != 2 {
		t.Errorf("kept %d files of 10 MB", len(got))
	}
}

// Moderators are filtered too. The log gets the starred-out message, the number of
// the warning, and what the filter did.
func TestFilterLog(t *testing.T) {
	const post = "POST /channels/300000000000000002/messages "
	plain, calls := coretest.Discord(t)
	b := New(plain)
	plain.Use(b.Feature())
	coretest.AddModerator(plain)
	b.Cfg.MaxWarnings, b.Cfg.SwearPunishment = 2, "kick"
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionManageMessages})
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = coretest.FarChannel })
	logged := func() string {
		b.Logging.Wait()
		var out []string
		for _, c := range calls() {
			if strings.HasPrefix(c, post) {
				out = append(out, c)
			}
		}
		return strings.Join(out, "\n")
	}
	m := discord.Message{ID: 7, ChannelID: coretest.Channel, Content: "you sh1t *", Author: discord.User{ID: coretest.Moderator, Username: "mona"}}
	if !b.Censor(coretest.Guild, m) {
		t.Fatal("moderators aren't filtered")
	}
	if got := logged(); !strings.Contains(got, "Message removed (warning 1 of 2)") || !strings.Contains(got, `"you \\*\\*\\*\\* \\*"`) || !strings.Contains(got, "Swear filter") ||
		!strings.Contains(got, "mona") || strings.Contains(got, "sh1t") || strings.Contains(got, "Kicked") {
		t.Errorf("first: %s", got)
	}
	b.Censor(coretest.Guild, m)
	if first, second, _ := strings.Cut(logged(), "\n"); !strings.Contains(first, "warning 2 of 2") || !strings.Contains(second, "Kicked") || !strings.Contains(second, "Swear filter") {
		t.Errorf("last: %s\n%s", first, second)
	}

	// Discord refuses: what didn't happen isn't in the log
	b.DB.SetWarnings(coretest.Guild, coretest.Moderator, 1)
	coretest.Answer(plain, func(call string) (int, string) {
		if strings.HasPrefix(call, "DELETE") {
			return 403, "{}"
		}
		return 0, ""
	})
	b.Censor(coretest.Guild, m)
	if got := logged(); !strings.Contains(got, "couldn't remove") || strings.Contains(got, "Kicked") {
		t.Errorf("refused: %s", got)
	}

	// clearing: not for another moderator, and not for people who can't be checked
	coretest.AddMember(plain, 5, "other", coretest.ModRole)
	for _, id := range []uint64{5, coretest.Member, coretest.Moderator} {
		b.DB.SetWarnings(coretest.Guild, id, 1)
	}
	clear := func(by, who snowflake.ID) (string, int64) {
		got := coretest.Slash(t, plain, calls, by, "filter clearwarnings", "user", who)
		return got, b.DB.Warnings(coretest.Guild, uint64(who))
	}
	for _, id := range []snowflake.ID{5, coretest.Moderator} {
		if got, left := clear(coretest.Moderator, id); left != 1 || strings.Contains(got, post) {
			t.Errorf("a moderator cleared %d: %s", id, got)
		}
		if got, left := clear(coretest.Owner, id); left != 0 || !strings.Contains(got, "warnings cleared") {
			t.Errorf("the owner couldn't clear %d: %s", id, got)
		}
	}
	if got, left := clear(coretest.Moderator, coretest.Member); left != 0 || !strings.Contains(got, "warnings cleared") {
		t.Errorf("a moderator couldn't clear a member: %s", got)
	}
	if got := coretest.Slash(t, plain, calls, coretest.Owner, "filter block", "word", "potato"); !strings.Contains(got, "Word blocked: ||potato||") {
		t.Errorf("block: %s", got)
	}
}
