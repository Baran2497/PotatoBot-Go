package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"potatobot/internal/api"
)

// TestDemo opens the dashboard on a made-up bot, to look at it while changing it:
//
//	DEMO=8090 go test ./launcher -run TestDemo -timeout 0
//
// Nothing is real: no token, no Discord, no installing, no tunnel.
func TestDemo(t *testing.T) {
	port := os.Getenv("DEMO")
	if port == "" {
		t.Skip("set DEMO to a port to look at the dashboard")
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs small shell scripts")
	}
	inTemp(t)
	t.Setenv("DISCORD_TOKEN", "")
	// programs that only pretend
	for name, does := range map[string]string{"go": "sleep 1", "ffmpeg": "", "yt-dlp": "", "deno": "", "cloudflared": "sleep 1"} {
		if err := os.WriteFile(name, []byte("#!/bin/sh\n"+does+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("install.command", []byte("for i in 1 2 3 4 5; do echo Installing part $i of 5; sleep 1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	here, _ := filepath.Abs(".")
	t.Setenv("PATH", here+":/bin:/usr/bin")
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	private, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	run := fake("demo")
	s := newSite(port, run, newTunnel(private, run.log, nil), func() {})
	if os.Getenv("DEMO_NEW") == "" { // otherwise it starts with the setup guide
		if err := saveSettings(api.Change{Token: new(fakeToken), OwnerID: new(ownerID), Tunnel: new(false)}); err != nil {
			t.Fatal(err)
		}
		_ = run.start()
	}
	go func() {
		for ; ; time.Sleep(time.Second) { // these logins can be used again and again
			s.logins.addCode(api.Login{Code: "demo-computer-0123456789", User: ownerID, Name: "Alice", Guild: "1"}, true)
			s.logins.addCode(api.Login{Code: "demo-owner-0123456789012", User: ownerID, Name: "Alice", Guild: "1"}, false)
			s.logins.addCode(api.Login{Code: "demo-member-012345678901", User: memberID, Name: "Bob", Guild: "1"}, false)
		}
	}()
	for _, who := range []string{"computer-0123456789", "owner-0123456789012", "member-012345678901"} {
		fmt.Printf("http://127.0.0.1:%s/#login=demo-%s\n", port, who)
	}
	t.Fatal(http.Serve(ln, s.handler()))
}

// demoBot answers like the bot, with made-up people and songs.
func demoBot() {
	song := func(title, artist, id string, seconds int64) api.Song {
		return api.Song{Title: title, Artist: artist, Song: title, By: artist, URL: "https://youtu.be/" + id, Cover: "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg", Platform: "YouTube", Duration: new(seconds), RequestedBy: "Alice"}
	}
	songs := []api.Song{song("Big Buck Bunny", "Blender", "aqz-KE-bpKQ", 634), song("Sintel", "Blender", "eRsGyueVLvQ", 888), song("Tears of Steel", "Blender", "R6MlUcmOul8", 734), song("A song with a very long title that doesn't fit on one line of a phone (Official Video)", "An artist with a long name too", "none", 3725)}
	p := api.Player{Channel: "Music", Channels: []api.Voice{{ID: "1", Name: "Music", Listeners: 3}, {ID: "2", Name: "Gaming"}}, Current: &songs[0], Queue: slices.Clone(songs[1:]), Volume: 100}
	begin := time.Now().Add(-70 * time.Second)
	position := func() int64 {
		if p.Paused || p.Current == nil {
			return p.Position
		}
		return int64(time.Since(begin).Seconds())
	}
	next := func() {
		p.Current, begin = nil, time.Now()
		if len(p.Queue) > 0 {
			p.Current, p.Queue = new(p.Queue[0]), p.Queue[1:]
		}
	}
	var people []api.Person
	for i, name := range strings.Fields("Alice Bob Carol Dave Erin Frank Grace Heidi Ivan Judy Mallory Niaj Olivia Peggy Rupert Sybil Trent Victor Walter Zoe") {
		id := fmt.Sprint(200000000000000002 + i)
		people = append(people, api.Person{ID: id, Name: name, Tag: strings.ToLower(name), Bot: name == "Trent", Owner: i == 0, Warnings: int64(i % 3), Rank: api.Rank{Level: int64(40 - 2*i), XP: int64(37 * i % 400), Needed: 400, Multiplier: 1, Position: i + 1}})
	}
	bans := []api.Named{{ID: "9", Name: "Spammer", Note: "Sent links to everyone"}}
	server := api.Server{Channels: []api.Named{{ID: "1", Name: "general"}, {ID: "2", Name: "music"}, {ID: "3", Name: "Gaming", Note: "voice"}}, Multiplier: 1, Block: []string{"potatohater"}, Allow: []string{"scunthorpe"},
		Roles:   []api.Role{{ID: "1", Name: "Admins"}, {ID: "2", Name: "Moderators", Mods: true}, {ID: "3", Name: "A role with a very long name that doesn't fit on one line of a phone"}, {ID: "4", Name: "Gamer"}, {ID: "5", Name: "Artist"}},
		Members: 1234, Rewards: []api.Reward{{Role: "4", Level: 5}, {Role: "3", Level: 10, Problem: "I can't give people this role: it isn't below my highest role. Move my role up in the server's settings."}}}
	server.Roles[0].Refused = "I can't give people Admins: it has the right Administrator."
	server.Roles[1].Refused = "I can't give people Moderators: it's a moderator role."
	blocked := []api.Blocked{{ID: "1", Match: "title_artist", Title: "Baby Shark", Artist: "Pinkfong", Platform: "Any", Reason: "Please, no", Added: time.Now()}}
	now := api.PresenceNow{Active: &api.Activity{Kind: "watching", Text: "over 1,234 members"}, Status: "online", Values: map[string]string{"members": "1,234", "servers": "2", "ping": "42"}}

	os.Stderr.WriteString("12:00:00 Logged in as Potato\n")
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var q api.Envelope
		_ = json.Unmarshal(sc.Bytes(), &q)
		r, fail := q.Request, ""
		var data any = api.Reply{Text: "Done."}
		person := func() *api.Person {
			i := slices.IndexFunc(people, func(p api.Person) bool { return p.ID == r.User })
			return &people[max(i, 0)]
		}
		switch q.Op {
		case "servers":
			farm := api.Named{ID: "1", Name: "Potato Farm"}
			if p.Current != nil {
				farm.Note = p.Current.Title
			}
			data = []api.Named{{ID: "2", Name: "Another server", Note: songs[2].Title}, farm, {ID: "3", Name: "Quiet server"}}
		case "music":
			p.Position = position()
			data = p
			switch r.Guild {
			case "2":
				data = api.Player{Channel: "Lounge", Channels: p.Channels, Current: &songs[2], Queue: songs[1:2], Volume: 60, Position: 200}
			case "3":
				data = api.Player{Channels: p.Channels, Queue: []api.Song{}, Volume: 100}
			}
		case "player":
			switch r.Action {
			case "pause":
				p.Position, p.Paused = position(), true
			case "resume":
				p.Paused, begin = false, time.Now().Add(-time.Duration(p.Position)*time.Second)
			case "skip":
				next()
			case "volume":
				p.Volume = int(r.Amount)
			case "remove":
				p.Queue = slices.Delete(slices.Clone(p.Queue), int(r.Amount)-1, int(r.Amount))
			case "shuffle":
				p.Queue = slices.Clone(p.Queue)
				slices.Reverse(p.Queue)
			case "stop", "leave":
				p.Current, p.Queue = nil, nil
				if r.Action == "leave" {
					p.Channel = ""
				}
			}
			data = api.Reply{Text: map[string]string{"skip": "Skipped.", "stop": "Stopped.", "leave": "Left the voice channel.", "shuffle": "Shuffled."}[r.Action]}
		case "play":
			time.Sleep(700 * time.Millisecond)
			if strings.Contains(r.Text, "error") {
				fail = "I couldn't find that song. Try other words."
				break
			}
			add := song(r.Text, "Someone", "none", 200)
			if i := slices.IndexFunc(songs, func(s api.Song) bool { return s.URL == r.Text }); i >= 0 {
				add = songs[i]
			}
			if p.Queue = append(slices.Clone(p.Queue), add); p.Current == nil {
				next()
			}
			data = api.Reply{Text: "Added " + add.Title + " to the queue."}
		case "search":
			time.Sleep(400 * time.Millisecond)
			found := slices.Clone(songs)
			found[1].Blocked = true
			if strings.Contains(r.Text, "nothing") {
				found = found[:0]
			}
			data = found
		case "server":
			data = server
		case "members":
			out := api.Members{}
			for _, m := range people {
				if strings.Contains(m.Tag, strings.ToLower(r.Text)) {
					out.Members = append(out.Members, m)
				}
			}
			out.Total = len(out.Members)
			data = out
		case "member":
			data = *person()
		case "rank":
			m := person()
			switch r.Action {
			case "addxp":
				m.Rank.XP += int64(r.Amount)
			case "reset":
				m.Rank.Level, m.Rank.XP = 1, 0
			}
		case "mod":
			switch m := person(); r.Action {
			case "timeout":
				m.Timeout = new(time.Now().Add(time.Duration(r.Amount) * time.Minute))
			case "untimeout":
				m.Timeout = nil
			case "unban":
				bans = nil
			case "ban":
				fail = "I can't ban them: their role is above mine."
			}
		case "bans":
			data = bans
		case "lockdown":
			server.Lockdown = r.On
		case "staff":
			server.Roles = slices.Clone(server.Roles)
			for i := range server.Roles {
				if role := &server.Roles[i]; role.ID == r.Entry {
					role.Mods = r.Action == "add"
				}
			}
			if r.Action == "log" {
				server.Log, server.Warnings = r.Channel, nil
				if r.Channel == "1" {
					server.Warnings = []string{"Everyone in the server can read the log channel. Make it private."}
				}
			}
		case "reward":
			if server.Rewards = slices.DeleteFunc(slices.Clone(server.Rewards), func(x api.Reward) bool { return x.Role == r.Entry }); r.Level > 0 {
				server.Rewards = append(server.Rewards, api.Reward{Role: r.Entry, Level: int64(r.Level)})
			}
		case "welcome":
			if r.Action == "role" {
				server.NewRole = r.Entry
			} else {
				server.Greeting = &api.Greeting{On: r.On, Channel: r.Channel, Text: r.Text}
			}
		case "rolemenu":
			if server.RoleMenu = nil; r.Action == "save" {
				server.RoleMenu = &api.RoleMenu{Channel: r.Channel, Text: r.Text, Roles: r.Roles}
			}
		case "filter":
			keep := func(w string) bool { return w == r.Text }
			server.Block, server.Allow = slices.DeleteFunc(slices.Clone(server.Block), keep), slices.DeleteFunc(slices.Clone(server.Allow), keep)
			switch r.Action {
			case "block":
				server.Block = append(server.Block, r.Text)
			case "allow":
				server.Allow = append(server.Allow, r.Text)
			}
		case "blacklist":
			switch r.Action {
			case "list":
				data = blocked
			case "add":
				blocked = append(blocked, api.Blocked{ID: fmt.Sprint(time.Now().UnixNano()), Match: r.Match, Title: r.Title + r.Link, Artist: r.Artist, Reason: r.Reason, Platform: "Any", Added: time.Now()})
			case "remove":
				blocked = slices.DeleteFunc(blocked, func(b api.Blocked) bool { return b.ID == r.Entry })
			}
		case "presence":
			data = api.PresenceAnswer{Text: "Done.", Now: &now, Bot: &api.Named{ID: "1", Name: "Potato", Note: "potato"}}
		}
		if data == nil {
			data = []any{}
		}
		raw, _ := json.Marshal(data)
		out, _ := json.Marshal(api.Answer{ID: q.ID, Data: raw, Error: fail})
		fmt.Printf("%s\n", out)
	}
	os.Exit(0)
}
