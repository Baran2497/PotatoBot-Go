package moderation

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// Channels lockdown couldn't touch must not stop it from being lifted.
func TestLockdownKeepsOnlyChangedChannels(t *testing.T) {
	all := map[string]storage.SavedChannel{"done": {}, "partly": {}, "no-access": {}}
	kept := onlyChanged(all, map[string]int{"done": 2, "partly": 1})
	_, done := kept["done"]
	_, partly := kept["partly"]
	if len(kept) != 2 || !done || !partly {
		t.Errorf("kept %v", kept)
	}
}

// What went wrong is only for whoever used /mod. That it worked is for everyone,
// except for the two commands that only concern the owner.
func TestModErrorsArePrivate(t *testing.T) {
	const thinking = `ANSWER 5 {"flags":64}` // "thinking…", only for them; so is the answer that replaces it
	alice, nobody := snowflake.ID(coretest.Member), "200000000000000009"
	for _, c := range []struct {
		command string
		opts    []any
		public  bool // when it works
	}{
		{"mod kick", []any{"user", alice}, true},
		{"mod ban", []any{"user", alice}, true},
		{"mod unban", []any{"user_id", nobody}, true},
		{"mod timeout", []any{"user", alice, "minutes", 5}, true},
		{"mod untimeout", []any{"user", alice}, true},
		{"mod slowmode", []any{"seconds", 5}, true},
		{"mod lock", nil, true},
		{"mod unlock", nil, true},
		{"mod purge", []any{"amount", 3}, false},
		{"mod say", []any{"message", "hi"}, false},
	} {
		b, calls := coretest.Discord(t)
		b.Use(New(b).Feature())
		got := coretest.Slash(t, b, calls, coretest.Owner, c.command, c.opts...)
		_, after, followup := strings.Cut(got, "POST /webhooks/200000000000000001/tok ")
		if !strings.HasPrefix(got, thinking) || followup != c.public || strings.Contains(after, `"flags"`) {
			t.Errorf("/%s that worked:\n%s", c.command, got)
		}
		if c.public && !strings.Contains(got, "DELETE /webhooks/200000000000000001/tok/messages/@original") {
			t.Errorf("/%s keeps thinking:\n%s", c.command, got)
		}

		refuse(b)
		got = coretest.Slash(t, b, calls, coretest.Owner, c.command, c.opts...)
		if !strings.HasPrefix(got, thinking) || !strings.Contains(got, "❌") || strings.Contains(got, "POST /webhooks/") {
			t.Errorf("/%s that failed:\n%s", c.command, got)
		}
	}
	b, calls := coretest.Discord(t)
	b.Use(New(b).Feature())
	if got := coretest.Slash(t, b, calls, coretest.Owner, "mod ban", "user", snowflake.ID(coretest.Owner)); !strings.HasPrefix(got, thinking) ||
		!strings.Contains(got, "bot owner") || strings.Contains(got, "POST /webhooks/") {
		t.Errorf("/mod ban on the owner:\n%s", got)
	}
}

// refuse lets Discord say no to everything except answers to commands.
func refuse(b *core.Bot) {
	real := b.Client.Rest.HTTPClient().Transport
	if real == nil {
		real = http.DefaultTransport
	}
	b.Client.Rest.HTTPClient().Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/webhooks/") {
			return real.RoundTrip(r)
		}
		return &http.Response{StatusCode: 403, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(`{"code":50013,"message":"Missing Permissions"}`))}, nil
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
