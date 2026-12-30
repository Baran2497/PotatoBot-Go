package moderation

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

const hidden, open, logs = 300000000000000005, 300000000000000006, 300000000000000007

// A moderator can only do something in channels they can see, however they name them.
func TestHiddenChannels(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	deny := `{"id":"600000000000000001","type":0,"allow":"0","deny":"1024"}`
	coretest.AddChannel(t, b, coretest.Guild, hidden, "hidden", deny)
	coretest.AddChannel(t, b, coretest.Guild, open, "open", "")
	changes := func(got string, channel int) bool { return strings.Contains(got, fmt.Sprintf("/channels/%d", channel)) }
	for _, c := range []string{"slowmode", "lock", "unlock"} {
		opts := []any{"seconds", 5, "channel", coretest.ChannelID(hidden)}
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, opts...); !strings.Contains(got, "You can't see that channel") || changes(got, hidden) {
			t.Errorf("/mod %s in a hidden channel:\n%s", c, got)
		}
		if got := coretest.Slash(t, b, calls, coretest.Owner, "mod "+c, opts...); !changes(got, hidden) {
			t.Errorf("/mod %s in a hidden channel, by the owner:\n%s", c, got)
		}
		opts[3] = coretest.ChannelID(open)
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, opts...); !changes(got, open) {
			t.Errorf("/mod %s in a channel they see:\n%s", c, got)
		}
	}
	coretest.AddChannel(t, b, coretest.Guild, coretest.Channel, "general", deny) // where they type
	for _, c := range []string{"purge", "slowmode", "lock", "unlock"} {
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, "amount", 3); !strings.Contains(got, "You can't see that channel") || changes(got, coretest.Channel) {
			t.Errorf("/mod %s here, hidden:\n%s", c, got)
		}
	}
}

// Moderators can't remove what the log says about them, or stop it.
func TestLogChannelIsProtected(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	coretest.AddChannel(t, b, coretest.Guild, coretest.Channel, "general", "")
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = coretest.Channel })
	for _, c := range []string{"purge", "slowmode", "lock", "unlock"} {
		opts := []any{"amount", 3, "seconds", 5}
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, opts...); !strings.Contains(got, "in the log channel") || strings.Contains(got, "/channels/") {
			t.Errorf("/mod %s by a moderator:\n%s", c, got)
		}
		if got := coretest.Slash(t, b, calls, coretest.Owner, "mod "+c, opts...); !strings.Contains(got, "/channels/") {
			t.Errorf("/mod %s by the owner:\n%s", c, got)
		}
	}
	// nor write something with a link as the bot
	got := coretest.Slash(t, b, calls, coretest.Moderator, "mod kick", "user", snowflake.ID(coretest.Member), "reason", "[prize](https://x.test)")
	if strings.Contains(got, "[prize](") || !strings.Contains(got, `\\[prize\\]\\(`) {
		t.Errorf("a link in the answer:\n%s", got)
	}
}

// The commands that take a member ask Target first.
func TestModeratorsAndTargets(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	coretest.AddMember(b, 5, "other", coretest.ModRole)
	for _, c := range []string{"kick", "ban", "timeout", "untimeout"} {
		opts := []any{"user", snowflake.ID(5), "minutes", 5}
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, opts...); !strings.Contains(got, "another moderator") || strings.Contains(got, "DELETE") || strings.Contains(got, "PUT") || strings.Contains(got, "PATCH /guilds") {
			t.Errorf("/mod %s on a moderator:\n%s", c, got)
		}
		opts[1] = snowflake.ID(coretest.Member)
		if got := coretest.Slash(t, b, calls, coretest.Moderator, "mod "+c, opts...); strings.Contains(got, "❌") {
			t.Errorf("/mod %s on a member:\n%s", c, got)
		}
	}
}

// Every action is logged, with the moderator's name for Discord's own log too.
// If it doesn't work it isn't logged, and a log that doesn't work changes nothing.
func TestActionsAreLogged(t *testing.T) {
	const post = "POST /channels/300000000000000007/messages"
	who := []any{"user", snowflake.ID(coretest.Member), "reason", strings.Repeat("ä", 600), "minutes", 5}
	for command, c := range map[string]struct {
		opts []any
		want []string
	}{
		"mod kick":      {who, []string{"Kicked", "alice", "Reason", "ää\""}},
		"mod ban":       {who, []string{"Banned", "alice", "Reason"}},
		"mod timeout":   {who, []string{"Timed out for 5 minute(s)", "alice", "Reason"}},
		"mod untimeout": {who, []string{"Timeout removed", "alice"}},
		"mod unban":     {[]any{"user_id", "200000000000000009"}, []string{"Unbanned", `looked\\_up`, "200000000000000009"}},
		"mod purge":     {[]any{"amount", 3}, []string{"Deleted 2 message(s)", "<#300000000000000001>"}},
		"mod slowmode":  {[]any{"seconds", 5}, []string{"Slowmode set to 5 second(s)", "<#300000000000000001>"}},
		"mod lock":      {nil, []string{"Channel locked", "<#300000000000000001>"}},
		"mod unlock":    {nil, []string{"Channel unlocked", "<#300000000000000001>"}},
		"mod say":       {[]any{"message", "hi"}, []string{"Wrote as the bot", "<#300000000000000001>"}},
		"lockdown":      {[]any{"state", "on"}, []string{"Lockdown started"}},
	} {
		b, calls := coretest.Discord(t)
		b.Use(New(b).Feature())
		coretest.AddModerator(b)
		coretest.AddChannel(t, b, coretest.Guild, coretest.Channel, "general", "")
		b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = logs })
		by, name := snowflake.ID(coretest.Moderator), "mona"
		if command == "mod say" {
			by, name = coretest.Owner, "boss"
		}
		var mu sync.Mutex
		var reasons []string
		next := b.Client.Rest.HTTPClient().Transport
		if next == nil {
			next = http.DefaultTransport
		}
		b.Client.Rest.HTTPClient().Transport = spy{next, func(r *http.Request) {
			if why := r.Header.Get("X-Audit-Log-Reason"); why != "" || r.Method != "GET" && !strings.Contains(r.URL.Path, "/webhooks/") && !strings.HasSuffix(r.URL.Path, "/messages") {
				why, _ = url.QueryUnescape(why)
				mu.Lock()
				reasons = append(reasons, why)
				mu.Unlock()
			}
		}}
		if command == "mod slowmode" { // the pretend Discord doesn't return the channel
			coretest.Answer(b, func(call string) (int, string) {
				if strings.HasPrefix(call, "PATCH /channels/") {
					return 200, `{"id":"300000000000000001","type":0}`
				}
				return 0, ""
			})
		}
		got := coretest.Slash(t, b, calls, by, command, c.opts...)
		_, line, _ := strings.Cut(got, post)
		line, _, _ = strings.Cut(line, "\n")
		for _, w := range append(c.want, name) {
			if !strings.Contains(line, w) {
				t.Errorf("/%s: no %q in the log: %s", command, w, line)
			}
		}
		if command != "mod say" && command != "mod slowmode" && len(reasons) == 0 {
			t.Errorf("/%s: no reason sent", command)
		}
		for _, why := range reasons {
			if !strings.HasPrefix(why, name) || len([]rune(why)) > 512 {
				t.Errorf("/%s: %d characters of reason: %s", command, len([]rune(why)), why)
			}
		}

		// without the log it's the same
		coretest.AddChannel(t, b, coretest.Guild, coretest.Channel, "general", "")
		b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.Lockdown = nil })
		coretest.Answer(b, func(call string) (int, string) {
			if call == post {
				return 403, `{"code":50001,"message":"Missing Access"}`
			}
			return 0, ""
		})
		if again := coretest.Slash(t, b, calls, by, command, c.opts...); strings.Contains(again, "❌") || strings.Count(again, "\n") != strings.Count(got, "\n")-1 {
			t.Errorf("/%s with a broken log:\n%s\nnot\n%s", command, again, got)
		}
		b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.Lockdown = nil })
		logged := false
		coretest.Answer(b, func(call string) (int, string) { // Discord lets the bot look, but not do anything
			if logged = logged || call == post; call == post || strings.HasPrefix(call, "GET ") || strings.Contains(call, " /webhooks/") {
				return 0, ""
			}
			return 403, `{"code":50013,"message":"Missing Permissions"}`
		})
		if got := coretest.Slash(t, b, calls, by, command, c.opts...); logged || !strings.Contains(got, "❌") {
			t.Errorf("/%s didn't work, but is in the log, or doesn't say so:\n%s", command, got)
		}
	}
}

type spy struct {
	http.RoundTripper
	see func(*http.Request)
}

func (s spy) RoundTrip(r *http.Request) (*http.Response, error) {
	s.see(r)
	return s.RoundTripper.RoundTrip(r)
}

// A moderator starts the lockdown and the owner ends it: everything is as before.
func TestLockdownByAModerator(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	coretest.AddModerator(b)
	const readOnly = "300000000000000008"
	// what Discord has: channel -> role or member -> its overwrite
	type overwrite struct{ Allow, Deny discord.Permissions }
	was := map[string]map[string]overwrite{
		"300000000000000001": {},
		"300000000000000006": {
			"100000000000000001": {Allow: discord.PermissionSendMessages, Deny: discord.PermissionAddReactions}, // @everyone
			"200000000000000002": {Deny: discord.PermissionSendMessages},                                        // the owner
			"200000000000000004": {Allow: discord.PermissionManageMessages},
			"600000000000000001": {Allow: discord.PermissionViewChannel},
		},
		readOnly: {
			"100000000000000001": {Deny: discord.PermissionSendMessages},
			"200000000000000001": {Allow: discord.PermissionSendMessages},
		},
	}
	now := map[string]map[string]overwrite{}
	for ch, all := range was {
		now[ch] = maps.Clone(all)
		var list []string
		for id, o := range all {
			kind := 0
			if strings.HasPrefix(id, "2") {
				kind = 1
			}
			list = append(list, fmt.Sprintf(`{"id":"%s","type":%d,"allow":"%d","deny":"%d"}`, id, kind, o.Allow, o.Deny))
		}
		coretest.AddChannel(t, b, coretest.Guild, snowflake.MustParse(ch), "c"+ch, strings.Join(list, ","))
	}
	role, _ := b.Client.Caches.Role(coretest.Guild, coretest.Guild)
	perms := role.Permissions
	// apply does to `now` what was sent to Discord
	apply := func(sent string) {
		t.Helper()
		for _, line := range strings.Split(sent, "\n") {
			method, rest, _ := strings.Cut(line, " ")
			path, body, _ := strings.Cut(rest, " ")
			p := strings.Split(path, "/")
			switch {
			case strings.Contains(path, "/permissions/") && method == "PUT":
				var o overwrite
				if err := json.Unmarshal([]byte(body), &o); err != nil {
					t.Fatal(err)
				}
				now[p[2]][p[4]] = o
			case strings.Contains(path, "/permissions/") && method == "DELETE":
				delete(now[p[2]], p[4])
			case strings.HasSuffix(path, "/roles/100000000000000001"):
				var r struct{ Permissions discord.Permissions }
				if err := json.Unmarshal([]byte(body), &r); err != nil {
					t.Fatal(err)
				}
				perms = r.Permissions
			}
		}
	}
	apply(coretest.Slash(t, b, calls, coretest.Moderator, "lockdown", "state", "on"))
	for ch, all := range now {
		for _, id := range []string{"200000000000000002", "200000000000000004", "200000000000000001"} { // the owner, the moderator and the bot
			if id == "200000000000000004" && ch == readOnly {
				if o, there := all[id]; there {
					t.Errorf("the moderator got into a read-only channel: %+v", o)
				}
				continue
			}
			if !all[id].Allow.Has(discord.PermissionSendMessages) || all[id].Deny.Has(discord.PermissionSendMessages) {
				t.Errorf("%s can't type in %s: %+v", id, ch, all[id])
			}
		}
		if !all["100000000000000001"].Deny.Has(discord.PermissionSendMessages) {
			t.Errorf("everyone can type in %s", ch)
		}
	}
	if perms.Has(discord.PermissionSendMessages) {
		t.Error("@everyone can type")
	}
	apply(coretest.Slash(t, b, calls, coretest.Owner, "lockdown", "state", "off"))
	if perms != role.Permissions || b.DB.Settings(coretest.Guild).Lockdown != nil {
		t.Errorf("@everyone: %v, not %v", perms, role.Permissions)
	}
	for ch := range was {
		if !maps.Equal(was[ch], now[ch]) {
			t.Errorf("%s: %+v, not %+v", ch, now[ch], was[ch])
		}
	}
	if !slices.Equal(slices.Sorted(maps.Keys(was)), slices.Sorted(maps.Keys(now))) {
		t.Error("other channels were changed")
	}
}
