package main

import (
	"potatobot/internal/core"
	"potatobot/internal/dashboard"
	"potatobot/internal/example"
	"potatobot/internal/filter"
	"potatobot/internal/moderation"
	"potatobot/internal/music"
	"potatobot/internal/ranking"
)

// newFeatures is the list of everything the bot can do. To add a feature, write
// it like the ones here and put it in this list; to remove one, take it out.
//
// Messages go through the list from top to bottom: the filter comes before the
// ranking, so swearing earns no XP.
func newFeatures(b *core.Bot) (*dashboard.Dashboard, []core.Feature) {
	filter, ranking, moderation, music := filter.New(b), ranking.New(b), moderation.New(b), music.New(b)
	dashboard := dashboard.New(b, filter, ranking, moderation, music)
	return dashboard, []core.Feature{
		b.Basics(),
		dashboard.Presence.Feature(),
		filter.Feature(),
		ranking.Feature(),
		moderation.Feature(),
		music.Feature(),
		dashboard.Feature(),
		example.New(b).Feature(),
	}
}
