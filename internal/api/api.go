// Package api is the one place that says how the dashboard talks: the website
// (web/, in Rust), the program that serves it (launcher/) and the bot.
//
// The website sends every call as POST /api/<op> with a JSON body, and gets one
// of the types below back, or {"error": "..."}:
//
//	400  it didn't work, the error says why
//	401  not logged in (anymore)
//	403  logged in, but not allowed to do this
//	429  too many calls
//
// launcher/ checks who is asking. What it can't answer itself goes to the bot as
// an Envelope, one line of JSON on its standard input. The bot answers with an
// Answer on its standard output, and checks again that a member belongs to the
// server they ask about.
//
// web/src/api.rs has the same names. The tests of both sides compare them with
// web/src/samples.json. After a change here, run web/build.sh.
//
// It uses only Go's standard library, like launcher/.
package api

import (
	"encoding/json"
	"time"
)

// Access is who may use an op. Each level includes the ones before it.
type Access int

const (
	Anyone Access = iota
	Member        // logged in; the bot also checks that they're in the server
	Owner         // the bot's owner
	Local         // the owner, sitting at the computer the bot runs on
)

// Op is one thing the website can ask for.
type Op struct {
	Access Access
	Bot    bool   // answered by the bot, so only while it's online
	Part   string // the feature it belongs to (config.Switches); off = refused
	Answer any    // an example of what comes back; nil = a Reply
}

// Ops is everything the website can ask for.
var Ops = map[string]Op{
	"hello":      {Access: Anyone, Answer: Hello{}},
	"login":      {Access: Anyone}, // Code
	"logout":     {Access: Member},
	"live":       {Access: Member, Answer: Live{}}, // takes a Watch; waits until something changes
	"logout_all": {Access: Owner},                  // everyone else
	"start":      {Access: Owner},
	"stop":       {Access: Owner},
	"setup":      {Access: Owner, Answer: Setup{}},
	"save":       {Access: Owner}, // takes a Change; the token and owner need Local
	"presence":   {Access: Owner},
	"install":    {Access: Local},
	"quit":       {Access: Local},

	"servers": {Access: Member, Bot: true, Answer: []Named{}},               // the ones you may manage; Note = the song that's playing
	"music":   {Access: Member, Bot: true, Part: "music", Answer: Player{}}, // Live has it too
	"player":  {Access: Member, Bot: true, Part: "music"},                   // Action: skip, pause, resume, stop, leave, shuffle, volume, remove
	"play":    {Access: Member, Bot: true, Part: "music"},                   // Text, Channel ("" = where you are)
	"search":  {Access: Member, Bot: true, Part: "music", Answer: []Song{}}, // Text

	"server":     {Access: Owner, Bot: true, Answer: Server{}},
	"members":    {Access: Owner, Bot: true, Answer: Members{}},                     // Text = name or id
	"member":     {Access: Owner, Bot: true, Answer: Person{}},                      // User
	"rank":       {Access: Owner, Bot: true, Part: "ranking"},                       // User, Action; the Reply has After
	"serverrank": {Access: Owner, Bot: true, Part: "ranking"},                       // Action: serverxp, giverandom, registerall, resetall
	"mod":        {Access: Owner, Bot: true, Part: "moderation"},                    // Action: kick, ban, unban, timeout, untimeout, say, lock, unlock, slowmode, purge
	"bans":       {Access: Owner, Bot: true, Part: "moderation", Answer: []Named{}}, // Note = the reason
	"lockdown":   {Access: Owner, Bot: true, Part: "moderation"},                    // On
	"filter":     {Access: Owner, Bot: true, Part: "filter"},                        // Action: block, allow, remove; Text
	"warnings":   {Access: Owner, Bot: true, Part: "filter"},                        // clears User's
	"staff":      {Access: Owner, Bot: true},                                        // Action: add, remove (Entry = a role's id), log (Channel, "" = off)
	"reward":     {Access: Owner, Bot: true, Part: "ranking"},                       // Entry = a role's id, Level (0 = not a reward anymore)
	"welcome":    {Access: Owner, Bot: true, Part: "welcome"},                       // Action: message (On, Channel, Text), role (Entry, "" = none)
	"rolemenu":   {Access: Owner, Bot: true, Part: "roles"},                         // Action: save (Channel, Text, Roles), remove
	"blacklist":  {Access: Owner, Bot: true, Part: "music"},                         // Action: list -> []Blocked; add, remove
}

// Request is the body of most calls. Each op uses a few of these.
type Request struct {
	Code       string   `json:"code,omitempty"` // login
	Guild      string   `json:"guild,omitempty"`
	User       string   `json:"user,omitempty"`
	Channel    string   `json:"channel,omitempty"`
	Action     string   `json:"action,omitempty"`
	Text       string   `json:"text,omitempty"` // a song, message, word, search or activity
	Reason     string   `json:"reason,omitempty"`
	Amount     int      `json:"amount,omitempty"` // also minutes, seconds, a volume or a place in the queue
	Level      int      `json:"level,omitempty"`
	XP         int      `json:"xp,omitempty"`
	Multiplier float64  `json:"multiplier,omitempty"`
	On         bool     `json:"on,omitempty"`
	KeepXP     bool     `json:"keep_xp,omitempty"`
	Roles      []string `json:"roles,omitempty"` // ids
	// blacklist
	Entry    string `json:"entry,omitempty"` // also a preset or role
	Match    string `json:"match,omitempty"` // link, title, title_artist or keyword
	Link     string `json:"link,omitempty"`  // also a stream
	MatchURL string `json:"match_url,omitempty"`
	Title    string `json:"title,omitempty"`
	Artist   string `json:"artist,omitempty"`
	// presence
	Status   string `json:"status,omitempty"`
	Kind     string `json:"kind,omitempty"` // playing, watching...
	Name     string `json:"name,omitempty"`
	By       int    `json:"by,omitempty"` // -1 = up, 1 = down
	Random   bool   `json:"random,omitempty"`
	Interval int    `json:"interval,omitempty"` // seconds
}

// Reply is the answer to something that was done.
type Reply struct {
	Text  string `json:"text"`
	After *Rank  `json:"after"` // rank: how it is now
}

// Hello is what the page needs before it knows who you are.
type Hello struct {
	Name         string `json:"name"`
	Emoji        string `json:"emoji"`
	Link         string `json:"link"`
	DiscordLogin bool   `json:"discord_login"` // is "Log in with Discord" set up?
	Me           *Me    `json:"me"`            // nil = not logged in
}

// Me is who's logged in.
type Me struct {
	Name  string `json:"name"`
	Guild string `json:"guild"` // the server to show first
	Owner bool   `json:"owner"`
	Local bool   `json:"local"`
}

/* ---------------- live ---------------- */

// Watch is what a page wants to be told about. The answer comes when something
// differs from Seen, or after a while without a difference.
type Watch struct {
	Guild    string `json:"guild"`
	Music    bool   `json:"music"`
	Presence bool   `json:"presence"` // owner
	Log      *int   `json:"log"`      // owner: the first line to send
	Seen     Seen   `json:"seen"`
}

// Seen marks what the page already has. The page only sends it back.
type Seen struct {
	Status   string `json:"status"`
	Music    string `json:"music"`
	Presence string `json:"presence"`
}

// Live has what's new; nil = nothing new.
type Live struct {
	Status   *Status   `json:"status"`
	Music    *Player   `json:"music"`
	Presence *Presence `json:"presence"`
	Log      []string  `json:"log"`
	LogNext  int       `json:"log_next"`
	Seen     Seen      `json:"seen"`
}

type Status struct {
	State    string          `json:"state"`    // stopped, installing, building, starting, online or restarting
	Note     string          `json:"note"`     // owner: why it stopped, if something went wrong
	Address  string          `json:"address"`  // owner: the dashboard on the internet, "" = only on this computer
	Features map[string]bool `json:"features"` // which parts of the bot are switched on
}

type Player struct {
	Channel  string  `json:"channel"`  // the voice channel the bot is in, "" = none
	Yours    bool    `json:"yours"`    // you're in a voice channel yourself
	Channels []Voice `json:"channels"` // to choose from
	Current  *Song   `json:"current"`
	Queue    []Song  `json:"queue"`
	Volume   int     `json:"volume"`
	Paused   bool    `json:"paused"`
	Position int64   `json:"position"` // seconds
}

type Voice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Listeners int    `json:"listeners"`
}

type Song struct {
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Song        string `json:"song"` // the plain title and artist, for blocking every upload of it
	By          string `json:"by"`
	URL         string `json:"url"`
	MatchURL    string `json:"match_url"` // the YouTube upload playing for a Spotify song
	Cover       string `json:"cover"`
	Platform    string `json:"platform"`
	Duration    *int64 `json:"duration"` // seconds, nil = live or not known
	RequestedBy string `json:"requested_by"`
	Blocked     bool   `json:"blocked"` // on this server's blacklist
}

/* ---------------- servers ---------------- */

type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
	Icon string `json:"icon"`
}

type Server struct {
	Channels   []Named  `json:"channels"` // Note = "voice" for voice channels
	Lockdown   bool     `json:"lockdown"`
	Multiplier float64  `json:"multiplier"`
	Block      []string `json:"block"` // the filter's own words
	Allow      []string `json:"allow"`
	Roles      []Role   `json:"roles"`    // without those of bots
	Log        string   `json:"log"`      // the moderation log's channel, "" = off
	Warnings   []string `json:"warnings"` // what's wrong with those two

	Members         int       `json:"members"`
	Rewards         []Reward  `json:"rewards"`  // lowest level first
	Greeting        *Greeting `json:"greeting"` // nil = never chosen
	NewRole         string    `json:"new_role"` // for new members, "" = none
	WelcomeProblems []string  `json:"welcome_problems"`
	RoleMenu        *RoleMenu `json:"role_menu"` // nil = none
	MenuProblems    []string  `json:"menu_problems"`
}

// Reward is a role people get at a level.
type Reward struct {
	Role    string `json:"role"`
	Level   int64  `json:"level"`
	Problem string `json:"problem"` // why people don't get it, "" = they do
}

// Greeting is the message for new members.
type Greeting struct {
	On      bool   `json:"on"`
	Channel string `json:"channel"`
	Text    string `json:"text"`
}

// RoleMenu is the message where people pick their roles.
type RoleMenu struct {
	Channel string   `json:"channel"`
	Text    string   `json:"text"`
	Roles   []string `json:"roles"`
}

type Role struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Mods    bool   `json:"mods"`    // whoever has it can moderate
	Refused string `json:"refused"` // why the bot can't give it to people, "" = it can
}

type Members struct {
	Total   int      `json:"total"`
	Members []Person `json:"members"` // the first ones
}

type Person struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Tag      string     `json:"tag"`
	Avatar   string     `json:"avatar"`
	Bot      bool       `json:"bot"`
	Owner    bool       `json:"owner"`
	Rank     Rank       `json:"rank"`
	Warnings int64      `json:"warnings"`
	Timeout  *time.Time `json:"timeout"`
}

type Rank struct {
	Level      int64   `json:"level"`
	XP         int64   `json:"xp"`
	Needed     int64   `json:"needed"` // for the next level
	Multiplier float64 `json:"multiplier"`
	Position   int     `json:"position"` // on the leaderboard; 0 = not on it, or not looked up (Members)
}

// Blocked is a line of the song blacklist.
type Blocked struct {
	ID       string    `json:"id"`
	Match    string    `json:"match"`
	Title    string    `json:"title"`
	Artist   string    `json:"artist"`
	Platform string    `json:"platform"`
	URL      string    `json:"url"`
	Reason   string    `json:"reason"`
	Added    time.Time `json:"added"`
}

/* ---------------- presence ---------------- */

type Presence struct {
	Status      string       `json:"status"` // online, idle, dnd or invisible
	Activity    Activity     `json:"activity"`
	Presets     []Preset     `json:"presets"`
	Rotation    Rotation     `json:"rotation"`
	Variables   []Variable   `json:"variables"`
	MaxText     int          `json:"max_text"`
	MinInterval int          `json:"min_interval"`
	MaxInterval int          `json:"max_interval"`
	Now         *PresenceNow `json:"now"` // nil while the bot is off
	Bot         *Named       `json:"bot"` // Note = its tag; nil if it has never been online
}

type Activity struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Link string `json:"link"`
}

type Preset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	On       bool     `json:"on"` // part of the rotation?
	Activity Activity `json:"activity"`
}

type Rotation struct {
	On       bool `json:"on"`
	Random   bool `json:"random"`
	Interval int  `json:"interval"`
}

type Variable struct {
	Name string `json:"name"`
	What string `json:"what"`
}

// PresenceNow is what Discord shows.
type PresenceNow struct {
	Active  *Activity         `json:"active"` // nil = not known yet
	Status  string            `json:"status"`
	Preset  string            `json:"preset"` // its preset's id and name
	Name    string            `json:"name"`
	Rotates bool              `json:"rotates"`
	Paused  bool              `json:"paused"`
	NextIn  int               `json:"next_in"` // seconds until the next one
	Waiting bool              `json:"waiting"` // Discord's limit is reached
	Error   string            `json:"error"`
	Values  map[string]string `json:"values"` // of the variables
}

/* ---------------- settings ---------------- */

// Setup is what the settings and the first start show. The token isn't in it.
type Setup struct {
	Error          string   `json:"error"` // a mistake in config.json
	TokenSet       bool     `json:"token_set"`
	AppID          string   `json:"app_id"` // for the invite link
	OwnerID        string   `json:"owner_id"`
	Punishment     string   `json:"punishment"`
	MaxWarnings    int      `json:"max_warnings"`
	TimeoutMinutes int      `json:"timeout_minutes"`
	Tunnel         bool     `json:"tunnel"`
	Color          string   `json:"color"`
	Name           string   `json:"name"`
	Emoji          string   `json:"emoji"`
	Link           string   `json:"link"`
	Fact           string   `json:"fact"`
	Features       []Switch `json:"features"`
	Tools          []Tool   `json:"tools"`
	CanInstall     bool     `json:"can_install"`
}

type Switch struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	What  string `json:"what"`
	On    bool   `json:"on"`
}

type Tool struct {
	Name     string `json:"name"`
	What     string `json:"what"`
	OK       bool   `json:"ok"`
	Optional bool   `json:"optional"`
}

// Change saves settings; what isn't set stays as it is.
type Change struct {
	Token          *string         `json:"token,omitempty"`    // Local
	OwnerID        *string         `json:"owner_id,omitempty"` // Local
	Punishment     *string         `json:"punishment,omitempty"`
	MaxWarnings    *int            `json:"max_warnings,omitempty"`
	TimeoutMinutes *int            `json:"timeout_minutes,omitempty"`
	Tunnel         *bool           `json:"tunnel,omitempty"`
	Color          *string         `json:"color,omitempty"`
	Name           *string         `json:"name,omitempty"`
	Emoji          *string         `json:"emoji,omitempty"`
	Link           *string         `json:"link,omitempty"`
	Fact           *string         `json:"fact,omitempty"`
	Features       map[string]bool `json:"features,omitempty"`
}

/* ---------------- between launcher/ and the bot ---------------- */

// Envelope is a question to the bot. User and Owner come from the login, never
// from the website.
//
// Besides the Ops, launcher/ itself asks "site" (Text = the dashboard's address)
// and "presence" (Action: state, reload, next, pause, resume -> PresenceAnswer).
type Envelope struct {
	ID      int64   `json:"id"`
	Op      string  `json:"op"`
	User    string  `json:"user"`
	Owner   bool    `json:"owner"`
	Request Request `json:"request"`
}

// Answer is the bot's answer to the Envelope with the same ID. Without an ID,
// it's a Login the bot made for /panel.
type Answer struct {
	ID    int64           `json:"id,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
	Login *Login          `json:"login,omitempty"`
}

// Login lets whoever has the code in, once.
type Login struct {
	Code  string `json:"code"`
	User  string `json:"user"`
	Name  string `json:"name"`
	Guild string `json:"guild"`
}

// PresenceAnswer is the running bot's answer about its presence.
type PresenceAnswer struct {
	Text string       `json:"text"`
	Now  *PresenceNow `json:"now"`
	Bot  *Named       `json:"bot"`
}
