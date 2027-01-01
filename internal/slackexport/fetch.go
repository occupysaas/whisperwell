package slackexport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/occupysaas/whisperwell/internal/outbound"
)

// sites are where Slack keeps files and pictures. Nothing else is asked for anything.
var sites = []string{"files.slack.com", "ca.slack-edge.com", "avatars.slack-edge.com"}

var errGone = errors.New("the file isn't there any more")

func atSlack(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && slices.Contains(sites, u.Hostname())
}

func client() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		Transport: outbound.Transport(func(to netip.AddrPort) error {
			if !outbound.Public(to.Addr()) {
				return errors.New("Slack isn't in a local network")
			}
			return nil
		}),
		CheckRedirect: func(r *http.Request, before []*http.Request) error {
			if len(before) > 3 || !atSlack(r.URL.String()) {
				return http.ErrUseLastResponse // such as a page to sign in
			}
			return nil
		},
	}
}

// fetch saves what is at an address of Slack's. page says whether it can be a web page.
func (c *converter) fetch(ctx context.Context, address, name string, page bool) error {
	if !atSlack(address) {
		return errGone
	}
	for try := 0; ; try++ {
		wait, err := c.fetchOnce(ctx, address, name, page)
		if wait == 0 || try == 4 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// fetchOnce returns how long to wait if it's worth another try.
func (c *converter) fetchOnce(ctx context.Context, address, name string, page bool) (wait time.Duration, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, errGone
	}
	res, err := c.http.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return time.Second, errGone // the error would have the address, with its key
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		seconds, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return time.Duration(min(max(seconds, 1), 120)) * time.Second, errGone
	case res.StatusCode >= 500:
		return 2 * time.Second, errGone
	case res.StatusCode != http.StatusOK || !page && strings.HasPrefix(res.Header.Get("Content-Type"), "text/html"):
		return 0, errGone
	}
	f, err := c.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	disk := &written{to: f}
	_, err = io.Copy(disk, res.Body)
	if closed := f.Close(); closed != nil {
		disk.err = errors.Join(disk.err, closed)
	}
	if err != nil || disk.err != nil {
		_ = c.root.Remove(name)
		if disk.err != nil {
			return 0, disk.err // such as a full disk, which isn't Slack's fault
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return time.Second, errGone
	}
	return 0, nil
}

// written remembers that this computer, and not Slack, had a problem.
type written struct {
	to  io.Writer
	err error
}

func (w *written) Write(p []byte) (int, error) {
	n, err := w.to.Write(p)
	w.err = err
	return n, err
}
