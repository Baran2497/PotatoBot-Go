package music

// Saved playlists: /playlist. They belong to a person, not to a server. The only
// way in is the id of whoever uses the command, so nobody can reach another
// person's.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const (
	maxPlaylists     = 20 // for each person
	maxPlaylistSongs = 100
	maxPlaylistName  = 50
)

// playlist is a row of the table: key "<user>-<name in small letters>".
type playlist struct {
	Name  string      `json:"name"`
	Songs []savedSong `json:"songs"`
}

// savedSong is what a song's page says about it. Where its sound is changes all the
// time, so that's looked up again when it plays.
type savedSong struct {
	Title    string  `json:"title"`
	Artist   *string `json:"artist"`
	Link     string  `json:"link"`
	Duration *uint64 `json:"duration"`
	Search   string  `json:"search"`   // Spotify: what to look for on YouTube
	SiteKey  string  `json:"siteKey"`  // these three are for the blacklist
	AltTitle string  `json:"altTitle"` //
	Partial  bool    `json:"partial"`
}

type playlists struct {
	db  *storage.DB
	mu  sync.Mutex
	all map[string]playlist // by key
}

func playlistKey(user snowflake.ID, name string) string {
	return user.String() + "-" + strings.ToLower(name)
}

func loadPlaylists(db *storage.DB) *playlists {
	l := &playlists{db: db, all: map[string]playlist{}}
	if db == nil {
		return l
	}
	err := db.Load("playlists", func(k, v string) {
		var p playlist
		if json.Unmarshal([]byte(v), &p) != nil {
			log.Print("Skipping an unreadable playlist")
			return
		}
		l.all[k] = p
	})
	if err != nil {
		log.Printf("Couldn't read the playlists: %v", err)
	}
	return l
}

func (l *playlists) get(user snowflake.ID, name string) (playlist, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.all[playlistKey(user, name)]
	if !ok {
		return p, errors.New("You don't have a playlist with that name. `/playlist list` shows yours.")
	}
	return p, nil
}

// of is a person's playlists, by name.
func (l *playlists) of(user snowflake.ID) []playlist {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ofLocked(user)
}

func (l *playlists) ofLocked(user snowflake.ID) []playlist {
	var out []playlist
	for k, p := range l.all {
		if strings.HasPrefix(k, user.String()+"-") {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b playlist) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

func (l *playlists) save(user snowflake.ID, p playlist) (replaced bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := playlistKey(user, p.Name)
	if _, replaced = l.all[k]; !replaced && len(l.ofLocked(user)) >= maxPlaylists {
		return false, fmt.Errorf("You have %d playlists already, that's the most. Delete one first.", maxPlaylists)
	}
	v, _ := json.Marshal(p)
	if err := l.db.Put("playlists", k, string(v)); err != nil {
		log.Printf("Couldn't save a playlist: %v", err)
		return false, errors.New("I couldn't save that. Try it again.")
	}
	l.all[k] = p
	return replaced, nil
}

func (l *playlists) remove(user snowflake.ID, name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := playlistKey(user, name)
	if err := l.db.Delete("playlists", k); err != nil {
		log.Printf("Couldn't delete a playlist: %v", err)
		return errors.New("I couldn't delete that. Try it again.")
	}
	delete(l.all, k)
	return nil
}

/* ---------------- /playlist ---------------- */

func playlistCommand(run func(*core.Ctx)) core.Command {
	name := func(desc string, suggest bool) discord.ApplicationCommandOption {
		return discord.ApplicationCommandOptionString{Name: "name", Description: desc, Required: true, Autocomplete: suggest, MaxLength: new(maxPlaylistName)}
	}
	return core.Cmd("playlist", "Save the queue and play it again later", run,
		core.Sub("save", "Save the current song and the queue as your playlist", name("What to call it (a name you already have is replaced)", true)),
		core.Sub("play", "Play one of your playlists", name("Which one", true)),
		core.Sub("list", "Show your playlists"),
		core.Sub("delete", "Delete one of your playlists", name("Which one", true)),
	)
}

func (b *Music) playlist(c *core.Ctx) {
	name := strings.Join(strings.Fields(c.Data.String("name")), " ")
	private := func(text string, err error) {
		if err != nil {
			c.Fail(err.Error())
			return
		}
		c.Send(core.Reply{Embeds: []discord.Embed{b.Embed(text)}, Ephemeral: true})
	}
	switch c.Sub() {
	case "save":
		private(b.savePlaylist(c.Guild, c.User.ID, name))
	case "play":
		p, err := b.saved.get(c.User.ID, name)
		if err != nil {
			c.Fail(err.Error())
			return
		}
		c.Working("🔎 Getting your songs…")
		c.Result(b.enqueue(c.Guild, c.User.ID, nameOf(c), c.Channel, 0, "", p.tracks()))
	case "list":
		var lines []string
		for _, p := range b.saved.of(c.User.ID) {
			lines = append(lines, fmt.Sprintf("**%s** · %d song(s)", core.Clean(p.Name, maxPlaylistName), len(p.Songs)))
		}
		if len(lines) == 0 {
			lines = []string{"You have no playlists yet. Play some songs, then use `/playlist save`."}
		}
		private(strings.Join(lines, "\n"), nil)
	case "delete":
		p, err := b.saved.get(c.User.ID, name)
		if err == nil {
			err = b.saved.remove(c.User.ID, name)
		}
		private(fmt.Sprintf("Deleted your playlist **%s**.", core.Clean(p.Name, maxPlaylistName)), err)
	}
}

func (b *Music) savePlaylist(guild, user snowflake.ID, name string) (string, error) {
	if n := len([]rune(name)); n == 0 || n > maxPlaylistName {
		return "", fmt.Errorf("The name must have between 1 and %d characters.", maxPlaylistName)
	}
	now := b.Snapshot(guild)
	if now.Current == nil {
		return "", errors.New("Nothing is playing. Queue the songs first, then save them.")
	}
	songs := append([]TrackInfo{now.Current.TrackInfo}, now.Queue...)
	p := playlist{Name: name}
	for _, t := range songs[:min(len(songs), maxPlaylistSongs)] {
		s := savedSong{Title: t.Title, Artist: t.Artist, Link: t.URL, Duration: t.Duration, SiteKey: t.siteKey, AltTitle: t.altTitle, Partial: t.partial}
		if t.search {
			s.Search = t.source
		}
		p.Songs = append(p.Songs, s)
	}
	replaced, err := b.saved.save(user, p)
	if err != nil {
		return "", err
	}
	text := fmt.Sprintf("💾 Saved **%d** song(s) as **%s**.", len(p.Songs), core.Clean(name, maxPlaylistName))
	if replaced {
		text += " It replaced your old playlist with that name."
	}
	if left := len(songs) - len(p.Songs); left > 0 {
		text += fmt.Sprintf("\n⚠️ %d song(s) were left out: a playlist holds %d.", left, maxPlaylistSongs)
	}
	return text, nil
}

// tracks are its songs, as if they came from a link to a list.
func (p playlist) tracks() []*TrackInfo {
	out := []*TrackInfo{}
	for _, s := range p.Songs {
		t := &TrackInfo{Title: s.Title, Artist: s.Artist, URL: s.Link, Duration: s.Duration, source: s.Link, siteKey: s.SiteKey, altTitle: s.AltTitle, partial: s.Partial, saved: true}
		if s.Search != "" {
			t.source, t.search = s.Search, true
		}
		out = append(out, t)
	}
	return out
}

// suggestPlaylists shows people their own playlists while they type.
func (b *Music) suggestPlaylists(e *events.AutocompleteInteractionCreate) {
	if e.Data.CommandName != "playlist" {
		return
	}
	typed := strings.ToLower(e.Data.String("name"))
	choices := []discord.AutocompleteChoice{}
	for _, p := range b.saved.of(e.User().ID) { // at most 20, and Discord takes 25
		if strings.Contains(strings.ToLower(p.Name), typed) {
			choices = append(choices, discord.AutocompleteChoiceString{Name: p.Name, Value: p.Name})
		}
	}
	if err := e.AutocompleteResult(choices); err != nil {
		log.Printf("/playlist suggestions: %v", err)
	}
}
