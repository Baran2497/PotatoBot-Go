//go:build ignore

// Writes dist/licenses.txt: the licences of the Rust packages inside the
// website. They all ask for that. web/build.sh runs it.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// allowed are the licences that fit this project's own (MIT). A package under
// another one stops the build, so somebody reads it first.
var allowed = []string{"MIT", "Zlib", "Unicode-3.0", "BSL-1.0", "CC0-1.0", "Apache-2.0"}

var licenseRe = regexp.MustCompile(`(?i)^(licen[sc]e|copying|unlicense|notice)`)

type pkg struct {
	ID, Name, Version, License, Repository string
	Authors                                []string
	Manifest                               string `json:"manifest_path"`
	Targets                                []struct{ Kind []string }
}

func main() {
	raw, err := exec.Command("cargo", "metadata", "--locked", "--format-version", "1", "--filter-platform", "wasm32-unknown-unknown").Output()
	if err != nil {
		log.Fatal("cargo metadata: ", err)
	}
	var meta struct {
		Packages []pkg
		Resolve  struct {
			Root  string
			Nodes []struct {
				ID   string
				Deps []struct {
					Pkg   string
					Kinds []struct{ Kind *string } `json:"dep_kinds"`
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		log.Fatal(err)
	}
	pkgs, needs := map[string]pkg{}, map[string][]string{}
	for _, p := range meta.Packages {
		pkgs[p.ID] = p
	}
	for _, n := range meta.Resolve.Nodes {
		for _, d := range n.Deps {
			for _, k := range d.Kinds {
				if k.Kind == nil { // not only for tests or for building
					needs[n.ID] = append(needs[n.ID], d.Pkg)
				}
			}
		}
	}
	// everything that ends up in the website; macros only run while building
	var used []pkg
	seen := map[string]bool{}
	var add func(id string)
	add = func(id string) {
		p := pkgs[id]
		if seen[id] || slices.Contains(p.Targets[0].Kind, "proc-macro") {
			return
		}
		seen[id] = true
		if id != meta.Resolve.Root {
			used = append(used, p)
		}
		for _, d := range needs[id] {
			add(d)
		}
	}
	add(meta.Resolve.Root)
	slices.SortFunc(used, func(a, b pkg) int { return strings.Compare(a.Name+a.Version, b.Name+b.Version) })

	var out strings.Builder
	out.WriteString("The dashboard's website contains these Rust packages. Thank you!\n\n")
	texts, order := map[string][]string{}, []string{}
	email := regexp.MustCompile(` ?<[^>]*>`)
	for _, p := range used {
		if !slices.ContainsFunc(allowed, func(l string) bool { return strings.Contains(p.License, l) }) {
			log.Fatalf("%s has the licence %q: check that it fits, then add it to web/licenses.go", p.Name, p.License)
		}
		name := p.Name + " " + p.Version
		fmt.Fprintf(&out, "%s (%s) %s %s\n", name, p.License, email.ReplaceAllString(strings.Join(p.Authors, ", "), ""), p.Repository)
		dir, err := os.ReadDir(filepath.Dir(p.Manifest))
		if err != nil {
			log.Fatal(err)
		}
		var files []string
		for _, f := range dir {
			if licenseRe.MatchString(f.Name()) {
				files = append(files, f.Name())
			}
		}
		// where one can choose, the MIT licence is the one used here
		if mit := slices.IndexFunc(files, func(f string) bool { return strings.Contains(strings.ToUpper(f), "MIT") }); mit >= 0 {
			files = files[mit : mit+1]
		}
		for _, f := range files {
			b, err := os.ReadFile(filepath.Join(filepath.Dir(p.Manifest), f))
			if err != nil {
				log.Fatal(err)
			}
			text := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
			if texts[text] == nil {
				order = append(order, text)
			}
			texts[text] = append(texts[text], name)
		}
	}
	for _, text := range order {
		fmt.Fprintf(&out, "\n%s\n%s\n\n%s\n", strings.Repeat("=", 72), strings.Join(texts[text], ", "), text)
	}
	if err := os.WriteFile("dist/licenses.txt", []byte(out.String()), 0o644); err != nil {
		log.Fatal(err)
	}
}
