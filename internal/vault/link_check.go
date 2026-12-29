package vault

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

type LinkFinding struct {
	Category  string           `json:"category"`
	Status    int              `json:"status,omitempty"`
	Bookmarks []HealthBookmark `json:"bookmarks"`
}

type LinkReport struct {
	Total      int           `json:"total"`
	OK         int           `json:"ok"`
	Unreadable int           `json:"unreadable"`
	Findings   []LinkFinding `json:"findings"`
}

// CheckLinks checks the supplied snapshot without opening or changing vault files.
func CheckLinks(ctx context.Context, data Snapshot) (LinkReport, error) {
	client := linkClient()
	defer client.CloseIdleConnections()
	return checkLinks(ctx, data, client)
}

func checkLinks(ctx context.Context, data Snapshot, client *http.Client) (LinkReport, error) {
	type target struct {
		url     *url.URL
		finding LinkFinding
	}
	var targets []target
	index := map[string]int{}
	for _, b := range data.Bookmarks {
		if b.Kind == "trash" || b.Status == "trashed" {
			continue
		}
		link, err := url.Parse(b.URL)
		key := b.URL
		if err == nil {
			link.Fragment, link.RawFragment = "", ""
			key = link.String()
		}
		i, found := index[key]
		if !found {
			i = len(targets)
			index[key] = i
			targets = append(targets, target{url: link})
		}
		item := HealthBookmark{Path: b.Path, Title: b.Title}
		if b.Kind == "filed" && b.Status == "active" && b.TrashedFrom == "" {
			item.Revision = b.Revision
		}
		targets[i].finding.Bookmarks = append(targets[i].finding.Bookmarks, item)
	}

	const workers = 4
	var wg sync.WaitGroup
	for worker := range min(workers, len(targets)) {
		wg.Go(func() {
			for i := worker; i < len(targets) && ctx.Err() == nil; i += workers {
				t := &targets[i]
				t.finding.Category, t.finding.Status = probeLink(ctx, client, t.url)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return LinkReport{}, err
	}
	report := LinkReport{Total: len(targets), Unreadable: data.Totals["skipped"]}
	for _, t := range targets {
		if t.finding.Category == "" {
			report.OK++
		} else {
			if t.finding.Category != "confirmed" {
				for i := range t.finding.Bookmarks {
					t.finding.Bookmarks[i].Revision = ""
				}
			}
			report.Findings = append(report.Findings, t.finding)
		}
	}
	return report, nil
}

func probeLink(ctx context.Context, client *http.Client, link *url.URL) (string, int) {
	if !eligibleLink(link) {
		return "skipped", 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.String(), nil)
	if err != nil {
		return "skipped", 0
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errNonPublicLink) {
			return "skipped", 0
		}
		return "transient", 0
	}
	resp.Body.Close()
	code := resp.StatusCode
	switch {
	case code >= 200 && code < 300:
		return "", code
	case confirmedBrokenStatus(code):
		return "confirmed", code
	case code == 401 || code == 403 || code == 407:
		return "auth", code
	case code == 429:
		return "rate", code
	case code == 408 || code >= 500:
		return "transient", code
	default:
		return "other", code
	}
}

func confirmedBrokenStatus(code int) bool {
	return code == 404 || code == 410 || code == 451
}

var (
	errNonPublicLink    = errors.New("link check permits only public web destinations")
	errTooManyRedirects = errors.New("too many link redirects")
	errFilteredLink     = fmt.Errorf("%w: a DNS filter returned no address", errNonPublicLink)
)

func eligibleLink(link *url.URL) bool {
	if link == nil || link.Hostname() == "" || link.User != nil {
		return false
	}
	port := link.Port()
	return link.Scheme == "http" && (port == "" || port == "80") ||
		link.Scheme == "https" && (port == "" || port == "443")
}

func linkClient() *http.Client {
	transport := &http.Transport{
		DialContext:            dialPublicLink,
		MaxConnsPerHost:        2,
		IdleConnTimeout:        15 * time.Second,
		MaxResponseHeaderBytes: 128 << 10,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !eligibleLink(req.URL) {
				return errNonPublicLink
			}
			if len(via) > 6 {
				return errTooManyRedirects
			}
			req.Header.Del("Referer")
			return nil
		},
	}
}

func dialPublicLink(ctx context.Context, network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errNonPublicLink
	}
	for _, ip := range ips {
		// DNS filters answer 0.0.0.0 or :: for a blocked name.
		if ip.Unmap().IsUnspecified() {
			return nil, errFilteredLink
		}
		if !publicLinkIP(ip) {
			return nil, errNonPublicLink
		}
	}
	// Dial the addresses already checked above. Do not resolve the hostname again.
	dialer := net.Dialer{Timeout: 2 * time.Second}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

var nonPublicLinkRanges = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicLinkIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.Is6() && !publicIPv6.Contains(ip) {
		return false
	}
	for _, prefix := range nonPublicLinkRanges {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
