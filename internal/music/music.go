// Package music plays songs in voice channels.
package music

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
)

// Music plays songs in voice channels.
type Music struct {
	*core.Bot
	songs       *finder
	lists       *blacklists
	saved       *playlists
	startStream func(find func(ctx context.Context, again bool) (source, error)) *Stream // replaced in tests

	playersMu sync.Mutex
	players   map[snowflake.ID]*Player
}

func New(b *core.Bot) *Music {
	return &Music{Bot: b, songs: newFinder(), lists: loadBlacklists(b.DB), saved: loadPlaylists(b.DB), startStream: StartStream, players: map[snowflake.ID]*Player{}}
}

func (b *Music) Feature() core.Feature {
	answer := func(f func(guild snowflake.ID) (string, error)) func(*core.Ctx) {
		return func(c *core.Ctx) { c.Result(f(c.Guild)) }
	}
	showQueue := func(c *core.Ctx) { c.Send(core.Reply{Embeds: []discord.Embed{b.QueueEmbed(c.Guild)}}) }
	return core.Feature{
		Name:    "music",
		Intents: gateway.IntentGuildVoiceStates,
		Commands: []core.Command{
			core.Cmd("play", "Play a song — a name, or a YouTube / SoundCloud / Spotify link", b.play, core.OptStr("song", "Song name or link", true)),
			core.Cmd("skip", "Skip the current song", answer(b.Skip)),
			core.Cmd("pause", "Pause the music", answer(b.Pause)),
			core.Cmd("resume", "Resume the music", answer(b.Resume)),
			core.Cmd("stop", "Stop the music and clear the queue", answer(b.Stop)),
			core.Cmd("shuffle", "Shuffle the queue", answer(b.Shuffle)),
			core.Cmd("leave", "Make the bot leave the voice channel", answer(b.Leave)),
			core.Cmd("queue", "Show the queue", showQueue),
			core.Cmd("nowplaying", "Show what's playing", showQueue),
			core.Cmd("volume", "Change the volume (100 = original quality)", func(c *core.Ctx) { c.Result(b.SetVolume(c.Guild, c.Data.Int("percent"))) },
				core.OptInt("percent", "0 to 200", true, 0, 200)),
			core.Cmd("remove", "Remove a song from the queue", func(c *core.Ctx) { c.Result(b.Remove(c.Guild, c.Data.Int("number"))) },
				core.OptInt("number", "Its number in /queue", true, 1, 0)),
			playlistCommand(b.playlist),
		},
		Help: map[string][]string{
			"Music 🎶": {
				"`/play <song or link>` — YouTube, SoundCloud, Spotify and more",
				"`/skip` `/pause` `/resume` `/stop` `/shuffle` `/leave`",
				"`/queue` `/nowplaying` `/remove <number>` `/volume <0-200>`",
				"`/playlist save` `play` `list` `delete` — keep the queue for later",
			},
		},
		Events: []bot.EventListener{bot.NewListenerFunc(b.handleVoiceState), bot.NewListenerFunc(b.suggestPlaylists)},
		Stop: func() {
			for _, p := range b.allPlayers() {
				b.disconnect(p.guild)
			}
			b.songs.close()
		},
	}
}

func (b *Music) play(c *core.Ctx) {
	asked := time.Now()
	c.Working("🔎 Searching…") // looking a song up can take a few seconds
	log.Printf("play: acknowledged in %.2fs", time.Since(asked).Seconds())
	c.Result(b.Play(c.Guild, c.User.ID, nameOf(c), c.Channel, 0, c.Data.String("song")))
}

func nameOf(c *core.Ctx) string {
	if m := c.Event.Member(); m != nil {
		return core.MemberName(m.Member)
	}
	return core.GlobalOrUsername(c.User)
}

// Counts: how many voice channels it's in, and how many of those have songs.
func (b *Music) Counts() (voice, playing int) {
	for _, p := range b.allPlayers() {
		p.mu.Lock()
		if p.conn != nil {
			voice++
		}
		if len(p.queue) > 0 {
			playing++
		}
		p.mu.Unlock()
	}
	return voice, playing
}
