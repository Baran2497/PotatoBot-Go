package reminders

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

const alice = snowflake.ID(coretest.Member)

func rows(t *testing.T, b *core.Bot) (n int) {
	t.Helper()
	if err := b.DB.Load("reminders", func(string, string) { n++ }); err != nil {
		t.Fatal(err)
	}
	return n
}

// late puts a reminder in the database that was due while the bot was off.
func late(t *testing.T, b *core.Bot, channel snowflake.ID, text string) reminder {
	t.Helper()
	r := reminder{ID: snowflake.New(time.Now()), User: alice, Number: 1, Guild: coretest.Guild, Channel: channel, Text: text, At: time.Now().Add(-time.Hour)}
	v, _ := json.Marshal(r)
	if err := b.DB.Put("reminders", r.ID.String(), string(v)); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestParseWhen(t *testing.T) {
	for in, want := range map[string]time.Duration{"10m": 10 * time.Minute, "2h": 2 * time.Hour, "3d": 72 * time.Hour, " 1D 12h": 36 * time.Hour, "365d": longest, "1m": time.Minute,
		"": 0, "0m": 0, "366d": 0, "365d1m": 0, "10": 0, "-5m": 0, "5s": 0, "1.5h": 0, "tomorrow": 0, "10m!": 0, "9999999m": 0, "99999999999999999999d": 0} {
		if got, err := parseWhen(in); got != want || (err != nil) != (want == 0) {
			t.Errorf("%q: %v, %v", in, got, err)
		}
	}
}

func TestRemindCommand(t *testing.T) {
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	run := func(by snowflake.ID, want, command string, opts ...any) {
		t.Helper()
		time.Sleep(2 * time.Millisecond) // Discord gives every command its own id
		got := coretest.Slash(t, b, calls, by, command, opts...)
		if !strings.Contains(got, want) || !strings.Contains(got, `"flags":64`) || strings.Contains(got, "/messages") {
			t.Errorf("/%s %v: not private, or no %q in\n%s", command, opts, want, got)
		}
	}
	run(alice, "You have no reminders", "remind list")
	run(alice, "don't understand that time", "remind me", "when", "soon", "text", "x")
	run(alice, "between 1 and 900", "remind me", "when", "1h", "text", "  ")
	run(alice, "between 1 and 900", "remind me", "when", "1h", "text", strings.Repeat("ä", 901))
	run(alice, "(Reminder #1)", "remind me", "when", "2h", "text", "[tea](https://x.test)")
	run(alice, "(Reminder #2)", "remind me", "when", "1h", "text", "cake")
	run(alice, "cake\\n**#1**", "remind list") // the next one first

	// other people's
	run(coretest.Owner, "You have no reminders", "remind list")
	run(coretest.Owner, "don't have a reminder #1", "remind delete", "number", 1)
	run(alice, "Deleted reminder #1", "remind delete", "number", 1)
	run(alice, "don't have a reminder #1", "remind delete", "number", 1)

	for i := 1; i < maxEach; i++ {
		run(alice, "Reminder #", "remind me", "when", "3d", "text", fmt.Sprint(i))
	}
	run(alice, "10 reminders already", "remind me", "when", "3d", "text", "one more")
	run(coretest.Owner, "(Reminder #1)", "remind me", "when", "3d", "text", "mine")
	if n := rows(t, b); n != maxEach+1 {
		t.Errorf("%d saved", n)
	}
	if again := New(b); len(again.of(alice)) != maxEach || len(again.of(coretest.Owner)) != 1 {
		t.Error("not there after a restart")
	}
}

// After a restart, a late one is sent once, as a private message.
func TestLateReminder(t *testing.T) {
	b, calls := coretest.Discord(t)
	r := late(t, b, coretest.Channel, "tea @everyone")
	if err := b.DB.Put("reminders", "7", "{broken"); err != nil {
		t.Fatal(err)
	}
	for range 2 { // two starts
		f := New(b).Feature()
		ready := func() { f.Events[0].OnEvent(&events.Ready{GenericEvent: events.NewGenericEvent(b.Client, 0, 0)}) }
		ready()
		ready() // reconnected
		for end := time.Now().Add(5 * time.Second); rows(t, b) > 1 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		f.Stop()
	}
	got := strings.Join(calls(), "\n")
	if strings.Count(got, "/messages") != 1 || !strings.Contains(got, fmt.Sprintf("POST /channels/%d/messages", coretest.DM)) || !strings.Contains(got, "tea @everyone") ||
		!strings.Contains(got, `"enforce_nonce":true`) || !strings.Contains(got, r.ID.String()) || rows(t, b) != 1 {
		t.Errorf("sent:\n%s", got)
	}
}

// A new one that's due before the others is sent on time.
func TestNewReminderWakes(t *testing.T) {
	b, calls := coretest.Discord(t)
	r := New(b)
	r.running.Go(r.run)
	defer func() { r.stop(); r.running.Wait() }()
	time.Sleep(20 * time.Millisecond) // waits for an hour now
	if _, err := r.add(reminder{ID: 1, User: alice, Text: "x"}, "1m"); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	one := r.all[1]
	one.next = time.Now().Add(50 * time.Millisecond)
	r.all[1] = one
	r.mu.Unlock()
	r.wake <- struct{}{}
	for end := time.Now().Add(5 * time.Second); len(r.of(alice)) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not sent")
		}
	}
	if got := strings.Join(calls(), "\n"); strings.Count(got, "/messages") != 1 {
		t.Errorf("sent:\n%s", got)
	}
}

// Someone who doesn't accept private messages gets it in the channel, but only if
// they can still see it, and only they are pinged.
func TestReminderInChannel(t *testing.T) {
	const hidden, thread, private = 300000000000000011, 300000000000000012, 300000000000000013
	for name, c := range map[string]struct {
		channel snowflake.ID
		change  func(b *core.Bot)
		posted  bool
	}{
		"sees it":          {channel: coretest.Channel, posted: true},
		"hidden":           {channel: hidden},
		"hidden now":       {channel: coretest.Channel, change: func(b *core.Bot) { coretest.AddRole(b, coretest.Guild, "@everyone", 0, 0) }},
		"deleted":          {channel: 300000000000000099},
		"other server":     {channel: coretest.FarChannel},
		"a thread":         {channel: thread, posted: true},
		"a private thread": {channel: private},
		"a quiet thread": {channel: thread, posted: true, change: func(b *core.Bot) {
			coretest.AddRole(b, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages)
		}},
		"read-only now": {channel: coretest.Channel, posted: true, change: func(b *core.Bot) { coretest.AddRole(b, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel) }},
	} {
		t.Run(name, func(t *testing.T) {
			b, calls := coretest.Discord(t)
			b.Cfg.Features = map[string]bool{"filter": true}
			coretest.AddRole(b, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages|discord.PermissionSendMessagesInThreads)
			coretest.AddChannel(t, b, coretest.Guild, hidden, "hidden", fmt.Sprintf(`{"id":"%d","type":0,"allow":"0","deny":"%d"}`, coretest.Guild, discord.PermissionViewChannel))
			for id, kind := range map[int]int{thread: 11, private: 12} {
				var th discord.GuildThread
				if err := json.Unmarshal(fmt.Appendf(nil, `{"id":"%d","guild_id":"%d","parent_id":"%d","type":%d,"name":"t","thread_metadata":{}}`, id, coretest.Guild, coretest.Channel, kind), &th); err != nil {
					t.Fatal(err)
				}
				b.Client.Caches.AddChannel(th)
			}
			if c.change != nil {
				c.change(b)
			}
			b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.FilterBlock = []string{"turnip"} })
			coretest.Answer(b, func(call string) (int, string) {
				if call == fmt.Sprintf("POST /channels/%d/messages", coretest.DM) {
					return 403, `{"code":50007,"message":"Cannot send messages to this user"}`
				}
				return 0, ""
			})
			r := New(b)
			r.handle(late(t, b, c.channel, "@everyone <@200000000000000002> turnip [x](https://x.test)"))
			got := strings.Join(calls(), "\n")
			if posted := strings.Contains(got, fmt.Sprintf("POST /channels/%d/messages", c.channel)); posted != c.posted || rows(t, b) != 0 {
				t.Errorf("posted: %v, left: %d\n%s", posted, rows(t, b), got)
			}
			if text := strings.Contains(got, "x.test"); c.posted && text != (name != "read-only now" && name != "a quiet thread") {
				t.Errorf("with the text: %v\n%s", text, got)
			}
			if c.posted && (!strings.Contains(got, fmt.Sprintf(`"users":["%d"]`, alice)) || strings.Contains(got, "turnip") || strings.Contains(got, "[x](") || strings.Contains(got, `"everyone"]`)) {
				t.Errorf("message: %s", got)
			}
		})
	}
}

// Discord is down: it's kept and tried again, and a bot that stops keeps it too.
func TestReminderLater(t *testing.T) {
	b, calls := coretest.Discord(t)
	var down atomic.Bool
	down.Store(true)
	coretest.Answer(b, func(call string) (int, string) {
		if down.Load() {
			return 500, `{}`
		}
		return 0, ""
	})
	one := late(t, b, coretest.Channel, "tea")
	r := New(b)
	r.handle(r.all[one.ID])
	kept := r.all[one.ID]
	if left := time.Until(kept.next); rows(t, b) != 1 || left < 50*time.Second || left > retry || kept.tries != 1 {
		t.Errorf("not kept: %+v", kept)
	}
	down.Store(false)
	r.handle(kept)
	if got := strings.Join(calls(), "\n"); strings.Count(got, "/messages") != 1 || rows(t, b) != 0 || len(r.all) != 0 {
		t.Errorf("then:\n%s", got)
	}

	one = late(t, b, coretest.Channel, "tea")
	r = New(b)
	r.stop()
	r.handle(r.all[one.ID])
	if rows(t, b) != 1 || len(calls()) != 0 {
		t.Error("a stopping bot lost it")
	}
}
