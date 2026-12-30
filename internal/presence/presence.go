// Package presence holds the bot's Discord presence settings: what's allowed,
// how they're changed and where they're saved. The dashboard (launcher/)
// changes them, also while the bot is off, and the bot shows them. It uses only
// the standard library, because the dashboard runs before anything is installed.
package presence

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"potatobot/internal/api"
)

// File is where the settings are, in the bot's folder.
const File = "data/presence.json"

const (
	MaxText         = 128 // longest text Discord shows
	maxName         = 50
	maxPresets      = 50
	DefaultInterval = 60
	MinInterval     = 10 // seconds
	MaxInterval     = 24 * 60 * 60
)

// Activity types.
const (
	None      = "none"
	Playing   = "playing"
	Streaming = "streaming"
	Listening = "listening"
	Watching  = "watching"
	Competing = "competing"
	Custom    = "custom"
)

type Activity struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"` // may contain variables
	URL  string `json:"url,omitempty"`  // only for Streaming
}

// View is how the dashboard knows it.
func (a Activity) View() api.Activity { return api.Activity{Kind: a.Type, Text: a.Text, Link: a.URL} }

type Preset struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"` // part of the rotation?
	Activity
}

type Rotation struct {
	Enabled  bool `json:"enabled"`
	Random   bool `json:"random"`
	Interval int  `json:"interval"` // seconds
}

type Config struct {
	Status   string   `json:"status"` // online, idle, dnd or invisible
	Activity Activity `json:"activity"`
	Presets  []Preset `json:"presets"`
	Rotation Rotation `json:"rotation"`
}

func Default() Config {
	return Config{Status: "online", Activity: Activity{Type: None}, Presets: []Preset{}, Rotation: Rotation{Interval: DefaultInterval}}
}

/* ---------------- variables ---------------- */

type Variable struct {
	Name string `json:"name"`
	What string `json:"what"`
}

var Variables = []Variable{
	{"servers", "number of servers"},
	{"members", "members in all servers together"},
	{"uptime", "how long the bot has been running"},
	{"ping", "connection delay to Discord, in ms"},
	{"channels", "channels in all servers together"},
	{"voice", "voice channels the bot is in"},
	{"players", "servers where music is playing"},
	{"version", "the bot's version"},
	{"commands", "number of slash commands"},
}

var variableRe = regexp.MustCompile(`\{([A-Za-z]+)\}`)

// Uses: does the text contain any of these variables?
func Uses(text string, names ...string) bool {
	for _, m := range variableRe.FindAllStringSubmatch(text, -1) {
		if slices.Contains(names, strings.ToLower(m[1])) {
			return true
		}
	}
	return false
}

// Resolve fills in the variables. Unknown ones stay as they are.
func Resolve(text string, values map[string]string) string {
	return Shorten(variableRe.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := values[strings.ToLower(m[1:len(m)-1])]; ok {
			return v
		}
		return m
	}))
}

func length(s string) int { return len(utf16.Encode([]rune(s))) } // like Discord and browsers count

// Shorten cuts a text to what Discord accepts.
func Shorten(s string) string {
	if length(s) <= MaxText {
		return s
	}
	r := []rune(s)
	for length(string(r)) > MaxText-1 {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

/* ---------------- checking ---------------- */

func tidy(s string) string { return strings.Join(strings.Fields(s), " ") }

// StreamURL checks a streaming link. Discord only accepts twitch.tv and youtube.com.
func StreamURL(link string) (string, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return "", errors.New("streaming needs a Twitch or YouTube link")
	}
	bad := errors.New("that isn't a Twitch or YouTube link, for example https://www.twitch.tv/yourname")
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" || len(link) > 400 {
		return "", bad
	}
	path := strings.Trim(u.Path, "/")
	host := strings.ToLower(u.Hostname())
	for _, p := range []string{"www.", "m."} {
		host = strings.TrimPrefix(host, p)
	}
	switch host {
	case "twitch.tv":
	case "youtube.com":
		if path == "watch" && u.Query().Get("v") == "" {
			return "", bad
		}
	case "youtu.be": // Discord doesn't know the short form
		if path == "" || strings.Contains(path, "/") {
			return "", bad
		}
		return "https://www.youtube.com/watch?v=" + url.QueryEscape(path), nil
	default:
		return "", bad
	}
	if path == "" {
		return "", errors.New("the link must lead to a channel or stream, not only to the website")
	}
	u.Scheme, u.Host, u.Fragment = "https", "www."+host, ""
	return u.String(), nil
}

func (a *Activity) check() error {
	a.Text = tidy(a.Text)
	switch a.Type {
	case None:
		*a = Activity{Type: None}
		return nil
	case Playing, Streaming, Listening, Watching, Competing, Custom:
	default:
		return errors.New("choose an activity type")
	}
	if !strings.ContainsFunc(a.Text, func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) }) {
		return errors.New("enter the activity text first")
	}
	if length(a.Text) > MaxText {
		return fmt.Errorf("the activity text can have at most %d characters", MaxText)
	}
	if a.Type != Streaming {
		a.URL = ""
		return nil
	}
	var err error
	a.URL, err = StreamURL(a.URL)
	return err
}

func checkStatus(s string) error {
	switch s {
	case "online", "idle", "dnd", "invisible":
		return nil
	}
	return errors.New("choose an online status")
}

func (r Rotation) check() error {
	if r.Interval < MinInterval || r.Interval > MaxInterval {
		return fmt.Errorf("the rotation interval must be between %d seconds and 24 hours", MinInterval)
	}
	return nil
}

func (c *Config) check() error {
	if err := errors.Join(checkStatus(c.Status), c.Activity.check(), c.Rotation.check()); err != nil {
		return err
	}
	if c.Presets == nil {
		c.Presets = []Preset{}
	}
	seen := map[string]bool{"": true}
	for i := range c.Presets {
		p := &c.Presets[i]
		if err := p.check(); err != nil {
			return fmt.Errorf("preset %q: %w", p.Name, err)
		}
		if seen[p.ID] { // added by hand
			p.ID = newID()
		}
		seen[p.ID] = true
	}
	return nil
}

func (p *Preset) check() error {
	if err := p.Activity.check(); err != nil {
		return err
	}
	if p.Name = tidy(p.Name); p.Name == "" {
		if p.Name = p.Text; p.Name == "" {
			p.Name = "No activity"
		}
		if r := []rune(p.Name); len(r) > maxName {
			p.Name = string(r[:maxName-1]) + "…"
		}
	}
	if len([]rune(p.Name)) > maxName {
		return fmt.Errorf("the preset's name can have at most %d characters", maxName)
	}
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

/* ---------------- file ---------------- */

// Load reads the settings; the default ones if there's no file yet.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	c := Default()
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &c); err != nil {
		return Default(), fmt.Errorf("%s has a mistake in it, fix it or delete it to start over: %v", path, err)
	}
	if err := c.check(); err != nil {
		return Default(), fmt.Errorf("%s has a mistake in it, fix it or delete it to start over: %w", path, err)
	}
	return c, nil
}

// Save replaces the file in one go: a crash can't leave half of it.
func Save(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "    ")
	if err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	for range 10 { // on Windows this fails while the bot is just reading the file
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return err
}

/* ---------------- changing ---------------- */

// Change applies a request and returns what to tell the user. If it fails, c is
// unchanged.
func (c *Config) Change(r api.Request) (string, error) {
	n := *c
	n.Presets = slices.Clone(c.Presets)
	text, err := n.change(r)
	if err != nil {
		return "", err
	}
	*c = n
	return text, nil
}

func (c *Config) change(r api.Request) (string, error) {
	a := Activity{Type: r.Kind, Text: r.Text, URL: r.Link}
	i := slices.IndexFunc(c.Presets, func(p Preset) bool { return p.ID == r.Entry })
	switch r.Action {
	case "duplicate", "delete", "move", "enable":
		if i < 0 {
			return "", errors.New("that preset doesn't exist anymore")
		}
	}
	switch r.Action {
	case "apply":
		if err := errors.Join(checkStatus(r.Status), a.check()); err != nil {
			return "", err
		}
		c.Status, c.Activity = r.Status, a
		return "Presence saved.", nil
	case "clear":
		c.Activity, c.Rotation.Enabled = Activity{Type: None}, false
		return "Activity cleared and rotation turned off.", nil
	case "reset":
		presets := c.Presets
		*c = Default()
		c.Presets = presets
		return "Back to the default: online, without an activity or rotation. Your presets are still there.", nil
	case "preset": // a new one, or changes to one
		p := Preset{Name: r.Name, Activity: a}
		if err := p.check(); err != nil {
			return "", err
		}
		if r.Entry != "" {
			if i < 0 {
				return "", errors.New("that preset doesn't exist anymore")
			}
			p.ID, p.Enabled = c.Presets[i].ID, c.Presets[i].Enabled
			c.Presets[i] = p
			return "Saved the preset “" + p.Name + "”.", nil
		}
		p.ID, p.Enabled = newID(), true
		return "Added the preset “" + p.Name + "”.", c.add(len(c.Presets), p)
	case "duplicate":
		p := c.Presets[i]
		name := []rune(p.Name)
		p.ID, p.Name = newID(), string(name[:min(len(name), maxName-7)])+" (copy)"
		return "Added “" + p.Name + "”.", c.add(i+1, p)
	case "delete":
		name := c.Presets[i].Name
		c.Presets = slices.Delete(c.Presets, i, i+1)
		return "Deleted the preset “" + name + "”.", nil
	case "move":
		j := i + r.By
		if (r.By != 1 && r.By != -1) || j < 0 || j >= len(c.Presets) {
			return "", errors.New("it can't be moved further")
		}
		c.Presets[i], c.Presets[j] = c.Presets[j], c.Presets[i]
		return "Moved “" + c.Presets[j].Name + "”.", nil
	case "enable":
		c.Presets[i].Enabled = r.On
		if r.On {
			return "“" + c.Presets[i].Name + "” is part of the rotation.", nil
		}
		return "“" + c.Presets[i].Name + "” is left out of the rotation.", nil
	case "rotation": // order and interval
		n := Rotation{Enabled: c.Rotation.Enabled, Random: r.Random, Interval: r.Interval}
		if err := n.check(); err != nil {
			return "", err
		}
		c.Rotation = n
		return "Rotation settings saved.", nil
	case "rotate": // on or off
		if r.On && !slices.ContainsFunc(c.Presets, func(p Preset) bool { return p.Enabled }) {
			return "", errors.New("add a preset (or enable one) first")
		}
		c.Rotation.Enabled = r.On
		if r.On {
			return "Rotation is on.", nil
		}
		return "Rotation is off.", nil
	}
	return "", errors.New("unknown action")
}

func (c *Config) add(at int, p Preset) error {
	if len(c.Presets) >= maxPresets {
		return fmt.Errorf("there can be at most %d presets", maxPresets)
	}
	c.Presets = slices.Insert(c.Presets, at, p)
	return nil
}
