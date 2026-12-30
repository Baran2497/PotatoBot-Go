package music

// Song blacklist, separate for every server. It's managed on the dashboard
// (internal/dashboard) and enforced by the player.
//
// The rules of a server are kept in memory as one ready-made *Blacklist that is
// never changed, only replaced, so checking a song needs no lock and no disk:
// the audio loop can't be held up by it.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/disgoorg/snowflake/v2"
	"golang.org/x/text/unicode/norm"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const maxBlacklist = 2000 // per server

var errBlacklisted = errors.New("🚫 This song has been blacklisted on this server.")

// How an entry matches songs.
const (
	matchLink       = "link"         // this exact track
	matchTitle      = "title"        // every song with this title
	matchTitleBy    = "title_artist" // this title by this artist
	matchKeyword    = "keyword"      // these words anywhere in the title or artist
	platformUnknown = "Any"
)

type BlacklistEntry struct {
	ID       string    `json:"id"`
	Match    string    `json:"match"`
	Title    string    `json:"title"` // the keyword, for matchKeyword
	Artist   string    `json:"artist,omitempty"`
	Platform string    `json:"platform"`
	URL      string    `json:"url,omitempty"`
	Keys     []string  `json:"keys,omitempty"` // the track's ids, for matchLink (see linkKey)
	Reason   string    `json:"reason,omitempty"`
	Added    time.Time `json:"added"`
}

func (e BlacklistEntry) label() string {
	switch {
	case e.Match == matchKeyword:
		return "the keyword “" + e.Title + "”"
	case e.Artist != "":
		return "“" + e.Title + "” by " + e.Artist
	}
	return "“" + e.Title + "”"
}

/* ---------------- links ---------------- */

var youtubeIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// linkKey is a track's identity, the same for every way of writing its link:
// "youtube:<id>", "spotify:<id>", "soundcloud:<user>/<song>", or "url:…" for
// other sites. "" = not a link to one song (or a short link, which only the
// website can translate).
func linkKey(link string) string {
	link = strings.TrimSpace(link)
	if id, ok := strings.CutPrefix(link, "spotify:track:"); ok && id != "" {
		return "spotify:" + id
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, p := range []string{"www.", "m.", "music.", "open."} {
		host = strings.TrimPrefix(host, p)
	}
	parts := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	part := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	switch host {
	case "youtube.com", "youtube-nocookie.com", "gaming.youtube.com", "youtu.be":
		id := part(0)
		if host != "youtu.be" {
			id = u.Query().Get("v")
			switch part(0) {
			case "shorts", "embed", "live", "v", "e", "watch":
				if part(1) != "" {
					id = part(1)
				}
			}
		}
		if youtubeIDRe.MatchString(id) {
			return "youtube:" + id
		}
		return ""
	case "spotify.com":
		for i, p := range parts { // may start with intl-de/ or embed/
			if p == "track" && part(i+1) != "" {
				return "spotify:" + part(i+1)
			}
		}
		return ""
	case "soundcloud.com":
		switch part(1) {
		case "", "sets", "tracks", "albums", "likes", "reposts", "popular-tracks", "spotlight", "comments", "followers", "following":
			return ""
		}
		return "soundcloud:" + strings.ToLower(part(0)+"/"+part(1))
	case "api.soundcloud.com", "api-v2.soundcloud.com":
		if part(0) == "tracks" && part(1) != "" {
			return "soundcloud:#" + part(1)
		}
		return ""
	case "on.soundcloud.com", "soundcloud.app.goo.gl", "spotify.link":
		return ""
	}
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(k, "utm_") || k == "si" || k == "fbclid" {
			q.Del(k)
		}
	}
	key := "url:" + host + strings.TrimRight(u.EscapedPath(), "/")
	if len(q) > 0 {
		key += "?" + q.Encode() // sorted
	}
	return key
}

// entryKey is the same identity from yt-dlp's own site name and id.
func entryKey(site, id string) string {
	switch {
	case site == "Youtube" && youtubeIDRe.MatchString(id):
		return "youtube:" + id
	case site == "Soundcloud" && id != "":
		return "soundcloud:#" + id
	}
	return ""
}

func (t *TrackInfo) keys() []string {
	var out []string
	for _, k := range []string{linkKey(t.URL), t.siteKey} {
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

func platformOf(keys []string, link string) string {
	for _, k := range keys {
		switch {
		case strings.HasPrefix(k, "youtube:"):
			return "YouTube"
		case strings.HasPrefix(k, "spotify:"):
			return "Spotify"
		case strings.HasPrefix(k, "soundcloud:"):
			return "SoundCloud"
		}
	}
	if u, err := url.Parse(link); err == nil && u.Hostname() != "" {
		return strings.TrimPrefix(u.Hostname(), "www.")
	}
	return platformUnknown
}

/* ---------------- names ---------------- */

var foldNames = strings.NewReplacer("’", "'", "‘", "'", "`", "'", "“", `"`, "”", `"`, "–", "-", "—", "-",
	"ı", "i", "İ", "i") // Turkish i's: "KIRMIZI" and "kırmızı" must be the same

// normName makes titles comparable: case, spaces, and invisible or lookalike
// typographic characters don't matter.
func normName(s string) string {
	s = strings.ToLower(foldNames.Replace(norm.NFKC.String(s)))
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) { // zero-width characters
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var (
	bracketRe = regexp.MustCompile(`\s*[(\[【]([^()\[\]【】]*)[)\]】]`)
	featRe    = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring)\s.*$`)
	artistRe  = regexp.MustCompile(`\s*[,;&/]\s*|\s+(?:feat\.?|ft\.?|featuring|x)\s+`)
	topicRe   = regexp.MustCompile(`(?i)\s+-\s+topic$|\s*vevo$`)
	yearRe    = regexp.MustCompile(`^(?:19|20)\d\d$`)
	// after a dash, these alone can be the song: "The Smashing Pumpkins - 1979", "Madonna - Music"
	maybeSongRe = regexp.MustCompile(`(?i)^(?:(?:19|20)\d\d|music)$`)
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	// words uploads add to a title without it being another version of the song
	noiseWords = wordSet("official video audio music lyric lyrics visualizer visualiser hd hq uhd 4k 1080p 720p mv clip remaster remastered explicit with")
	// "Song - Live": the part after the dash isn't the title
	versionWords = wordSet("live remix acoustic instrumental cover edit radio version mix extended demo karaoke")
)

func onlyWords(s string, sets ...map[string]bool) bool {
	words := strings.FieldsFunc(normName(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		ok := yearRe.MatchString(w)
		for _, set := range sets {
			ok = ok || set[w]
		}
		if !ok {
			return false
		}
	}
	return len(words) > 0
}

// dropBrackets: "Song (Official Video) [4K Remaster]" -> "Song"
func dropBrackets(s string) string {
	return bracketRe.ReplaceAllStringFunc(s, func(m string) string {
		inner := bracketRe.FindStringSubmatch(m)[1]
		if onlyWords(inner, noiseWords) || featRe.MatchString(" "+inner+" ") {
			return ""
		}
		return m
	})
}

// cleanTitle: "Song (Official Video) [4K Remaster]" / "Song - Remastered 2011" /
// "Song (feat. X)" -> "Song". Live versions, remixes and covers keep their name.
func cleanTitle(s string) string {
	out := dropBrackets(s)
	for _, sep := range []string{" - ", " – ", " | "} {
		if i := strings.LastIndex(out, sep); i > 0 && onlyWords(out[i+len(sep):], noiseWords) {
			out = out[:i]
		}
	}
	out = strings.TrimSpace(featRe.ReplaceAllString(out+" ", ""))
	if out == "" {
		return strings.TrimSpace(s)
	}
	return out
}

// cutDash: "Artist - Song" -> "Artist", "Song".
func cutDash(s string) (string, string, bool) {
	for _, sep := range []string{" - ", " – ", " — "} {
		if a, b, ok := strings.Cut(s, sep); ok {
			a, b = strings.TrimSpace(a), strings.TrimSpace(b)
			return a, b, a != "" && b != ""
		}
	}
	return "", "", false
}

// splitTitle is cutDash, but not for "Song - Live".
func splitTitle(s string) (string, string, bool) {
	a, b, ok := cutDash(s)
	return a, b, ok && !onlyWords(b, noiseWords, versionWords)
}

// entryTitles are the names an entry's title stands for: as it was typed, and
// tidied up like the songs' titles are.
func entryTitles(title string) []string {
	clean := cleanTitle(title)
	if _, s, ok := cutDash(dropBrackets(title)); ok && maybeSongRe.MatchString(s) {
		clean = dropBrackets(title) // or "Madonna - Music" would block "Madonna"
	}
	return slices.Compact([]string{normName(title), normName(clean)})
}

func cleanArtist(s string) string { return strings.TrimSpace(topicRe.ReplaceAllString(s, "")) }

// song is the plain title and artist, e.g. for "Rick Astley - Never Gonna Give
// You Up (Official Video)", uploaded by "RickAstleyVEVO".
func (t *TrackInfo) song() (title, artist string) {
	title, artist = cleanTitle(t.Title), cleanArtist(t.artist())
	if !t.search { // Spotify already has them apart
		by := squash(artist)
		if a, s, ok := cutDash(dropBrackets(t.Title)); ok && maybeSongRe.MatchString(s) && by != "" && strings.Contains(squash(a), by) {
			return s, a
		}
		if a, s, ok := splitTitle(title); ok {
			return s, a
		}
	}
	return title, artist
}

// artistNames is a name in comparable form, first as a whole, then its parts
// ("Daft Punk, Pharrell Williams").
func artistNames(s string) []string {
	n := normName(cleanArtist(s))
	var out []string
	for _, p := range append([]string{n}, artistRe.Split(n, -1)...) {
		k := squash(p)
		if t := strings.TrimSuffix(strings.TrimPrefix(k, "official"), "official"); t != "" {
			k = t
		}
		if k == "" {
			k = strings.TrimSpace(p) // a name made of symbols only
		}
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

func sameArtist(a, b []string) bool {
	return len(a) > 0 && len(b) > 0 && (slices.Contains(a, b[0]) || slices.Contains(b, a[0]))
}

// plainWords is " the words only " for keyword matching.
func plainWords(s string) string {
	return " " + strings.Join(strings.FieldsFunc(normName(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}), " ") + " "
}

// noSpaces: scripts written without spaces between words.
func noSpaces(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai) })
}

/* ---------------- matching ---------------- */

type Blacklist struct {
	entries []BlacklistEntry
	keys    map[string]bool
	titles  map[string]bool
	songs   map[string][][]string // title -> artists
	words   []string
}

func newBlacklist(entries []BlacklistEntry) *Blacklist {
	l := &Blacklist{entries: entries, keys: map[string]bool{}, titles: map[string]bool{}, songs: map[string][][]string{}}
	for _, e := range entries {
		switch e.Match {
		case matchLink:
			for _, k := range e.Keys {
				l.keys[k] = true
			}
		case matchTitle:
			for _, t := range entryTitles(e.Title) {
				l.titles[t] = true
			}
		case matchTitleBy:
			for _, t := range entryTitles(e.Title) {
				l.songs[t] = append(l.songs[t], artistNames(e.Artist))
			}
		case matchKeyword:
			w := plainWords(e.Title)
			if noSpaces(w) {
				w = strings.TrimSpace(w)
			}
			if strings.TrimSpace(w) != "" {
				l.words = append(l.words, w)
			}
		}
	}
	return l
}

func (l *Blacklist) empty() bool { return l == nil || len(l.entries) == 0 }

// blocksName checks a title (as a whole, tidied up, and as "Artist - Song")
// against the title and title + artist entries.
func (l *Blacklist) blocksName(title, artist string, split bool) bool {
	if l.empty() || len(l.titles)+len(l.songs) == 0 {
		return false
	}
	by := artistNames(artist)
	is := func(title string, exact bool, artists ...[]string) bool {
		title = normName(title)
		if exact && l.titles[title] {
			return true
		}
		for _, want := range l.songs[title] {
			for _, a := range artists {
				if sameArtist(want, a) {
					return true
				}
			}
		}
		return false
	}
	clean := cleanTitle(title)
	if is(title, true, by) || is(clean, true, by) {
		return true
	}
	if !split {
		return false
	}
	// "Rammstein - Radio": what looks like an addition is the song, if it's on the list for this artist
	if a, s, ok := cutDash(dropBrackets(title)); ok && is(cleanTitle(s), false, artistNames(a)) {
		return true
	}
	if a, s, ok := splitTitle(clean); ok {
		return is(s, true, artistNames(a), by) || is(a, false, artistNames(s)) // some write "Song - Artist"
	}
	return false
}

// Blocks: is this song on the blacklist?
func (l *Blacklist) Blocks(t *TrackInfo) bool {
	if l.empty() || t == nil {
		return false
	}
	for _, k := range t.keys() {
		if l.keys[k] {
			return true
		}
	}
	artist := t.artist()
	names := []string{t.Title}
	if t.altTitle != "" {
		names = append(names, t.altTitle)
	}
	for _, n := range names {
		if l.blocksName(n, artist, !t.search) {
			return true
		}
	}
	if len(l.words) > 0 {
		for _, n := range append(names, artist) {
			n = plainWords(n)
			for _, w := range l.words {
				if strings.Contains(n, w) {
					return true
				}
			}
		}
	}
	return false
}

// blocksRequest checks what someone typed, to refuse obvious cases right away.
// The songs that are found are always checked too.
func (l *Blacklist) blocksRequest(q string) bool {
	if l.empty() {
		return false
	}
	if key := linkKey(q); key != "" {
		return !isPlaylistLink(q) && l.keys[key] // from a playlist, the other songs may play
	}
	return !isLink(q) && l.blocksName(q, "", true)
}

func isPlaylistLink(q string) bool {
	u, err := url.Parse(q)
	return err == nil && u.Query().Has("list")
}

/* ---------------- storage ---------------- */

// The table has one row per entry: key "<server>-<entry id>", value JSON.

type blacklists struct {
	db    *storage.DB
	mu    sync.Mutex // for changes
	lists sync.Map   // server id -> *Blacklist
}

func loadBlacklists(db *storage.DB) *blacklists {
	l := &blacklists{db: db}
	if db == nil {
		return l
	}
	all := map[uint64][]BlacklistEntry{}
	err := db.Load("blacklist", func(k, v string) {
		g, _, ok := strings.Cut(k, "-")
		id, err := strconv.ParseUint(g, 10, 64)
		var e BlacklistEntry
		if !ok || err != nil || json.Unmarshal([]byte(v), &e) != nil {
			log.Printf("Skipping unreadable blacklist entry %s", k)
			return
		}
		all[id] = append(all[id], e)
	})
	if err != nil {
		log.Printf("Couldn't read the blacklists: %v", err)
	}
	for g, entries := range all {
		slices.SortStableFunc(entries, func(a, b BlacklistEntry) int { return a.Added.Compare(b.Added) })
		l.lists.Store(g, newBlacklist(entries))
	}
	return l
}

// of is a server's rules (nil = none). Never waits.
func (l *blacklists) of(guild uint64) *Blacklist {
	if rules, ok := l.lists.Load(guild); ok {
		return rules.(*Blacklist)
	}
	return nil
}

func sameEntry(a, b BlacklistEntry) bool {
	if a.Match != b.Match {
		return false
	}
	switch a.Match {
	case matchLink:
		return slices.ContainsFunc(a.Keys, func(k string) bool { return slices.Contains(b.Keys, k) })
	case matchTitleBy:
		x, y := artistNames(a.Artist), artistNames(b.Artist)
		return sameTitle(a, b) && len(x) > 0 && len(y) > 0 && x[0] == y[0]
	case matchKeyword:
		return plainWords(a.Title) == plainWords(b.Title)
	}
	return sameTitle(a, b)
}

func sameTitle(a, b BlacklistEntry) bool {
	x, y := entryTitles(a.Title), entryTitles(b.Title)
	return x[len(x)-1] == y[len(y)-1] // the tidied up ones
}

// add saves an entry, unless the same one is already there.
func (l *blacklists) add(guild uint64, e BlacklistEntry) (BlacklistEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var old []BlacklistEntry
	if rules := l.of(guild); rules != nil {
		old = rules.entries
	}
	for _, o := range old {
		if sameEntry(o, e) {
			return e, fmt.Errorf("%s is already on the blacklist", o.label())
		}
	}
	if len(old) >= maxBlacklist {
		return e, fmt.Errorf("the blacklist is full (%d entries)", maxBlacklist)
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	e.ID, e.Added = hex.EncodeToString(id), time.Now().UTC().Truncate(time.Second)
	b, _ := json.Marshal(e)
	if err := l.db.Put("blacklist", fmt.Sprintf("%d-%s", guild, e.ID), string(b)); err != nil {
		return e, fmt.Errorf("couldn't save the blacklist: %v", err)
	}
	l.lists.Store(guild, newBlacklist(append(slices.Clone(old), e)))
	return e, nil
}

func (l *blacklists) remove(guild uint64, id string) (BlacklistEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var old []BlacklistEntry
	if rules := l.of(guild); rules != nil {
		old = rules.entries
	}
	i := slices.IndexFunc(old, func(e BlacklistEntry) bool { return e.ID == id })
	if i < 0 {
		return BlacklistEntry{}, errors.New("that isn't on the blacklist anymore")
	}
	gone := old[i]
	if err := l.db.Delete("blacklist", fmt.Sprintf("%d-%s", guild, id)); err != nil {
		return gone, fmt.Errorf("couldn't save the blacklist: %v", err)
	}
	l.lists.Store(guild, newBlacklist(slices.Delete(slices.Clone(old), i, i+1)))
	return gone, nil
}

/* ---------------- adding ---------------- */

func (b *Music) Blacklist(g snowflake.ID) *Blacklist {
	return b.lists.of(uint64(g))
}

// BlacklistEntries lists the server's blacklist, newest first.
func (b *Music) BlacklistEntries(g snowflake.ID) []BlacklistEntry {
	out := []BlacklistEntry{}
	if l := b.Blacklist(g); l != nil {
		out = append(out, l.entries...)
	}
	slices.Reverse(out)
	return out
}

func (b *Music) RemoveFromBlacklist(g snowflake.ID, id string) (string, error) {
	e, err := b.lists.remove(uint64(g), id)
	if err != nil {
		return "", err
	}
	return "Removed " + e.label() + " from the blacklist.", nil
}

// BlacklistRequest is what the dashboard sends. For songs that are playing
// or queued it already has the title, and MatchURL (the YouTube upload playing
// for a Spotify song).
type BlacklistRequest struct {
	Match, Link, Title, Artist, MatchURL, Reason string
}

func tidy(s string, n int) string { return core.Truncate(strings.Join(strings.Fields(s), " "), n) }

// BlacklistSong adds a song and takes it out of the running queue.
func (b *Music) BlacklistSong(g snowflake.ID, r BlacklistRequest) (string, error) {
	e := BlacklistEntry{Match: r.Match, Title: tidy(r.Title, 200), Artist: tidy(r.Artist, 200), Reason: tidy(r.Reason, 300), Platform: platformUnknown}
	link := trimLink(r.Link)
	if len(link) > 1000 {
		return "", errors.New("that link is too long")
	}
	note := ""
	switch r.Match {
	case matchLink:
		if link == "" {
			return "", errors.New("paste a link or a YouTube video ID first")
		}
		var err error
		if e, note, err = b.linkEntry(e, link, r.MatchURL); err != nil {
			return "", err
		}
	case matchTitle, matchTitleBy, matchKeyword:
		if normName(e.Title) == "" {
			if r.Match == matchKeyword {
				return "", errors.New("enter the keyword first")
			}
			return "", errors.New("enter the song title first")
		}
		if isLink(e.Title) {
			return "", errors.New("that's a link, so choose “Link or video ID” instead")
		}
		if r.Match == matchTitleBy && len(artistNames(e.Artist)) == 0 {
			return "", errors.New("enter the artist too")
		}
		if r.Match != matchTitleBy {
			e.Artist = ""
		}
		if r.Match == matchKeyword {
			if w := strings.TrimSpace(plainWords(e.Title)); len([]rune(w)) < 2 && !noSpaces(w) {
				return "", errors.New("a keyword needs at least 2 letters or numbers")
			}
		}
		if isLink(link) {
			e.URL = link
		}
	default:
		return "", errors.New("choose what to block")
	}
	e, err := b.lists.add(uint64(g), e)
	if err != nil {
		return "", err
	}
	text := "Blacklisted " + e.label() + "." + note
	skipped, removed := b.dropBlacklisted(g)
	switch {
	case skipped && removed > 0:
		text += fmt.Sprintf(" Skipped the current song and removed %d from the queue.", removed)
	case skipped:
		text += " Skipped the current song."
	case removed > 0:
		text += fmt.Sprintf(" Removed %d from the queue.", removed)
	}
	return text, nil
}

// linkEntry fills in an entry for one exact track.
func (b *Music) linkEntry(e BlacklistEntry, link, matchURL string) (BlacklistEntry, string, error) {
	if youtubeIDRe.MatchString(link) {
		link = "https://www.youtube.com/watch?v=" + link
	}
	if !isLink(link) && !strings.HasPrefix(link, "spotify:") {
		if link = "https://" + link; !strings.Contains(link, ".") || strings.Contains(link, " ") {
			return e, "", errors.New("that isn't a link or a YouTube video ID. To block a song by name, choose “Exact title”")
		}
	}
	key := linkKey(link)
	if id, ok := strings.CutPrefix(key, "spotify:"); ok {
		link = "https://open.spotify.com/track/" + id
	} else if id, ok := strings.CutPrefix(key, "youtube:"); ok {
		link = "https://www.youtube.com/watch?v=" + id // without its playlist
	} else if _, _, ok := spotifyRef(link); ok {
		return e, "", errors.New("that's an album or playlist. Paste the link of one song")
	}
	keys, note := []string{key, linkKey(matchURL)}, ""
	if e.Title == "" { // typed in by hand: look it up
		var tracks []*TrackInfo
		var err error
		if id, ok := strings.CutPrefix(key, "spotify:"); ok {
			tracks, err = b.spotify("track", id)
		} else if err = checkLink(link); err == nil {
			tracks, err = b.songs.find(context.Background(), link, 2)
		}
		switch {
		case len(tracks) > 1 || len(tracks) == 1 && tracks[0].partial:
			return e, "", errors.New("that's an album or playlist. Paste the link of one song")
		case err == nil && len(tracks) == 1:
			t := tracks[0]
			e.Title, link = tidy(t.Title, 200), t.URL
			if t.Artist != nil { // or keep what was typed
				e.Artist = tidy(cleanArtist(*t.Artist), 200)
			}
			keys = append(keys, t.keys()...)
		case strings.HasPrefix(key, "youtube:"), strings.HasPrefix(key, "spotify:"), strings.HasPrefix(key, "soundcloud:"):
			// removed or private songs can still be blocked: the link says which one it is
			e.Title, note = link, " (I couldn't look up its title.)"
		case err != nil:
			return e, "", fmt.Errorf("I couldn't open that link: %v", err)
		default:
			return e, "", errors.New("I couldn't find a song at that link")
		}
	}
	for _, k := range keys {
		if k != "" && !slices.Contains(e.Keys, k) {
			e.Keys = append(e.Keys, k)
		}
	}
	if len(e.Keys) == 0 {
		return e, "", errors.New("I don't know how to recognize that link again. Block the song by title instead")
	}
	e.URL, e.Platform = link, platformOf(e.Keys, link)
	return e, note, nil
}
