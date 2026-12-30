package web

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

// The finished website is committed next to its source. This finds a change
// in the source that wasn't built.
func TestDistIsBuiltFromThisSource(t *testing.T) {
	files := []string{".cargo/config.toml", "Cargo.lock", "Cargo.toml", "Trunk.toml", "icon.svg", "index.html", "style.css"}
	if err := fs.WalkDir(os.DirFS("."), "src", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	h := sha256.New()
	for _, name := range files {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s\n%s\n", name, strings.ReplaceAll(string(raw), "\r\n", "\n")) // Git on Windows may change line ends
	}
	want := fmt.Sprintf("%x\n", h.Sum(nil))
	if os.Getenv("UPDATE") != "" {
		if err := os.WriteFile("dist/built-from.txt", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile("dist/built-from.txt")
	if strings.TrimSpace(string(got)) != strings.TrimSpace(want) {
		t.Error("web/ was changed without building it. Run web/build.sh")
	}
}

// Compilers like to leave the paths of the computer in what they build.
func TestDistHasNoPrivatePaths(t *testing.T) {
	if _, err := Files.ReadFile("dist/licenses.txt"); err != nil {
		t.Error("the licences of what's in the website are missing: ", err)
	}
	if err := fs.WalkDir(Files, "dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := Files.ReadFile(path)
		for _, bad := range []string{"/Users/", "/home/", `:\Users\`} {
			if i := bytes.Index(raw, []byte(bad)); i >= 0 {
				t.Errorf("%s has a path of the computer it was built on: %q. Use web/build.sh", path, raw[i:min(i+40, len(raw))])
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
