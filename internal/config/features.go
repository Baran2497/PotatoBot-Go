package config

import "slices"

// Switch turns a feature on or off, in config.json under "features".
type Switch struct {
	Name  string `json:"name"` // in config.json, and in features.go
	Title string `json:"title"`
	What  string `json:"what"`
	On    bool   `json:"on"` // if config.json doesn't say
}

// Switches are the features that can be switched off. The dashboard shows them
// also while the bot isn't running, so they're described here.
var Switches = []Switch{
	{"music", "Music", "Plays songs in voice channels.", true},
	{"ranking", "Ranking", "XP and levels for chatting, with cards and a leaderboard.", true},
	{"filter", "Swear filter", "Removes swear words and warns whoever writes them.", true},
	{"moderation", "Moderation", "Kick, ban, time out, lock channels and lockdown.", true},
	{"welcome", "Welcome", "Greets new members and gives them a role.", true},
	{"roles", "Pick-your-own roles", "A message with buttons where people choose their roles.", true},
	{"reminders", "Reminders", "Sends people a message when they want one, with /remind.", true},
	{"dashboard", "Dashboard for members", "Lets members control the music from their browser, with a link from /panel.", true},
	{"example", "Example", "A dice with /roll: a small feature to copy for your own.", false},
}

// On tells whether a feature is switched on.
func (c *Config) On(feature string) bool {
	if on, ok := c.Features[feature]; ok {
		return on
	}
	i := slices.IndexFunc(Switches, func(s Switch) bool { return s.Name == feature })
	return i >= 0 && Switches[i].On
}

// Brand is what makes the bot yours: "brand" in config.json. Its colour is
// "embedcolor".
type Brand struct {
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	Link  string `json:"link"` // your bot's website or source code
	Fact  string `json:"fact"` // what /facts says
}

var defaultBrand = Brand{Name: "PotatoBot", Emoji: "🥔", Link: "https://github.com/Baran2497/PotatoBot-Go", Fact: "Cam Loves Candy"}
