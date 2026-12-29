package music

import (
	"context"
	"net/url"
	"strings"
)

func secondsApart(a, b uint64) uint64 { return max(a, b) - min(a, b) }

// coreTitle: "Bohemian Rhapsody - Remastered 2011" / "Song (feat. X)" -> "bohemian rhapsody" / "song"
func coreTitle(t string) string {
	t = strings.ToLower(t)
	t, _, _ = strings.Cut(t, " - ")
	var out strings.Builder
	depth := 0
	for _, c := range t {
		switch {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth = max(depth-1, 0)
		case depth == 0:
			out.WriteRune(c)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

// matchScore: official uploads (artist channel / Topic / VEVO) of the same
// length win; fan re-uploads (usually re-compressed) and other versions lose.
func matchScore(t *TrackInfo, wantTitle, wantArtist string, wantSecs *uint64) int {
	title := strings.ToLower(t.Title)
	want := coreTitle(wantTitle)
	channel := strings.ToLower(t.artist())
	artist, _, _ := strings.Cut(strings.ToLower(wantArtist), ",")
	ch, ar := squash(channel), squash(strings.TrimSpace(artist))
	official := strings.HasSuffix(channel, " - topic") || strings.Contains(channel, "vevo") ||
		(ar != "" && (ch == ar || ch == ar+"official" || ch == "official"+ar))

	score := 0
	if official {
		score += 60
	} else if hasWord(title, "lyrics") || hasWord(title, "lyric") {
		score -= 25
	}
	if strings.Contains(title, "official audio") {
		score += 15
	}
	if want != "" && strings.Contains(title, want) {
		score += 10
	}
	if wantSecs != nil {
		if t.Duration == nil {
			score -= 20 // live stream
		} else if diff := secondsApart(*wantSecs, *t.Duration); diff <= 3 {
			score += 25
		} else if diff <= 8 {
			score += 15
		} else if diff > 20 {
			score -= 40
		}
	}
	for _, other := range []string{"live", "remix", "cover", "sped up", "slowed", "nightcore", "8d", "karaoke",
		"instrumental", "reverb", "acoustic", "1 hour", "loop"} {
		if hasWord(title, other) && !hasWord(want, other) {
			score -= 30
		}
	}
	return score
}

// youtubeMusicSong: YouTube Music's "songs" search returns official studio recordings.
func (b *Music) youtubeMusicSong(ctx context.Context, query, wantTitle string) *TrackInfo {
	u := "https://music.youtube.com/search?q=" + url.QueryEscape(query) + "#songs"
	results, err := b.songs.find(ctx, u, 3)
	want := coreTitle(wantTitle)
	if err != nil || want == "" {
		return nil
	}
	for _, t := range results {
		if coreTitle(t.Title) == want {
			return t
		}
	}
	for _, t := range results {
		if strings.Contains(coreTitle(t.Title), want) {
			return t
		}
	}
	return nil
}

// bestMatch picks the YouTube upload to play for a Spotify song. Both searches
// run at the same time: an official same-length upload wins, else YouTube
// Music's song, else the best-scoring result. nil = nothing found.
func (b *Music) bestMatch(ctx context.Context, t *TrackInfo) *TrackInfo {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // if the first search is enough, the second one can stop
	music := make(chan *TrackInfo, 1)
	go func() { music <- b.youtubeMusicSong(ctx, t.source, t.Title) }()
	results, _ := b.songs.find(ctx, "ytsearch5:"+t.source, 5)

	var best *TrackInfo
	bestScore := -1 << 30
	for _, r := range results {
		if s := matchScore(r, t.Title, t.artist(), t.Duration); s > bestScore {
			best, bestScore = r, s
		}
	}
	if best != nil && t.Duration != nil && best.Duration != nil && secondsApart(*best.Duration, *t.Duration) <= 5 && bestScore >= 60+25 {
		return best
	}
	if song := <-music; song != nil {
		return song
	}
	if best != nil {
		return best
	}
	// one more try with the simplest search
	if one, err := b.songs.find(ctx, "ytsearch1:"+t.source, 1); err == nil && len(one) > 0 {
		return one[0]
	}
	return nil
}
