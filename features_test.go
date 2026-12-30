package main

import (
	"slices"
	"testing"

	"github.com/disgoorg/disgo/gateway"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/coretest"
)

// A feature that's off has no commands, doesn't see messages and needs nothing
// from Discord.
func TestSwitches(t *testing.T) {
	b, calls := coretest.Discord(t)
	names := func() (out []string) {
		for n := range b.Commands {
			out = append(out, n)
		}
		slices.Sort(out)
		return out
	}
	newApp(b)
	all := names()
	b.Cfg.Features = map[string]bool{}
	_, features := newFeatures(b)
	for _, s := range config.Switches {
		if !slices.ContainsFunc(features, func(f core.Feature) bool { return f.Name == s.Name }) {
			t.Errorf("the switch %q belongs to no feature in features.go", s.Name)
		}
		b.Cfg.Features[s.Name] = false
	}
	for _, f := range features {
		if f.Name != "" && !slices.ContainsFunc(config.Switches, func(s config.Switch) bool { return s.Name == f.Name }) {
			t.Errorf("the feature %q isn't in config.Switches", f.Name)
		}
	}
	newApp(b)
	if got := names(); !slices.Equal(got, []string{"facts", "help", "ping", "staff"}) {
		t.Errorf("commands with everything off: %v", got)
	}
	if b.Intents()&(gateway.IntentMessageContent|gateway.IntentGuildVoiceStates) != 0 {
		t.Error("asks Discord for things it doesn't use")
	}
	b.HandleMessage(coretest.Guild, message("fuck"), false)
	if c := calls(); len(c) > 0 || b.DB.RankPosition(coretest.Guild, coretest.Member) != 0 {
		t.Errorf("did something with a message: %v", c)
	}

	// each on its own: exactly its commands are gone
	for off, commands := range map[string][]string{
		"music":      {"leave", "nowplaying", "pause", "play", "playlist", "queue", "remove", "resume", "shuffle", "skip", "stop", "volume"},
		"ranking":    {"leaderboard", "level", "rank"},
		"filter":     {"filter"},
		"moderation": {"lockdown", "mod"},
		"dashboard":  {"panel"},
		"welcome":    nil,
		"roles":      nil,
		"reminders":  {"remind"},
		"example":    nil, // already off
	} {
		b.Cfg.Features = map[string]bool{off: false}
		newApp(b)
		want := slices.DeleteFunc(slices.Clone(all), func(n string) bool { return slices.Contains(commands, n) })
		if got := names(); !slices.Equal(got, want) || len(want) != len(all)-len(commands) {
			t.Errorf("commands without %s: %v", off, got)
		}
		if voice := b.Intents()&gateway.IntentGuildVoiceStates != 0; voice != (off != "music") {
			t.Errorf("without %s: listens to voice channels: %v", off, voice)
		}
	}

	b.Cfg.Features = map[string]bool{"filter": false}
	newApp(b)
	b.HandleMessage(coretest.Guild, message("fuck"), false)
	if b.DB.RankPosition(coretest.Guild, coretest.Member) != 1 {
		t.Error("no XP for a message the filter would have stopped")
	}
}
