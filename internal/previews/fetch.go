// Adapted from Zulip: zerver/lib/url_preview/preview.py and
// zerver/lib/url_preview/parsers/, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Without oEmbed, and only what a page says
// about itself in its head. Addresses are limited, and pictures are saved here.

package previews

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	pageTime         = 10 * time.Second // to get a page and its picture
	mostHTML         = 2 << 20
	mostPicture      = 5 << 20
	mostRedirects    = 5
	longestTitle     = 200
	longestText      = 400
	pictureWidth     = 320
	pictureHeight    = 320
	longestPictureAt = 4000
)

// page is what there is to show of one. Without a title there is nothing.
type page struct {
	title, description string
	picture            []byte
	kind               string // of the picture
}

var errRefused = errors.New("the server doesn't open this address")

// ReadSites reads a list of sites such as https://issues.example.com,http://10.0.0.5:8080.
func ReadSites(text string) (sites []string, err error) {
	for part := range strings.SplitSeq(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		u, err := url.Parse(part)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("%q is not a site such as https://issues.example.com", part)
		}
		sites = append(sites, origin(u))
	}
	return sites, nil
}

// origin is the site of an address, always written the same way.
func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") + ":" + port
}

// fetcher opens pages without signing in anywhere.
type fetcher struct {
	sites            []string // can be in a local network
	listed, internet http.RoundTripper
	version          string
}

func newFetcher(sites []string, version string) *fetcher {
	return &fetcher{
		sites:    sites,
		listed:   outbound.Transport(func(netip.AddrPort) error { return nil }),
		internet: outbound.Transport(internetOnly),
		version:  version,
	}
}

func internetOnly(to netip.AddrPort) error {
	if to.Port() != 80 && to.Port() != 443 || !(outbound.Networks{}).Allows(to.Addr()) {
		return errRefused
	}
	return nil
}

// RoundTrip is asked for each redirect too, so that each goes only where it may.
func (f *fetcher) RoundTrip(r *http.Request) (*http.Response, error) {
	switch {
	case r.URL.Scheme != "http" && r.URL.Scheme != "https" || r.URL.User != nil:
		return nil, errRefused
	case slices.Contains(f.sites, origin(r.URL)):
		return f.listed.RoundTrip(r)
	}
	return f.internet.RoundTrip(r)
}

// get opens an address and reads at most this much of it.
func (f *fetcher) get(ctx context.Context, address, accept string, most int64, whole bool) (data []byte, kind string, at *url.URL, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", nil, err
	}
	r.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Whisperwell/"+f.version+"; link preview)")
	r.Header.Set("Accept", accept)
	client := http.Client{Transport: f, CheckRedirect: func(r *http.Request, before []*http.Request) error {
		r.Header.Del("Referer") // it would name the page before
		if len(before) > mostRedirects {
			return errRefused
		}
		return nil
	}}
	answer, err := client.Do(r)
	if err != nil {
		return nil, "", nil, err
	}
	defer func() { _ = answer.Body.Close() }()
	if answer.StatusCode != http.StatusOK {
		return nil, "", nil, fmt.Errorf("the site answered %d", answer.StatusCode)
	}
	if data, err = io.ReadAll(io.LimitReader(answer.Body, most+1)); err != nil {
		return nil, "", nil, err
	}
	if int64(len(data)) > most {
		if whole {
			return nil, "", nil, errors.New("it's too large")
		}
		data = data[:most]
	}
	return data, answer.Header.Get("Content-Type"), answer.Request.URL, nil
}

// open reads a page and its picture. A page with nothing to show is no error.
func (f *fetcher) open(ctx context.Context, address string) (page, error) {
	ctx, cancel := context.WithTimeout(ctx, pageTime)
	defer cancel()
	data, kind, at, err := f.get(ctx, address, "text/html,application/xhtml+xml", mostHTML, false)
	if err != nil {
		return page{}, err
	}
	if plain, _, err := mime.ParseMediaType(kind); err != nil || plain != "text/html" && plain != "application/xhtml+xml" {
		return page{}, nil
	}
	p, picture := read(data, kind)
	if p.title == "" {
		return page{}, nil
	}
	if to, err := at.Parse(picture); picture != "" && err == nil && len(picture) <= longestPictureAt {
		// Without its picture there is still the text.
		if data, _, _, err := f.get(ctx, to.String(), "image/png,image/jpeg,image/webp,image/gif", mostPicture, true); err == nil {
			p.picture, p.kind, _ = files.Smaller(ctx, bytes.NewReader(data), image.Pt(pictureWidth, pictureHeight))
		}
	}
	if p.description == "" && p.picture == nil {
		return page{}, nil // the name of an app that says nothing about the page
	}
	return p, nil
}

// read finds what a page says about itself, and the address of its picture.
func read(data []byte, kind string) (p page, picture string) {
	r, err := charset.NewReader(bytes.NewReader(data), kind)
	if err != nil {
		return page{}, ""
	}
	said := map[string]string{}
	tokens := html.NewTokenizer(r)
	tokens.SetMaxBuf(mostHTML)
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			first := func(names ...string) string {
				for _, n := range names {
					if said[n] != "" {
						return said[n]
					}
				}
				return ""
			}
			p.title = line(first("og:title", "title"), longestTitle)
			p.description = line(first("og:description", "description"), longestText)
			return p, strings.TrimSpace(first("og:image", "og:image:url"))
		case html.StartTagToken, html.SelfClosingTagToken:
			t := tokens.Token()
			attr := map[string]string{}
			for _, a := range t.Attr {
				if _, twice := attr[a.Key]; !twice {
					attr[a.Key] = a.Val
				}
			}
			switch t.Data {
			case "meta":
				for _, name := range []string{attr["property"], attr["name"]} {
					if name = strings.ToLower(strings.TrimSpace(name)); name != "" && name != "title" && said[name] == "" {
						said[name] = strings.TrimSpace(attr["content"])
					}
				}
			case "title":
				if said["title"] == "" && tokens.Next() == html.TextToken {
					said["title"] = strings.TrimSpace(tokens.Token().Data)
				}
			case "input":
				if strings.EqualFold(strings.TrimSpace(attr["type"]), "password") {
					return page{}, "" // it asks to sign in, and isn't the page that was meant
				}
			}
		}
	}
}

// line is a text on one line, without what could change the order of the text around it.
func line(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == unicode.ReplacementChar, unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	all := []rune(strings.Join(strings.Fields(s), " "))
	if len(all) > most {
		return strings.TrimSpace(string(all[:most-1])) + "…"
	}
	return string(all)
}
