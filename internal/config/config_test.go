package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "")
	t.Setenv("PANEL_URL", "")
	c, err := Load("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != "" || c.Owner() != 0 {
		t.Error("the placeholders must count as not filled in")
	}
	load := func(js string) (*Config, error) {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(p)
	}
	for _, id := range []string{`"123456789012345678"`, `123456789012345678`} {
		if c, err := load(`{"TOKEN":"x","OWNER_ID":` + id + `}`); err != nil || c.Owner() != 123456789012345678 {
			t.Errorf("OWNER_ID %s: %v", id, err)
		}
	}
	if _, err := load("\ufeff" + `{"TOKEN":"x"}`); err != nil {
		t.Errorf("file saved with a byte order mark: %v", err)
	}
	for _, js := range []string{`{"swear_punishment":"kik"}`, `{"panel_port":0}`, `{`} {
		if _, err := load(js); err == nil {
			t.Errorf("accepted %s", js)
		}
	}
	// settings from before the switches and the branding existed
	if c, err := load(`{"TOKEN":"x"}`); err != nil || !c.On("music") || !c.On("dashboard") || c.On("nonsense") || c.Brand != defaultBrand || c.Color() != 0x118fff {
		t.Errorf("old settings: %+v %v", c, err)
	}
	if c, err := load(`{"features":{"music":false},"brand":{"name":"MyBot","emoji":""}}`); err != nil || c.On("music") || !c.On("ranking") || c.Brand.Name != "MyBot" || c.Brand.Emoji != "" || c.Brand.Fact != defaultBrand.Fact {
		t.Errorf("own settings: %+v %v", c, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "config.json")); err == nil || !strings.Contains(err.Error(), "config.example.json") {
		t.Errorf("missing file: %v", err)
	}
}
