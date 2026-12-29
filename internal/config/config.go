// Package config reads config.json, the bot's settings.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// placeholderToken is what config.example.json has as TOKEN. It counts as "not filled in".
const placeholderToken = "YOUR_BOT_TOKEN_HERE"

// userID is a Discord id written as "123" or (without quotes) 123.
type userID string

func (u *userID) UnmarshalJSON(b []byte) error {
	*u = userID(strings.Trim(string(b), `" `))
	return nil
}

// Config is config.json (see config.example.json).
type Config struct {
	Token              string          `json:"TOKEN"`
	OwnerID            userID          `json:"OWNER_ID"`
	MaximumLeaderboard json.RawMessage `json:"maximum_leaderboard"` // the old bot stored "50" as a string
	EmbedColor         string          `json:"embedcolor"`
	XPCooldownSeconds  float64         `json:"xp_cooldown_seconds"`
	MaxWarnings        int             `json:"max_warnings"`
	SwearPunishment    string          `json:"swear_punishment"` // kick | ban | timeout | none
	TimeoutMinutes     int             `json:"timeout_minutes"`
	MusicVolume        int             `json:"music_volume"` // 0-200, 100 = original audio untouched
	PanelPort          int             `json:"panel_port"`
	PanelBind          string          `json:"panel_bind"`
	PanelURL           string          `json:"panel_url"`
	PanelTunnel        *bool           `json:"panel_tunnel"`
	Features           map[string]bool `json:"features"` // see Switches
	Brand              Brand           `json:"brand"`
	// "Log in with Discord" on the dashboard; needs panel_url too
	DiscordClientSecret string `json:"discord_client_secret"`
}

// Default is what counts for everything that isn't in config.json.
func Default() *Config {
	return &Config{
		EmbedColor: "#118fff", XPCooldownSeconds: 3, MaxWarnings: 3,
		SwearPunishment: "kick", TimeoutMinutes: 10, MusicVolume: 100, PanelPort: 8080, PanelBind: "127.0.0.1", Brand: defaultBrand,
	}
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s not found: copy config.example.json to config.json, then fill in TOKEN and OWNER_ID", path)
	}
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // some Windows editors add this invisible mark
	c := Default()
	if err := json.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if t := os.Getenv("DISCORD_TOKEN"); t != "" {
		c.Token = t
	}
	if u := os.Getenv("PANEL_URL"); u != "" {
		c.PanelURL = u
	}
	if c.Token = strings.TrimSpace(c.Token); c.Token == placeholderToken {
		c.Token = ""
	}
	if c.Brand.Name = strings.TrimSpace(c.Brand.Name); c.Brand.Name == "" || len(c.Brand.Name) > 60 {
		c.Brand.Name = defaultBrand.Name
	}
	c.PanelURL = strings.TrimRight(c.PanelURL, "/")
	c.SwearPunishment = strings.ToLower(strings.TrimSpace(c.SwearPunishment))
	switch c.SwearPunishment {
	case "kick", "ban", "timeout", "none":
	default: // don't guess: a typo shouldn't get people kicked
		return nil, fmt.Errorf("swear_punishment in %s must be kick, ban, timeout or none (not %q)", path, c.SwearPunishment)
	}
	if c.PanelPort < 1 || c.PanelPort > 65535 {
		return nil, fmt.Errorf("panel_port in %s must be between 1 and 65535 (not %d)", path, c.PanelPort)
	}
	c.MaxWarnings = max(c.MaxWarnings, 1)
	c.TimeoutMinutes = max(c.TimeoutMinutes, 1)
	c.MusicVolume = min(max(c.MusicVolume, 0), 200)
	return c, nil
}

// Owner returns the bot owner's user id (OWNER_ID), or 0 if it isn't set.
func (c *Config) Owner() uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(string(c.OwnerID)), 10, 64)
	return n
}

func (c *Config) MaxLeaderboard() int {
	s := strings.Trim(string(c.MaximumLeaderboard), `" `)
	n, err := strconv.Atoi(s)
	if err != nil {
		n = 50
	}
	return max(n, 10)
}

// Color returns the embed colour as 0xRRGGBB.
func (c *Config) Color() int {
	n, err := strconv.ParseInt(strings.TrimPrefix(c.EmbedColor, "#"), 16, 32)
	if err != nil {
		return 0x118fff
	}
	return int(n)
}

func (c *Config) Tunnel() bool { return c.PanelTunnel == nil || *c.PanelTunnel }
