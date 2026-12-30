package music

// The guard is a small proxy that yt-dlp and ffmpeg go through. They open links
// that anyone in a server can type, and follow wherever those lead: redirects,
// playlists, stream addresses. Only the moment of connecting shows where a link
// really goes, so that's where private addresses (this computer, the home
// network) are refused.

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"
)

var errPrivate = errors.New("I can't play links to private addresses")

var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96") // IPv4 on networks that only have IPv6
	notPublic = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"),                                      // inside providers' networks and VPNs
		netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("fec0::/10"), // home networks
		netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"), // old tunnels to IPv4
	}
	ownAddrs = net.InterfaceAddrs // replaced in tests
)

func privateIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if nat64.Contains(ip) {
		raw := ip.As16()
		ip = netip.AddrFrom4([4]byte(raw[12:]))
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return true
	}
	// with IPv6, a computer and everything else at home have public addresses too
	own, _ := ownAddrs()
	return slices.ContainsFunc(own, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && (n.IP.Equal(ip.AsSlice()) || ip.Is6() && n.IP.To4() == nil && n.Contains(ip.AsSlice()))
	})
}

// checkAddress runs just before a connection is made, with the final address.
var checkAddress = func(_, address string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(address)
	if err != nil || privateIP(a.Addr()) {
		return errPrivate
	}
	return nil
}

// guardURL starts the guard the first time it's needed. "" = there's none:
// this computer reaches the internet through a proxy of its own.
// shortcut: only sees a proxy in the environment, not in the system's settings;
// if someone needs that, let the guard pass its connections on to it.
var guardURL = sync.OnceValue(func() string {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		if os.Getenv(k) != "" {
			return ""
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("Couldn't start the link guard: %v", err)
		return "http://127.0.0.1:1" // nothing gets through, instead of everything
	}
	srv := &http.Server{Handler: guard(), ReadHeaderTimeout: 10 * time.Second}
	go func() { log.Printf("The link guard stopped: %v", srv.Serve(ln)) }()
	return "http://" + ln.Addr().String()
})

// guardedHTTP is for requests of our own to addresses from a lookup.
var guardedHTTP = sync.OnceValue(func() *http.Client {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment, IdleConnTimeout: 30 * time.Second}
	if g, err := url.Parse(guardURL()); err == nil && g.Host != "" {
		t.Proxy = func(*http.Request) (*url.URL, error) { return g, nil }
	}
	return &http.Client{Transport: t}
})

func guard() http.Handler {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, c syscall.RawConn) error {
		return checkAddress(network, address, c)
	}}
	plain := &httputil.ReverseProxy{
		Rewrite:   func(*httputil.ProxyRequest) {}, // the request already says where it goes
		Transport: &http.Transport{DialContext: dialer.DialContext, IdleConnTimeout: 30 * time.Second},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, err.Error(), http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			if r.URL.Host == "" { // a request for the guard itself
				http.NotFound(w, r)
				return
			}
			plain.ServeHTTP(w, r)
			return
		}
		tunnel(w, r, dialer.DialContext)
	})
}

// tunnel connects the caller to the site and passes everything on, both ways.
func tunnel(w http.ResponseWriter, r *http.Request, dial func(ctx context.Context, network, address string) (net.Conn, error)) {
	site, err := dial(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	defer site.Close()
	client, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(site, buf) // buf may already hold the first bytes
		site.Close()              // the caller is gone, which also ends the copy below
	}()
	_, _ = io.Copy(client, site)
}
