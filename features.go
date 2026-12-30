package main

import (
	"potatobot/internal/core"
	"potatobot/internal/dashboard"
	"potatobot/internal/example"
	"potatobot/internal/filter"
	"potatobot/internal/moderation"
	"potatobot/internal/music"
	"potatobot/internal/ranking"
	"potatobot/internal/reminders"
	"potatobot/internal/rolemenu"
	"potatobot/internal/welcome"
)

// newFeatures is the list of everything the bot can do. To add a feature, write
// it like the ones here and put it in this list; to remove one, take it out.
//
// Messages go through the list from top to bottom: the filter comes before the
// ranking, so swearing earns no XP.
func newFeatures(b *core.Bot) (*dashboard.Dashboard, []core.Feature) {
	filter, ranking, moderation, music := filter.New(b), ranking.New(b), moderation.New(b), music.New(b)
	welcome, rolemenu := welcome.New(b), rolemenu.New(b)
	dashboard := dashboard.New(b, filter, ranking, moderation, music, welcome, rolemenu)
	return dashboard, []core.Feature{
		b.Basics(),
		dashboard.Presence.Feature(),
		filter.Feature(),
		ranking.Feature(),
		moderation.Feature(),
		music.Feature(),
		welcome.Feature(),
		rolemenu.Feature(),
		reminders.New(b).Feature(),
		dashboard.Feature(),
		example.New(b).Feature(),
	}
}
