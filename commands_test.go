package main

import (
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/coretest"
)

var nameRe = regexp.MustCompile(`^[-_\p{Ll}\p{N}]{1,32}$`)

// Discord rejects ALL commands if one breaks its rules, so check them here.
func TestSlashDefinitionsFollowDiscordRules(t *testing.T) {
	defs := newApp(core.New(&config.Config{Brand: config.Brand{Name: "x", Fact: "y"}}, coretest.NewDB(t))).SlashDefinitions()
	if len(defs) > 100 {
		t.Fatalf("%d commands, Discord allows 100", len(defs))
	}
	seen := map[string]bool{}
	var checkOpts func(path string, opts []discord.ApplicationCommandOption)
	checkDesc := func(path, d string) {
		if n := utf8.RuneCountInString(d); n < 1 || n > 100 {
			t.Errorf("%s: description is %d characters (1-100 allowed)", path, n)
		}
	}
	checkOpts = func(path string, opts []discord.ApplicationCommandOption) {
		if len(opts) > 25 {
			t.Errorf("%s: %d options (max 25)", path, len(opts))
		}
		optionalSeen := false
		names := map[string]bool{}
		for _, o := range opts {
			p := path + " " + o.OptionName()
			if !nameRe.MatchString(o.OptionName()) {
				t.Errorf("%s: bad option name", p)
			}
			if names[o.OptionName()] {
				t.Errorf("%s: duplicate option", p)
			}
			names[o.OptionName()] = true
			checkDesc(p, o.OptionDescription())
			required := false
			switch v := o.(type) {
			case discord.ApplicationCommandOptionSubCommand:
				checkOpts(p, v.Options)
				continue
			case discord.ApplicationCommandOptionUser:
				required = v.Required
			case discord.ApplicationCommandOptionInt:
				required = v.Required
			case discord.ApplicationCommandOptionString:
				required = v.Required
			case discord.ApplicationCommandOptionFloat:
				required = v.Required
			case discord.ApplicationCommandOptionBool:
				required = v.Required
			case discord.ApplicationCommandOptionRole:
				required = v.Required
			case discord.ApplicationCommandOptionChannel:
				required = v.Required
			}
			if required && optionalSeen {
				t.Errorf("%s: required option after an optional one", p)
			}
			optionalSeen = optionalSeen || !required
		}
	}
	for _, d := range defs {
		c := d.(discord.SlashCommandCreate)
		if !nameRe.MatchString(c.Name) || seen[c.Name] {
			t.Errorf("/%s: bad or duplicate name", c.Name)
		}
		seen[c.Name] = true
		checkDesc("/"+c.Name, c.Description)
		checkOpts("/"+c.Name, c.Options)
	}
	t.Logf("%d slash commands OK", len(defs))
}
