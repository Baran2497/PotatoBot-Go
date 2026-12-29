package filter

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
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
