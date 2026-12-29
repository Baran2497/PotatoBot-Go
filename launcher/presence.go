package main

// The bot's Discord presence. The settings are changed here, so that also works
// while the bot is off; a running bot is then told to read them again.

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"potatobot/internal/api"
	"potatobot/internal/presence"
)

// profileFile remembers the bot's name and picture, for the preview while it's off.
const profileFile = "data/bot_profile.json"

func (s *site) askPresence(ctx context.Context, action string, show bool) (*api.PresenceAnswer, error) {
	raw, err := s.run.ask(ctx, api.Envelope{Op: "presence", Owner: true, Request: api.Request{Action: action, On: show}})
	if err != nil {
		return nil, err
	}
	var a api.PresenceAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func readProfile() *api.Named {
	raw, err := os.ReadFile(profileFile)
	var p api.Named
	if err != nil || json.Unmarshal(raw, &p) != nil || !strings.HasPrefix(p.Icon, "https://cdn.discordapp.com/") {
		return nil
	}
	return &p
}

// presence is what the page shows: the saved settings, and what the bot is doing.
func (s *site) presence(ctx context.Context) (*api.Presence, error) {
	c, err := presence.Load(presence.File)
	if err != nil {
		return nil, err
	}
	out := &api.Presence{Status: c.Status, Activity: c.Activity.View(), Presets: []api.Preset{},
		Rotation: api.Rotation{On: c.Rotation.Enabled, Random: c.Rotation.Random, Interval: c.Rotation.Interval},
		MaxText:  presence.MaxText, MinInterval: presence.MinInterval, MaxInterval: presence.MaxInterval}
	for _, p := range c.Presets {
		out.Presets = append(out.Presets, api.Preset{ID: p.ID, Name: p.Name, On: p.Enabled, Activity: p.View()})
	}
	for _, v := range presence.Variables {
		out.Variables = append(out.Variables, api.Variable(v))
	}
	saved := readProfile()
	if a, err := s.askPresence(ctx, "state", false); err == nil {
		out.Now = a.Now
		if a.Bot != nil && (saved == nil || *saved != *a.Bot) {
			saved = a.Bot
			b, _ := json.Marshal(saved)
			_ = os.WriteFile(profileFile, b, 0o600)
		}
	}
	out.Bot = saved
	return out, nil
}

func (s *site) changePresence(ctx context.Context, q api.Request) (any, error) {
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	defer s.run.changed()
	switch q.Action {
	case "next", "pause", "resume": // only matters while it's running
		a, err := s.askPresence(ctx, q.Action, false)
		if err != nil {
			return nil, err
		}
		return api.Reply{Text: a.Text}, nil
	}
	c, err := presence.Load(presence.File)
	if err != nil {
		return nil, err
	}
	text, err := c.Change(q)
	if err != nil {
		return nil, err
	}
	if err := presence.Save(presence.File, c); err != nil {
		return nil, err
	}
	show := q.Action == "apply" || q.Action == "clear" || q.Action == "reset"
	a, err := s.askPresence(ctx, "reload", show)
	switch {
	case err != nil && (show || q.Action == "rotate"):
		text += " The bot uses it when it's online."
	case err == nil && q.Action == "apply":
		text = "Presence saved and applied."
		if c.Rotation.Enabled && a.Now != nil && !a.Now.Paused {
			text += " The rotation continues after the usual wait."
		}
	}
	return api.Reply{Text: text}, nil
}
