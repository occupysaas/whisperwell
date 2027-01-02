// Package server is Whisperwell's HTTP surface: the health check, the API and the web
// app.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/bots"
	"github.com/occupysaas/whisperwell/internal/channels"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/exports"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/previews"
	"github.com/occupysaas/whisperwell/internal/s3"
	"github.com/occupysaas/whisperwell/internal/slack"
	"github.com/occupysaas/whisperwell/internal/webhooks"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Config is what the server needs.
type Config struct {
	// App holds the built web app, with index.html at its root.
	App fs.FS
	DB  *pgxpool.Pool
	// URL is the site's public address without a final slash. If it's empty,
	// links use the address of each request.
	URL string
	// OIDC lists the sign-in providers, in the order of their buttons.
	OIDC []auth.OIDCConfig
	// Mail is nil if email isn't set up.
	Mail *mail.Sender
	// Proxies are the networks of proxies whose X-Forwarded-For is true.
	Proxies []netip.Prefix
	// Version is Whisperwell's own version.
	Version string
	// S3 is the bucket that files move to. Nil keeps every file in the database.
	S3 *s3.Client
	// Files stores uploads. Nil means a service with this database and bucket, and
	// the default limits.
	Files *files.Service
	// Live is for live events. The caller gives it the database and runs it. Without
	// it they never arrive.
	Live *events.Service
	// WebhookSites are those in a local network that bots can send messages to.
	WebhookSites outbound.Sites
	// Work gets what has to run beside the handler.
	Work func(run func(context.Context))
}

// New returns the handler for the whole site.
func New(c Config) (http.Handler, error) {
	if c.DB != nil && c.S3 == nil {
		var stored bool
		if err := c.DB.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM files WHERE storage_key IS NOT NULL)").Scan(&stored); err != nil {
			return nil, err
		}
		if stored {
			return nil, errors.New("the database has files in storage, but WHISPERWELL_S3_URL is not set. Set WHISPERWELL_S3_URL, WHISPERWELL_S3_REGION, WHISPERWELL_S3_ACCESS_KEY and WHISPERWELL_S3_SECRET_KEY, or restore a backup from before files moved to storage.")
		}
	}
	origin := func(r *http.Request) string {
		if c.URL != "" {
			return c.URL
		}
		return "http://" + r.Host
	}
	// Browsers send the session cookie by themselves, so another site must not
	// be able to make them change anything here.
	crossOrigin := http.NewCrossOriginProtection()
	if c.URL != "" {
		if err := crossOrigin.AddTrustedOrigin(c.URL); err != nil {
			return nil, err
		}
	}
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/json/") {
			zulipapi.CrossSite(w, r)
			return
		}
		httpapi.WriteError(w, r, httpapi.Fail(http.StatusForbidden, "Requests from another site are not allowed."))
	}))
	// Nothing there uses the cookie, and programs may send any origin.
	crossOrigin.AddInsecureBypassPattern("/api/v1/")
	crossOrigin.AddInsecureBypassPattern("/slack/")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpapi.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	accounts := &auth.Service{DB: c.DB, Origin: origin, Mail: c.Mail, Proxies: c.Proxies}
	accounts.Routes(mux)
	if err := accounts.OIDCRoutes(mux, c.URL, c.OIDC); err != nil {
		return nil, err
	}
	if c.DB != nil { // tests of the web app have none
		starting, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := accounts.FirstOwner(starting); err != nil {
			return nil, fmt.Errorf("choose the first owner: %w", err)
		}
	}
	accounts.PeopleRoutes(mux)
	accounts.OIDCAdminRoutes(mux)
	accounts.EmailRoutes(mux)
	accounts.InvitationRoutes(mux)
	everyone := &people.Service{DB: c.DB, Auth: accounts}
	everyone.Routes(mux)
	everyone.StopRoutes(mux)
	// API paths never fall back to the web app: a client that asks for a
	// missing endpoint must not get a page with status 200.
	mux.HandleFunc("/whisperwell/", httpapi.Handle(func(http.ResponseWriter, *http.Request) error {
		return httpapi.Fail(http.StatusNotFound, "There is nothing at this address.")
	}))
	live := c.Live
	if live == nil {
		live = &events.Service{DB: c.DB}
	}
	live.Auth, live.Domain = accounts, everyone.Domain
	accounts.Committed = live.Saved
	stored := c.Files
	if stored == nil {
		stored = &files.Service{DB: c.DB, Store: c.S3}
	} else if stored.DB == nil {
		stored.DB = c.DB
	}
	if stored.Store == nil {
		stored.Store = c.S3
	}
	stored.Auth = accounts
	stored.Saved = live.Saved
	zulip := zulipapi.New(accounts)
	limit := stored.MaxBytes()
	zulip.FileLimit = &limit
	posts := &messages.Service{DB: c.DB, People: everyone, Files: stored}
	exporting := &exports.Service{Auth: accounts, Files: stored, URL: c.URL}
	robots := &bots.Service{People: everyone, Files: stored, Sites: c.WebhookSites}
	robots.Routes(mux)
	registerZulip(zulip, robots, everyone, &channels.Service{DB: c.DB, People: everyone}, posts, stored, exporting, live, c.Version)
	stored.Routes(mux)
	posts.Routes(mux)
	(&previews.Service{DB: c.DB, Auth: accounts}).Routes(mux)
	exporting.Routes(mux)
	(&webhooks.Service{People: everyone, Posts: posts}).Routes(mux)
	programs := &slack.Service{DB: c.DB, Auth: accounts, API: zulip, Posts: posts, Files: stored, Sites: c.WebhookSites, Site: c.URL, Version: c.Version}
	programs.Routes(mux)
	programs.Live(live)
	if c.Work != nil {
		c.Work(programs.Run)
	}
	serveEmoji(mux)
	mux.Handle("/api/", zulip)
	mux.Handle("/json/", zulip)
	mux.Handle("/", webApp(c.App))
	return inTime(secureHeaders(crossOrigin.Handler(mux), strings.HasPrefix(c.URL, "https://")), grace), nil
}

// registerZulip adds the operations of Zulip's API that work. api/built.txt names
// the same ones.
func registerZulip(a *zulipapi.API, robots *bots.Service, everyone *people.Service, places *channels.Service, posts *messages.Service, stored *files.Service, exporting *exports.Service, live *events.Service, version string) {
	a.ServerSettings(version)
	a.Keys()
	everyone.Users(a)
	everyone.Groups(a)
	everyone.Invitations(a)
	everyone.Live(live)
	places.Channels(a)
	places.Live(live)
	posts.Messages(a)
	posts.Live(live)
	robots.Handlers(a)
	robots.Live(live)
	stored.Handlers(a)
	stored.Live(live)
	exporting.Handlers(a)
	exporting.Live(live)
	organization(a, everyone, live, stored)
	linkifiers(a, everyone, live)
	live.Events(a)
}

// webApp serves the built files. Any other path gets index.html, because the
// web app does its own routing.
func webApp(app fs.FS) http.Handler {
	files := http.FileServerFS(app)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(app, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash in these names.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(app, "index.html")
		if err != nil {
			http.Error(w, "The web app has not been built. Run `npm run build` in web/ and build the server again.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// secureHeaders limits what a page can load and who can use it. https is for a
// site with such an address: browsers then never go there without it.
func secureHeaders(next http.Handler, https bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")
		if https {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
