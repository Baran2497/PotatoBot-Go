package main

// Reading and changing config.json.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"potatobot/internal/api"
	"potatobot/internal/config"
)

const exampleFile = "config.example.json"

var configFile = "config.json"

var (
	idRe    = regexp.MustCompile(`^\d{17,20}$`)
	tokenRe = regexp.MustCompile(`^[\w-]{20,}\.[\w-]{5,}\.[\w-]{20,}$`)
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// loadSettings reads config.json, or the example if there's none yet.
func loadSettings() (*config.Config, error) {
	name := configFile
	if !exists(name) {
		name = exampleFile
	}
	c, err := config.Load(name)
	if err != nil {
		return config.Default(), fmt.Errorf("%w. Fix it in a text editor, or delete the file to start over", err)
	}
	if !idRe.MatchString(string(c.OwnerID)) { // the example's
		c.OwnerID = ""
	}
	return c, nil
}

// settings are the current ones. With a mistake in config.json nobody is the
// owner, except at the computer itself.
func settings() *config.Config {
	c, _ := loadSettings()
	return c
}

func features() map[string]bool {
	c, m := settings(), map[string]bool{}
	for _, f := range config.Switches {
		m[f.Name] = c.On(f.Name)
	}
	return m
}

// appID is the bot's (public) id: a token starts with it.
func appID(token string) string {
	first, _, _ := strings.Cut(token, ".")
	if id, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(first, "=")); err == nil && idRe.Match(id) {
		return string(id)
	}
	return ""
}

func (s *site) setup() api.Setup {
	c, err := loadSettings()
	out := api.Setup{TokenSet: c.Token != "", AppID: appID(c.Token), OwnerID: string(c.OwnerID), Punishment: c.SwearPunishment,
		MaxWarnings: c.MaxWarnings, TimeoutMinutes: c.TimeoutMinutes, Tunnel: c.Tunnel(), Color: fmt.Sprintf("#%06x", c.Color()),
		Name: c.Brand.Name, Emoji: c.Brand.Emoji, Link: c.Brand.Link, Fact: c.Brand.Fact, Tools: tools(), CanInstall: runtime.GOOS != "linux"}
	if err != nil {
		out.Error = err.Error()
	}
	for _, f := range config.Switches {
		out.Features = append(out.Features, api.Switch{ID: f.Name, Title: f.Title, What: f.What, On: c.On(f.Name)})
	}
	return out
}

// save changes config.json and keeps everything in it that isn't in c.
func (s *site) save(c api.Change) (any, error) {
	if err := saveSettings(c); err != nil {
		return nil, err
	}
	s.openTunnel()
	s.run.changed()
	text := "Saved."
	if s.run.state().State != "stopped" {
		text = "Saved. Restart the bot to use the new settings."
	}
	return api.Reply{Text: text}, nil
}

func saveSettings(c api.Change) error {
	name := configFile
	if !exists(name) {
		name = exampleFile
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &m); err != nil {
		return fmt.Errorf("%s has a mistake in it, fix it in a text editor (or delete it to start over): %w", name, err)
	}
	set := func(k string, v any) { m[k], _ = json.Marshal(v) }
	if c.Token != nil {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(*c.Token), "Bot "))
		if !tokenRe.MatchString(t) {
			return errors.New("that doesn't look like a bot token. Copy it from the Developer Portal → Bot → Reset Token")
		}
		set("TOKEN", t)
	}
	if c.OwnerID != nil {
		id := strings.TrimSpace(*c.OwnerID)
		if !idRe.MatchString(id) {
			return errors.New("your user ID should be a number with 17 to 20 digits, not your name")
		}
		set("OWNER_ID", id)
	}
	if c.Punishment != nil {
		switch *c.Punishment {
		case "kick", "ban", "timeout", "none":
			set("swear_punishment", *c.Punishment)
		default:
			return errors.New("unknown punishment")
		}
	}
	if n := c.MaxWarnings; n != nil {
		if *n < 1 || *n > 100 {
			return errors.New("the number of warnings must be between 1 and 100")
		}
		set("max_warnings", *n)
	}
	if n := c.TimeoutMinutes; n != nil {
		if *n < 1 || *n > 40320 {
			return errors.New("the timeout must be between 1 minute and 28 days")
		}
		set("timeout_minutes", *n)
	}
	if c.Tunnel != nil {
		set("panel_tunnel", *c.Tunnel)
	}
	if c.Color != nil {
		if !colorRe.MatchString(*c.Color) {
			return errors.New("the colour must look like #118fff")
		}
		set("embedcolor", *c.Color)
	}
	// inside brand and features, too, only change what's asked
	brand := map[string]json.RawMessage{}
	_ = json.Unmarshal(m["brand"], &brand)
	for _, f := range []struct {
		key, what string
		v         *string
		most      int
	}{{"name", "the name", c.Name, 40}, {"emoji", "the emoji", c.Emoji, 16}, {"link", "the link", c.Link, 300}, {"fact", "the fun fact", c.Fact, 1000}} {
		if f.v == nil {
			continue
		}
		v := strings.TrimSpace(*f.v)
		switch {
		case utf8.RuneCountInString(v) > f.most:
			return fmt.Errorf("%s can have at most %d characters", f.what, f.most)
		case f.key == "name" && v == "":
			return errors.New("give your bot a name")
		case f.key == "link" && v != "" && !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://"):
			return errors.New("the link must start with https://")
		}
		brand[f.key], _ = json.Marshal(v)
		set("brand", brand)
	}
	if c.Features != nil {
		on := map[string]bool{}
		_ = json.Unmarshal(m["features"], &on)
		known := features()
		for k, v := range c.Features {
			if _, ok := known[k]; !ok {
				return errors.New("unknown feature")
			}
			on[k] = v
		}
		set("features", on)
	}
	b, err := json.MarshalIndent(m, "", "    ")
	if err != nil {
		return err
	}
	target := configFile
	if to, err := os.Readlink(configFile); err == nil { // in Docker it's a link into data/: keep it
		target = to
	}
	// write a new file, then swap it in: a crash can't leave half a config
	tmp := target + ".tmp"
	_ = os.Remove(tmp)
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
