// This is the program you start. It serves the dashboard (web/), installs what
// the bot needs, and starts, restarts and stops the bot. The dashboard so also
// works while the bot is off.
//
// It uses only Go's standard library and packages that do the same, so it runs
// before anything is installed.
package main

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"potatobot/internal/api"
)

// openFile has the running program's address and key, so starting it twice opens
// the same dashboard instead of a second bot.
const openFile = "data/gui_url"

// browserFile sends the browser to the login link.
const browserFile = "data/open.html"

func main() {
	log.SetFlags(0)
	// -start: also start the bot, and don't open a browser (start.command, start.bat, Docker)
	unattended := slices.Contains(os.Args[1:], "-start")
	if !exists(exampleFile) {
		log.Fatal("Start this from the bot's own folder, with gui.command or gui.bat.")
	}
	if link := alreadyOpen(); link != "" {
		if unattended {
			log.Print("The bot is already running. Its dashboard, only for you: ", link)
			return
		}
		log.Print("The dashboard is already running, opening it.")
		openBrowser(link)
		return
	}
	if unattended && settings().Token == "" {
		log.Print("No bot token. Open the dashboard with gui.command or gui.bat, or put yours in config.json (TOKEN).")
		os.Exit(78)
	}
	_ = os.MkdirAll("data", 0o700)
	_ = os.Chmod(configFile, 0o600) // a copy made by hand can be read by everyone on this computer
	closeOldTunnel()
	setPath()
	listeners, port, err := listen()
	if err != nil {
		log.Fatalf("Could not start the dashboard: %v", err)
	}
	private, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("Could not start the dashboard: %v", err)
	}
	ctx, quit := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer quit()
	run := newRunner()
	run.echo = unattended
	s := newSite(port, run, newTunnel(private, run.log, run.changed), quit)
	s.key = rand.Text()
	if err := os.WriteFile(openFile, []byte("http://127.0.0.1:"+port+" "+s.key), 0o600); err != nil {
		log.Printf("Could not save %s: %v", openFile, err)
	}
	srv := s.server()
	srv.BaseContext = func(net.Listener) context.Context { return ctx } // live calls end when we do
	for _, ln := range append(listeners, private) {
		go func() { _ = srv.Serve(ln) }()
	}

	link, failed := s.localLink(), false
	log.Printf("The dashboard: %s", link)
	log.Print("   This link is only for you, on this computer. It works once, within 10 minutes.")
	log.Print("   Keep this window open: closing it stops the bot.")
	if unattended {
		run.onFail = func() {
			if !run.wasOnline() { // later on, the owner can still repair it on the dashboard
				failed = true
				quit()
			}
		}
		if err := run.start(); err != nil {
			log.Print(err)
		}
	} else {
		openBrowser(link)
	}
	<-ctx.Done()
	log.Print("Stopping...")
	run.stop()
	s.tunnel.want(false)
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(closeCtx)
	_ = os.Remove(openFile)
	_ = os.Remove(browserFile)
	if failed {
		os.Exit(78)
	}
}

// listen opens the dashboard's port: always for this computer, and wider only if
// panel_bind says so.
func listen() (all []net.Listener, port string, err error) {
	c := settings()
	port = strconv.Itoa(c.PanelPort)
	first, wider := "127.0.0.1", ""
	if ip := net.ParseIP(c.PanelBind); ip != nil && ip.IsUnspecified() {
		first = c.PanelBind // that includes this computer
	} else if ip != nil && !ip.IsLoopback() {
		wider = c.PanelBind
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(first, port))
	if err != nil {
		log.Printf("Port %s is taken by another program, so the dashboard uses another one. Change panel_port in config.json to choose it yourself.", port)
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return nil, "", err
		}
		_, port, _ = net.SplitHostPort(ln.Addr().String())
	}
	all = append(all, ln)
	if wider != "" {
		if ln, err := net.Listen("tcp", net.JoinHostPort(wider, port)); err != nil {
			log.Printf("Could not use panel_bind %s: %v", wider, err)
		} else {
			all = append(all, ln)
		}
	}
	return all, port, nil
}

// alreadyOpen asks a running dashboard for a new login link.
func alreadyOpen() string {
	raw, err := os.ReadFile(openFile)
	if err != nil {
		return ""
	}
	base, key, ok := strings.Cut(strings.TrimSpace(string(raw)), " ")
	if !ok || !strings.HasPrefix(base, "http://127.0.0.1:") {
		return ""
	}
	req, err := http.NewRequest("POST", base+"/local-link", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("X-Key", key)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	link, err := io.ReadAll(io.LimitReader(resp.Body, 1000))
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(string(link), base+"/#login=") {
		return ""
	}
	return string(link)
}

// browserPage writes browserFile and returns its link. Everyone on this computer
// can see the browser's command line, so the login link can't be in it.
func browserPage(address string) (string, error) {
	path, err := filepath.Abs(browserFile)
	if err != nil {
		return "", err
	}
	_ = os.Remove(path) // an old file would keep its permissions
	page := `<!doctype html><meta charset="utf-8"><title>Dashboard</title><meta http-equiv="refresh" content="0;url=` + address + `"><a href="` + address + `">Open the dashboard</a>`
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		return "", err
	}
	path = "/" + strings.TrimPrefix(filepath.ToSlash(path), "/") // Windows: /C:/...
	return (&url.URL{Scheme: "file", Path: path}).String(), nil
}

func openBrowser(address string) {
	link, err := browserPage(address)
	if err == nil {
		name, args := "xdg-open", []string{link}
		switch runtime.GOOS {
		case "darwin":
			name = "open"
		case "windows":
			name, args = "rundll32", []string{"url.dll,FileProtocolHandler", link}
		}
		err = exec.Command(name, args...).Start()
	}
	if err != nil {
		log.Printf("Could not open the browser: %v", err)
	}
}

/* ---------------- tools ---------------- */

func tools() []api.Tool {
	has := func(name string) bool { _, err := exec.LookPath(name); return err == nil }
	tool := func(name, what string, ok, optional bool) api.Tool {
		return api.Tool{Name: name, What: what, OK: ok, Optional: optional}
	}
	play := []api.Tool{
		tool("yt-dlp", "finds and downloads songs", has("yt-dlp"), false),
		tool("ffmpeg", "converts audio", has("ffmpeg"), false),
		tool("deno", "needed for YouTube", has("deno"), false),
		tool("cloudflared", "opens the dashboard from anywhere", has("cloudflared"), true),
	}
	if readyToRun() {
		return play
	}
	return append([]api.Tool{
		tool("Go", "builds the bot", has("go"), false),
		tool("Opus and compiler", "Discord's audio format", has("pkg-config") && hasOpus() && (has("gcc") || has("clang")), false),
		tool("libdave", "Discord's voice encryption", exists(davePC()), false),
	}, play...)
}

// readyToRun: the bot came already built, like in Docker, so there's nothing to
// build it with.
func readyToRun() bool {
	_, err := exec.LookPath("go")
	return err != nil && exists(botExe())
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func hasOpus() bool {
	for _, dir := range filepath.SplitList(pkgConfigPath()) {
		if exists(filepath.Join(dir, "opus.pc")) {
			return true
		}
	}
	if runtime.GOOS != "linux" {
		return false
	}
	return exec.Command("pkg-config", "--exists", "opus").Run() == nil
}

func msys() string {
	if d := os.Getenv("MSYS2_DIR"); d != "" {
		return d
	}
	return `C:\msys64`
}

func davePC() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(".deps", "lib", "pkgconfig", "dave.pc")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "lib", "pkgconfig", "dave.pc")
}

func pkgConfigPath() string {
	dave, _ := filepath.Abs(filepath.Dir(davePC()))
	dirs := []string{dave}
	if runtime.GOOS == "windows" {
		dirs = append(dirs, filepath.Join(msys(), "ucrt64", "lib", "pkgconfig"))
	} else {
		dirs = append(dirs, "/opt/homebrew/lib/pkgconfig", "/usr/local/lib/pkgconfig")
	}
	if p := os.Getenv("PKG_CONFIG_PATH"); p != "" && !strings.HasPrefix(p, dave) {
		dirs = append(dirs, p)
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

var originalPath = os.Getenv("PATH")

// setPath finds programs that were installed after this window was opened.
func setPath() {
	wd, _ := os.Getwd()
	var dirs []string
	if runtime.GOOS == "windows" {
		local, pf := os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")
		dirs = []string{filepath.Join(wd, ".deps", "bin"), filepath.Join(msys(), "ucrt64", "bin"),
			filepath.Join(local, "Microsoft", "WinGet", "Links"), filepath.Join(pf, "WinGet", "Links"),
			filepath.Join(pf, "Go", "bin"), filepath.Join(os.Getenv("ProgramFiles(x86)"), "cloudflared")}
		// where Windows doesn't allow winget's shortcuts, programs stay in their own folder
		for _, exe := range []string{"*.exe", `*\bin\*.exe`} {
			found, _ := filepath.Glob(filepath.Join(local, "Microsoft", "WinGet", "Packages", "*", exe))
			for _, f := range found {
				switch filepath.Base(f) {
				case "yt-dlp.exe", "ffmpeg.exe", "deno.exe":
					dirs = append(dirs, filepath.Dir(f))
				}
			}
		}
	} else {
		dirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}
	}
	dirs = append(dirs, originalPath, filepath.Join(wd, ".deps", "go", "bin"))
	_ = os.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
}
