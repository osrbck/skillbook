package deepsearch

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var urlIn = regexp.MustCompile("https?://[^" + spaces + "<>\\]\\[)\"'`]+")

// urlsIn is every link a document cites, by address.
func urlsIn(path string) []string {
	seen, urls := map[string]bool{}, []string{}
	for _, u := range urlIn.FindAllString(readText(path), -1) {
		if u = strings.TrimRight(u, ".,;:!?*_"); !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	sort.Strings(urls)
	return urls
}

// Addresses that belong to this machine, its own network or nobody: a link check must not
// become a way to reach them.
var localNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
		"192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"::/127", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "fc00::/7", "fe80::/10"} {
		_, n, _ := net.ParseCIDR(cidr)
		nets = append(nets, n)
	}
	return nets
}()

func isPublic(host string) bool {
	if host == "" {
		return false
	}
	if os.Getenv("DEEPSEARCH_ALLOW_LOCAL") != "" { // tests only
		return true
	}
	addrs, err := net.LookupHost(host)
	if err != nil {
		return true // does not resolve: the request will say so
	}
	for _, a := range addrs {
		zoneless, _, _ := strings.Cut(a, "%")
		ip := net.ParseIP(zoneless)
		if v4 := ip.To4(); v4 != nil {
			ip = v4 // an IPv4 address written as IPv6 is judged as what it is
		}
		for _, n := range localNets {
			if ip == nil || n.Contains(ip) {
				return false
			}
		}
	}
	return true
}

var errNotFollowed = errors.New("redirect not followed")

// linkStatus is ok, dead (the page is not there) or unverified (the site would not say). No
// model is involved.
func linkStatus(link string) string {
	parsed, err := url.Parse(link)
	if err != nil || !isPublic(parsed.Hostname()) {
		return "unverified"
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !isPublic(req.URL.Hostname()) {
			return errNotFollowed
		}
		return nil
	}}
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequest(method, link, nil)
		if err != nil {
			return "unverified"
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; link-check)")
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Range", "bytes=0-2047")
		resp, err := client.Do(req)
		if err != nil {
			var dns *net.DNSError
			if errors.As(err, &dns) {
				return "dead"
			}
			if method == http.MethodHead && errors.Is(err, errNotFollowed) {
				continue
			}
			return "unverified"
		}
		resp.Body.Close()
		switch code := resp.StatusCode; {
		case code >= 200 && code < 300:
			return "ok"
		case code == http.StatusNotFound || code == http.StatusGone:
			return "dead"
		case method == http.MethodGet:
			return "unverified"
		} // many sites refuse HEAD: ask properly
	}
	return "unverified"
}

func linksFile(run string) string { return filepath.Join(run, ".work", "links.json") }

// checkLinks opens every link of these documents once and remembers the answer in the run.
func checkLinks(run string, crew *dict, paths []string) *dict {
	known := readJSON(linksFile(run))
	if known == nil {
		known = obj()
	}
	if (crew.has("link_check") && !crew.is("link_check")) || os.Getenv("DEEPSEARCH_OFFLINE") != "" {
		return known
	}
	seen, fresh := map[string]bool{}, []string{}
	for _, p := range paths {
		for _, u := range urlsIn(p) {
			if !known.has(u) && !seen[u] {
				seen[u] = true
				fresh = append(fresh, u)
			}
		}
	}
	if len(fresh) == 0 {
		return known
	}
	sort.Strings(fresh)
	fresh = fresh[:min(len(fresh), 400)]
	status := make([]string, len(fresh))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 12)
	for i, u := range fresh {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			status[i] = linkStatus(u)
			<-slots
		}()
	}
	wg.Wait()
	for i, u := range fresh {
		known.set(u, status[i])
	}
	writeJSON(linksFile(run), known)
	return known
}

// deadLinks lists the links of a document that were checked and did not open.
func deadLinks(run, path string) []string {
	known := readJSON(linksFile(run))
	dead := []string{}
	for _, u := range urlsIn(path) {
		if known.str(u) == "dead" {
			dead = append(dead, u)
		}
	}
	return dead
}
