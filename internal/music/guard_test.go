package music

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
)

// fakeCheck takes the place of checkAddress while a test has one. Tests can't
// change checkAddress itself: the guard may still be opening a spare connection
// in the background after the request that wanted it is done.
var (
	fakeCheck atomic.Pointer[func(network, address string, c syscall.RawConn) error]
	realCheck = checkAddress
)

func init() {
	checkAddress = func(network, address string, c syscall.RawConn) error {
		if fake := fakeCheck.Load(); fake != nil {
			return (*fake)(network, address, c)
		}
		return realCheck(network, address, c)
	}
}

func TestPrivateIP(t *testing.T) {
	old := ownAddrs
	defer func() { ownAddrs = old }()
	ownAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: net.CIDRMask(24, 32)}, &net.IPNet{IP: net.ParseIP("2606:4700:1:2::5"), Mask: net.CIDRMask(64, 128)}}, nil
	}
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "10.1.2.3": true, "192.168.1.1": true, "172.16.0.1": true, "169.254.169.254": true,
		"0.0.0.0": true, "::": true, "fe80::1": true, "fd00::1": true, "::ffff:127.0.0.1": true, "::ffff:192.168.0.1": true,
		"100.64.0.1": true, "224.0.0.1": true, "255.255.255.255": true, "ff02::1": true,
		"64:ff9b::7f00:1": true, "64:ff9b::c0a8:101": true, "64:ff9b:1::1": true, "2002:7f00:1::": true, "2001:0:1::1": true, "fec0::1": true, // IPv4 or home addresses in disguise
		"203.0.113.5": true, "2606:4700:1:2::9": true, // this computer, and what's next to it
		"203.0.113.6": false, "2606:4700:1:3::9": false, "64:ff9b::101:101": false,
		"1.1.1.1": false, "142.250.1.1": false, "2606:4700::1111": false, "100.128.0.1": false,
	} {
		if got := privateIP(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: private is %v", ip, got)
		}
	}
}

// The guard has to refuse private addresses also when a public site leads there.
func TestGuard(t *testing.T) {
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "router password") }))
	defer secret.Close()
	secretTLS := httptest.NewTLSServer(secret.Config.Handler)
	defer secretTLS.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/song" {
			_, _ = io.WriteString(w, "music")
			return
		}
		http.Redirect(w, r, map[string]string{"/http": secret.URL, "/https": secretTLS.URL}[r.URL.Path], http.StatusFound)
	}))
	defer public.Close()

	proxy := httptest.NewServer(guard())
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	c := &http.Client{Transport: &http.Transport{Proxy: func(r *http.Request) (*url.URL, error) { return proxyURL, nil }, // also for localhost
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	get := func(link string) string {
		resp, err := c.Get(link)
		if err != nil {
			return "error: " + err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	for _, link := range []string{secret.URL, secretTLS.URL, public.URL + "/song", "http://localhost:" + strings.Split(public.URL, ":")[2] + "/song"} {
		if got := get(link); strings.Contains(got, "password") || strings.Contains(got, "music") {
			t.Errorf("%s got through: %s", link, got)
		}
	}
	// pretend the first site is on the internet
	defer fakeCheck.Store(nil)
	onlyPublic := func(network, address string, c syscall.RawConn) error {
		if address == public.Listener.Addr().String() {
			return nil
		}
		return realCheck(network, address, c)
	}
	fakeCheck.Store(&onlyPublic)
	if got := get(public.URL + "/song"); got != "music" {
		t.Errorf("a public site: %s", got)
	}
	for _, path := range []string{"/http", "/https"} {
		if got := get(public.URL + path); strings.Contains(got, "password") {
			t.Errorf("the redirect %s got through", path)
		}
	}
	// and encrypted connections
	allow := func(string, string, syscall.RawConn) error { return nil }
	fakeCheck.Store(&allow)
	if got := get(secretTLS.URL); got != "router password" {
		t.Errorf("https through the guard: %s", got)
	}
	// it isn't a website itself
	resp, err := http.Get(proxy.URL + "/")
	if err != nil || resp.StatusCode != 404 {
		t.Errorf("%v %v", resp, err)
	}
	if _, err := net.Dial("tcp", proxyURL.Host); err != nil {
		t.Error(err)
	}
}
