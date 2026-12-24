package organs

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var (
	carrier = netip.MustParsePrefix("100.64.0.0/10")
	// public is swapped in tests, which only have a local server
	public = func(a netip.Addr) bool {
		a = a.Unmap()
		return a.IsGlobalUnicast() && !a.IsPrivate() && !carrier.Contains(a)
	}
	hidden = regexp.MustCompile(`(?is)<script\b.*?</script>|<style\b.*?</style>|<!--.*?-->`)
	tags   = regexp.MustCompile(`<[^>]*>`)
	blank  = regexp.MustCompile(`\n\s*\n+`)
)

func (b *Body) fetch(ctx context.Context, task, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return "", errors.New("refused: only http and https")
	}
	// a URL can carry project text out, so you see it first
	if !b.Web && !b.approve(ctx, fmt.Sprintf("[%s] wants to fetch: %q", task, url)) {
		return "", errors.New("the user refused this fetch")
	}
	// checked on the resolved address, so a name cannot point inward
	dial := &net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil || !public(a.Addr()) {
			return errors.New("refused: not a public address")
		}
		return nil
	}}
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: dial.DialContext, DisableKeepAlives: true},
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) > 5 || (!b.Web && next.URL.Host != via[0].URL.Host) {
				return fmt.Errorf("redirected to %s, fetch that if you want it", next.URL)
			}
			return nil
		}}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	text := string(data)
	if strings.Contains(res.Header.Get("content-type"), "html") {
		text = html.UnescapeString(tags.ReplaceAllString(hidden.ReplaceAllString(text, ""), ""))
		text = blank.ReplaceAllString(text, "\n\n")
	}
	return text, nil
}
