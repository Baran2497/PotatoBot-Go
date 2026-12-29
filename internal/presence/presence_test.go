package presence

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"potatobot/internal/api"
)

func TestStreamURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.twitch.tv/potato":             "https://www.twitch.tv/potato",
		"twitch.tv/potato":                         "https://www.twitch.tv/potato",
		"http://m.twitch.tv/potato#x":              "https://www.twitch.tv/potato",
		"https://youtube.com/watch?v=dQw4w9WgXcQ":  "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/@potato/live":     "https://www.youtube.com/@potato/live",
		" https://youtu.be/dQw4w9WgXcQ?si=abc  \n": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	} {
		if got, err := StreamURL(in); err != nil || got != want {
			t.Errorf("%q -> %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "potato", "https://twitch.tv", "https://twitch.tv/", "https://youtube.com/watch", "https://youtu.be/", "https://kick.com/potato",
		"https://twitch.tv.evil.example/potato", "https://eviltwitch.tv/potato", "https://twitch.tv@evil.example/potato", "https://user@twitch.tv/potato",
		"javascript://twitch.tv/%0aalert(1)", "ftp://twitch.tv/potato", "https://twitch.tv:8080/potato", "https://twitch.tv/" + strings.Repeat("a", 500)} {
		if got, err := StreamURL(in); err == nil {
			t.Errorf("accepted %q as %q", in, got)
		}
	}
}

func TestResolve(t *testing.T) {
	v := map[string]string{"servers": "3", "members": "1,234", "ping": "42"}
	for in, want := range map[string]string{
		"Watching over {members} members": "Watching over 1,234 members",
		"🥔 PotatoBot | {PING}ms":          "🥔 PotatoBot | 42ms",
		"{servers}{servers} {nope} {}":    "33 {nope} {}",
		"{{servers}}":                     "{3}",
		"no variables":                    "no variables",
	} {
		if got := Resolve(in, v); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
	if got := Resolve(strings.Repeat("🥔", 60)+"{members}{members}", v); length(got) > MaxText || !strings.HasSuffix(got, "…") {
		t.Errorf("too long: %q", got)
	}
	if !Uses("a {Ping}", "ping") || Uses("ping {servers}", "ping") {
		t.Error("Uses")
	}
}

func change(t *testing.T, c *Config, r api.Request) string {
	t.Helper()
	text, err := c.Change(r)
	if err != nil {
		t.Fatalf("%+v: %v", r, err)
	}
	return text
}

func names(c Config) string {
	var out []string
	for _, p := range c.Presets {
		out = append(out, p.Name)
	}
	return strings.Join(out, ",")
}

func TestChangesAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "presence.json")
	c, err := Load(path)
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("no file: %+v %v", c, err)
	}
	change(t, &c, api.Request{Action: "apply", Status: "dnd", Kind: Streaming, Text: "  Potato   TV ", Link: "twitch.tv/potato"})
	change(t, &c, api.Request{Action: "preset", Name: "A", Kind: Playing, Text: "Minecraft", Link: "ignored"})
	change(t, &c, api.Request{Action: "preset", Kind: Custom, Text: "Helping people 🥔"})
	change(t, &c, api.Request{Action: "preset", Name: "C", Kind: None})
	a := c.Presets[0].ID
	change(t, &c, api.Request{Action: "duplicate", Entry: a})
	if names(c) != "A,A (copy),Helping people 🥔,C" || c.Presets[1].ID == a || c.Presets[0].URL != "" {
		t.Errorf("%+v", c.Presets)
	}
	change(t, &c, api.Request{Action: "move", Entry: a, By: 1})
	change(t, &c, api.Request{Action: "enable", Entry: a, On: false})
	change(t, &c, api.Request{Action: "preset", Entry: a, Name: "B", Kind: Watching, Text: "{members} members"})
	change(t, &c, api.Request{Action: "delete", Entry: c.Presets[3].ID})
	change(t, &c, api.Request{Action: "rotation", Random: true, Interval: 90})
	change(t, &c, api.Request{Action: "rotate", On: true})
	if names(c) != "A (copy),B,Helping people 🥔" || c.Presets[1].Enabled || c.Presets[1].ID != a {
		t.Errorf("%+v", c.Presets)
	}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil || !reflect.DeepEqual(again, c) {
		t.Errorf("saved %+v\nloaded %+v %v", c, again, err)
	}
	if again.Activity != (Activity{Streaming, "Potato TV", "https://www.twitch.tv/potato"}) || again.Status != "dnd" || again.Rotation != (Rotation{true, true, 90}) {
		t.Errorf("%+v", again)
	}

	before := again
	for _, r := range []api.Request{{Action: "apply", Status: "away", Kind: None}, {Action: "apply", Status: "online", Kind: "dancing", Text: "x"}, {Action: "apply", Status: "online", Kind: Playing, Text: " \u200b "},
		{Action: "apply", Status: "online", Kind: Playing, Text: strings.Repeat("a", 129)}, {Action: "apply", Status: "online", Kind: Streaming, Text: "x", Link: "https://kick.com/x"},
		{Action: "apply", Status: "online", Kind: Streaming, Text: "x"}, {Action: "preset", Entry: "nope", Kind: None}, {Action: "delete", Entry: "nope"}, {Action: "delete"},
		{Action: "move", Entry: c.Presets[0].ID, By: -1}, {Action: "move", Entry: a, By: 5}, {Action: "preset", Name: strings.Repeat("n", 51), Kind: None},
		{Action: "rotation", Interval: MinInterval - 1}, {Action: "rotation", Interval: MaxInterval + 1}, {Action: "explode"}} {
		if _, err := again.Change(r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if !reflect.DeepEqual(again, before) {
		t.Error("a refused change changed something")
	}
	change(t, &again, api.Request{Action: "clear"})
	if again.Activity.Type != None || again.Rotation.Enabled || again.Status != "dnd" {
		t.Errorf("clear: %+v", again)
	}
	change(t, &again, api.Request{Action: "reset"})
	if again.Status != "online" || again.Rotation != Default().Rotation || len(again.Presets) != 3 {
		t.Errorf("reset: %+v", again)
	}
	for len(again.Presets) < maxPresets {
		change(t, &again, api.Request{Action: "preset", Kind: None})
	}
	if _, err := again.Change(api.Request{Action: "preset", Kind: None}); err == nil {
		t.Error("too many presets")
	}
	d := Default()
	if _, err := d.Change(api.Request{Action: "rotate", On: true}); err == nil {
		t.Error("rotation without presets")
	}
}

func TestDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	for _, js := range []string{"{broken", `{"status":"away"}`, `{"activity":{"type":"streaming","text":"x","url":"https://evil.example/"}}`, `{"rotation":{"interval":1}}`} {
		_ = os.WriteFile(path, []byte(js), 0o600)
		if c, err := Load(path); err == nil || !reflect.DeepEqual(c, Default()) {
			t.Errorf("%s: %+v %v", js, c, err)
		}
	}
}
