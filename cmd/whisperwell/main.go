// Command whisperwell runs the Whisperwell server and manages its accounts.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/demo"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/exports"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/imports"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notifications"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/previews"
	"github.com/occupysaas/whisperwell/internal/s3"
	"github.com/occupysaas/whisperwell/internal/server"
	"github.com/occupysaas/whisperwell/internal/slackexport"
	"github.com/occupysaas/whisperwell/internal/store"
	"github.com/occupysaas/whisperwell/internal/webhooks"
	"github.com/occupysaas/whisperwell/web"
	"golang.org/x/term"
)

// version is set by scripts/build-release.sh and the Dockerfile.
var version = "dev"

const usage = `Usage:
  whisperwell                                         run the server
  whisperwell add-user -email ADDRESS -name NAME [-admin]
                                                      add an account; asks for the password.
                                                      -admin makes an owner
  whisperwell allow create-users ADDRESS              let an administrator create accounts with a password
                                                      through the API
  whisperwell allow change-emails ADDRESS             let an administrator change people's email addresses
  whisperwell disallow PERMISSION ADDRESS             take one of these permissions back
  whisperwell allow-passwords                         let people sign in with passwords again
  whisperwell check-files                             ask storage for every file the database names and list
                                                      the ones that are missing
  whisperwell demo                                    fill an empty server with made-up people and conversations,
                                                      to try it; asks for a password for all of them
  whisperwell import-zulip [-owner ADDRESS] FOLDER    fill an empty server with an unpacked export from Zulip 13;
                                                      asks for a password for the first owner, or for ADDRESS.
                                                      After a stop the same command goes on
  whisperwell convert-slack [-no-files] FILE FOLDER   write an export from Slack, a .zip file, to a new folder that
                                                      import-zulip reads; fetches files and pictures from Slack
  whisperwell export FILE                             write everything, private messages too, to a new .tar.gz file
                                                      that import-zulip reads, or to the standard output for -
  whisperwell version                                 print the version
  whisperwell help                                    print this text

Settings, from the environment:
  WHISPERWELL_DATABASE_URL        the PostgreSQL database
  WHISPERWELL_ADDR                the address to listen on, 127.0.0.1:8080 by default
  WHISPERWELL_URL                 the site's public address, needed behind a proxy, for HTTPS or OpenID Connect
  WHISPERWELL_PROXIES             networks of your proxies, such as 172.18.0.0/16. Their X-Forwarded-For
                                  header says where a request comes from, which limits sign-in attempts
  WHISPERWELL_PREVIEW_SITES       sites in your own network whose links can have previews, such as
                                  https://issues.example.com. Everyone here sees what they show without signing in
  WHISPERWELL_WEBHOOK_SITES       sites in your own network that bots can send messages to, such as
                                  http://10.0.0.5:8080. Everyone who may make bots can use them
  WHISPERWELL_OIDC_ISSUER         provider URL, paired with WHISPERWELL_OIDC_CLIENT_ID
  WHISPERWELL_OIDC_CLIENT_ID      registered client ID
  WHISPERWELL_OIDC_CLIENT_SECRET  leave empty for a public client
  WHISPERWELL_OIDC_NAME           button label, single sign-on by default
  WHISPERWELL_OIDC_GROUPS_CLAIM   claim with someone's groups, groups by default. A dot goes into a claim
  WHISPERWELL_OIDC_SCOPES         more scopes to ask for, separated by spaces
  WHISPERWELL_OIDC_SIGN_OUT       true to go on to the provider after signing out, to sign out there too
  WHISPERWELL_OIDC_PROVIDERS      IDs of more providers, such as partners. Each has the settings above
                                  with its ID in the name, such as WHISPERWELL_OIDC_PARTNERS_ISSUER
  WHISPERWELL_S3_URL              address of the bucket for files, such as https://s3.example.com/bucket
                                  or https://bucket.s3.example.com; without it files stay in the database
  WHISPERWELL_S3_REGION           region of the bucket
  WHISPERWELL_S3_ACCESS_KEY       access key for the bucket, paired with WHISPERWELL_S3_SECRET_KEY
  WHISPERWELL_S3_SECRET_KEY       secret key for the bucket
  WHISPERWELL_S3_KEEP_DAYS        days to keep an object after its file is deleted, 7 by default
  WHISPERWELL_MAX_FILE_MIB        largest upload, in mebibytes, 100 by default; 0 turns uploads off
  WHISPERWELL_FILES_QUOTA_MIB     how much every finished attachment may use together, in mebibytes;
                                  without it there is no limit
  WHISPERWELL_SMTP_ADDR           mail server, such as smtp.example.com:587, for sending email
  WHISPERWELL_SMTP_FROM           sender, such as Whisperwell <whisperwell@example.com>
  WHISPERWELL_SMTP_USERNAME       leave empty if the server needs no sign-in
  WHISPERWELL_SMTP_PASSWORD       paired with WHISPERWELL_SMTP_USERNAME
  WHISPERWELL_SMTP_TLS            off for a server on a private network without TLS
  WHISPERWELL_REPLY_ADDRESS      where answers to emails arrive, such as whisperwell@example.com. Each gets a
                                 token, as in whisperwell+TOKEN@example.com, or for *@answers.example.com
                                 in the place of the star
  WHISPERWELL_IMAP_ADDR          mailbox with those answers, such as imap.example.com:993
  WHISPERWELL_IMAP_USERNAME      sign-in to the mailbox
  WHISPERWELL_IMAP_PASSWORD      paired with WHISPERWELL_IMAP_USERNAME
  WHISPERWELL_IMAP_TLS           off for a mailbox on a private network without TLS
  WHISPERWELL_SMTP_OAUTH_TOKEN_URL      token endpoint for sign-in with OAuth, such as https://login.example.com/oauth/token
  WHISPERWELL_SMTP_OAUTH_CLIENT_ID      client ID at the token endpoint, with the secret below
  WHISPERWELL_SMTP_OAUTH_CLIENT_SECRET  client secret at the token endpoint
  WHISPERWELL_SMTP_OAUTH_SCOPES         scopes to ask for, separated by spaces
  WHISPERWELL_SMTP_OAUTH_REFRESH_TOKEN  refresh token, when one was got elsewhere; without it the client
                                        credentials grant is used
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch args := os.Args[1:]; {
	case len(args) == 0:
		err = run(ctx, func(string) {})
	case args[0] == "add-user":
		err = addUser(ctx, args[1:], os.Stdin, os.Stdout)
	case (args[0] == "allow" || args[0] == "disallow") && len(args) == 3:
		err = allow(ctx, args[0] == "allow", args[1], args[2], os.Stdout)
	case args[0] == "allow-passwords" && len(args) == 1:
		err = allowPasswords(ctx, os.Stdout)
	case args[0] == "check-files" && len(args) == 1:
		err = checkFiles(ctx, os.Stdout)
	case args[0] == "demo" && len(args) == 1:
		err = fillDemo(ctx, os.Stdin, os.Stdout)
	case args[0] == "import-zulip":
		err = importZulip(ctx, args[1:], os.Stdin, os.Stdout)
	case args[0] == "convert-slack":
		err = convertSlack(ctx, args[1:], os.Stdout)
	case args[0] == "export" && len(args) == 2:
		err = export(ctx, args[1], os.Stdout)
	case args[0] == "version":
		fmt.Println(version)
	case args[0] == "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("whisperwell stopped", "error", err)
		os.Exit(1)
	}
}

func openStore(ctx context.Context) (*pgxpool.Pool, error) {
	address := os.Getenv("WHISPERWELL_DATABASE_URL")
	if address == "" {
		return nil, errors.New("set WHISPERWELL_DATABASE_URL to a PostgreSQL database, such as postgres://user:password@localhost:5432/whisperwell")
	}
	return store.Open(ctx, address)
}

// siteURL checks WHISPERWELL_URL.
func siteURL() (string, error) {
	text := strings.TrimSuffix(os.Getenv("WHISPERWELL_URL"), "/")
	if text == "" {
		return "", nil
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || text != u.Scheme+"://"+u.Host {
		return "", errors.New("WHISPERWELL_URL must look like https://whisperwell.example.com, without a path")
	}
	return text, nil
}

// unencrypted says whether passwords leave the computer without HTTPS.
func unencrypted(site string) bool {
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "http" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return u.Hostname() != "localhost" && (err != nil || !ip.IsLoopback())
}

// storageClient reads the bucket's settings. It returns nil if none are set.
func storageClient() (*s3.Client, error) {
	return s3.New(s3.Config{
		URL:       os.Getenv("WHISPERWELL_S3_URL"),
		Region:    os.Getenv("WHISPERWELL_S3_REGION"),
		AccessKey: os.Getenv("WHISPERWELL_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("WHISPERWELL_S3_SECRET_KEY"),
	})
}

// wholeMiB reads a setting that is a number of mebibytes, 0 or more. Empty is nil.
func wholeMiB(name string) (*int, error) {
	text := os.Getenv(name)
	if text == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		return nil, errors.New(name + " must be a whole number of mebibytes, 0 or more")
	}
	return &n, nil
}

// s3KeepDays reads WHISPERWELL_S3_KEEP_DAYS.
func s3KeepDays() (int, error) {
	text := os.Getenv("WHISPERWELL_S3_KEEP_DAYS")
	if text == "" {
		return 7, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return 0, errors.New("WHISPERWELL_S3_KEEP_DAYS must be a whole number of days, 1 or more")
	}
	return n, nil
}

// run serves until ctx is cancelled, then lets open requests finish. It calls
// ready with the site's address once requests are accepted.
func run(ctx context.Context, ready func(address string)) error {
	site, err := siteURL()
	if err != nil {
		return err
	}
	if unencrypted(site) {
		slog.Warn("WHISPERWELL_URL has no HTTPS, so others on the way can read passwords: see docs/security.md")
	}
	sender, err := mail.New(mail.Config{
		Addr:     os.Getenv("WHISPERWELL_SMTP_ADDR"),
		From:     os.Getenv("WHISPERWELL_SMTP_FROM"),
		Username: os.Getenv("WHISPERWELL_SMTP_USERNAME"),
		Password: os.Getenv("WHISPERWELL_SMTP_PASSWORD"),
		TLS:      os.Getenv("WHISPERWELL_SMTP_TLS"),
		OAuth: mail.OAuth{
			TokenURL:     os.Getenv("WHISPERWELL_SMTP_OAUTH_TOKEN_URL"),
			ClientID:     os.Getenv("WHISPERWELL_SMTP_OAUTH_CLIENT_ID"),
			ClientSecret: os.Getenv("WHISPERWELL_SMTP_OAUTH_CLIENT_SECRET"),
			Scopes:       strings.Fields(os.Getenv("WHISPERWELL_SMTP_OAUTH_SCOPES")),
			RefreshToken: os.Getenv("WHISPERWELL_SMTP_OAUTH_REFRESH_TOKEN"),
		},
	}, site)
	if err != nil {
		return err
	}
	mailbox, err := notifications.ReadMailbox(notifications.Mailbox{
		Address:  os.Getenv("WHISPERWELL_REPLY_ADDRESS"),
		Addr:     os.Getenv("WHISPERWELL_IMAP_ADDR"),
		Username: os.Getenv("WHISPERWELL_IMAP_USERNAME"),
		Password: os.Getenv("WHISPERWELL_IMAP_PASSWORD"),
		TLS:      os.Getenv("WHISPERWELL_IMAP_TLS"),
	})
	if err != nil {
		return err
	}
	if mailbox != nil && sender == nil {
		return errors.New("WHISPERWELL_REPLY_ADDRESS needs WHISPERWELL_SMTP_ADDR, as answers are to emails that the server sent")
	}
	providers, err := auth.ReadOIDC(os.Environ())
	if err != nil {
		return err
	}
	bucket, err := storageClient()
	if err != nil {
		return err
	}
	keep, err := s3KeepDays()
	if err != nil {
		return err
	}
	maxFile, err := wholeMiB("WHISPERWELL_MAX_FILE_MIB")
	if err != nil {
		return err
	}
	quota, err := wholeMiB("WHISPERWELL_FILES_QUOTA_MIB")
	if err != nil {
		return err
	}
	proxies, err := outbound.ReadNetworks(os.Getenv("WHISPERWELL_PROXIES"))
	if err != nil {
		return fmt.Errorf("WHISPERWELL_PROXIES: %w", err)
	}
	sites, err := outbound.ReadSites(os.Getenv("WHISPERWELL_PREVIEW_SITES"))
	if err != nil {
		return fmt.Errorf("WHISPERWELL_PREVIEW_SITES: %w", err)
	}
	hooks, err := outbound.ReadSites(os.Getenv("WHISPERWELL_WEBHOOK_SITES"))
	if err != nil {
		return fmt.Errorf("WHISPERWELL_WEBHOOK_SITES: %w", err)
	}
	addr := os.Getenv("WHISPERWELL_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer func() { _ = ln.Close() }()
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if unfinished, err := imports.Unfinished(ctx, db); err != nil {
		return err
	} else if unfinished {
		return errors.New("an import into this database isn't finished. Run whisperwell import-zulip again to go on, or begin again with an empty database")
	}
	stored := &files.Service{DB: db, Store: bucket, KeepDays: keep, MaxMiB: maxFile, QuotaMiB: quota}
	live := &events.Service{DB: db, Version: version}
	var beside []func(context.Context)
	handler, err := server.New(server.Config{
		Live: live, Files: stored,
		App: web.Dist(), DB: db, URL: site, Mail: sender, OIDC: providers, S3: bucket, Proxies: proxies, Version: version, WebhookSites: hooks, Work: func(run func(context.Context)) { beside = append(beside, run) },
	})
	if err != nil {
		return err
	}
	working, stop := context.WithCancel(ctx)
	var work sync.WaitGroup
	// Before the database closes, so that the last message is finished.
	defer func() { stop(); work.Wait() }()
	work.Go(func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if _, err := db.Exec(working, "SELECT expire_audit()"); err != nil && working.Err() == nil {
				slog.Error("expire administrative history", "error", err)
			}
			select {
			case <-working.Done():
				return
			case <-ticker.C:
			}
		}
	})
	work.Go(func() { stored.Run(working) })
	work.Go(func() {
		store.FillSearch(working, db, messages.AsHTML)
		// Once more, for what an older server saved before it stopped.
		select {
		case <-working.Done():
		case <-time.After(10 * time.Minute):
			store.FillSearch(working, db, messages.AsHTML)
		}
	})
	work.Go(func() { live.Run(working) })
	for _, run := range beside {
		work.Go(func() { run(working) })
	}
	accounts := &auth.Service{DB: db, Origin: func(*http.Request) string { return site }, Mail: sender, Committed: live.Saved}
	posts := &messages.Service{DB: db, People: &people.Service{DB: db, Auth: accounts}, Files: stored}
	work.Go(func() { posts.Run(working) })
	work.Go(func() { posts.RunScheduled(working, site) })
	work.Go(func() {
		(&previews.Service{DB: db, Auth: accounts, Site: site, Sites: sites, Version: version}).Run(working)
	})
	work.Go(func() {
		(&webhooks.Asker{Service: webhooks.Service{People: posts.People, Posts: posts}, Site: site, Sites: hooks, Version: version}).Run(working)
	})
	work.Go(func() { (&exports.Service{Auth: accounts, Files: stored, URL: site}).Run(working) })
	missed := &notifications.Service{DB: db, Mail: sender, Site: site, Mailbox: mailbox, Messages: posts}
	work.Go(func() { missed.Run(working) })
	work.Go(func() { missed.RunMailbox(working) })
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	address := "http://" + ln.Addr().String()
	slog.Info("whisperwell is ready", "address", address)
	ready(address)

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	var serveErr error
	select {
	case serveErr = <-failed:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if serveErr != nil {
		return fmt.Errorf("serve: %w", serveErr)
	}
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}

// addUser adds an account. This is how the
// first owner is made.
func addUser(ctx context.Context, args []string, in *os.File, out io.Writer) error {
	var u auth.User
	flags := flag.NewFlagSet("add-user", flag.ContinueOnError)
	flags.StringVar(&u.Email, "email", "", "email address, used to sign in")
	flags.StringVar(&u.DisplayName, "name", "", "name that other people see")
	owner := flags.Bool("admin", false, "make an owner, who may see and change everything")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *owner {
		u.Role = auth.Owner
	}
	password, err := readPassword(in, out)
	if err != nil {
		return fmt.Errorf("read the password: %w", err)
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	id, err := auth.AddUser(ctx, db, u, password)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Added %s with user ID %d\n", u.Email, id)
	return err
}

// fillDemo adds made-up people and conversations. It works beside a running server.
func fillDemo(ctx context.Context, in *os.File, out io.Writer) error {
	password, err := readPassword(in, out)
	if err != nil {
		return fmt.Errorf("read the password: %w", err)
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	handler, err := server.New(server.Config{Live: &events.Service{DB: db, Version: version}, Files: &files.Service{DB: db}, App: web.Dist(), DB: db, Version: version})
	if err != nil {
		return err
	}
	if err := demo.Fill(ctx, db, handler, password); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Sign in with this password as one of:")
	for _, p := range demo.People {
		_, _ = fmt.Fprintf(out, "  %-18s %s\n", p.Email, p.DisplayName)
	}
	return nil
}

func importZulip(ctx context.Context, args []string, in *os.File, out io.Writer) error {
	flags := flag.NewFlagSet("import-zulip", flag.ContinueOnError)
	owner := flags.String("owner", "", "the email address of the owner who gets the password")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("name one folder: whisperwell import-zulip FOLDER")
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	one := imports.Import{DB: db, Files: &files.Service{DB: db}, Folder: flags.Arg(0), Owner: *owner, Out: out,
		Password: func(address string) (string, error) {
			_, _ = fmt.Fprintf(out, "A password for %s, who can then sign in:\n", address)
			return readPassword(in, out)
		}}
	return one.Run(ctx)
}

// convertSlack needs no database. What it writes is for importZulip.
func convertSlack(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("convert-slack", flag.ContinueOnError)
	noFiles := flags.Bool("no-files", false, "leave files and pictures of people out, and ask Slack for nothing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 2 {
		return errors.New("name the export and a new folder: whisperwell convert-slack FILE FOLDER")
	}
	one := slackexport.Conversion{Archive: flags.Arg(0), Folder: flags.Arg(1), NoFiles: *noFiles, Out: out}
	if err := one.Run(ctx); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\nDone. Now fill an empty server with it: whisperwell import-zulip %s\n", flags.Arg(1))
	return err
}

// export writes everything, private messages too, to a new file that only its owner can read.
// "-" is the standard output, for a container without a folder to write to.
func export(ctx context.Context, name string, out *os.File) error {
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	bucket, err := storageClient()
	if err != nil {
		return err
	}
	one := exports.Export{DB: db, Files: &files.Service{DB: db, Store: bucket}, Kind: exports.Full}
	if name == "-" {
		if info, err := out.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("the export is an archive. Send it to a file, as in: whisperwell export - > export.tar.gz")
		}
		return one.Write(ctx, out)
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(one.Write(ctx, f), f.Close()); err != nil {
		_ = os.Remove(name) // half of an export is no use
		return err
	}
	_, err = fmt.Fprintf(out, "%s has everybody's private messages. Keep it where only you can read it.\n", name)
	return err
}

// allow gives someone a permission that nobody can give in the web app.
func allow(ctx context.Context, give bool, permission, email string, out io.Writer) error {
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := auth.Allow(ctx, db, auth.Permission(permission), email, give); err != nil {
		return err
	}
	text := "%s has the permission %s now, for as long as they are an administrator.\n" +
		"Their sessions and API keys have ended, but their password and links to sign-in providers stay. If another administrator\n" +
		"may have set those, they should change the password and remove links that aren't theirs before you give them this.\n"
	if !give {
		text = "%s doesn't have the permission %s any more.\n"
	}
	_, err = fmt.Fprintf(out, text, email, permission)
	return err
}

// allowPasswords undoes the setting that only lets people in through a provider.
func allowPasswords(ctx context.Context, out io.Writer) error {
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := auth.AllowPasswords(ctx, db); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "People can sign in with a password again. To add an owner with one, use whisperwell add-user -admin.")
	return err
}

// checkFiles asks storage about every file that the database says is there.
func checkFiles(ctx context.Context, out io.Writer) error {
	bucket, err := storageClient()
	if err != nil {
		return err
	}
	if bucket == nil {
		return errors.New("set WHISPERWELL_S3_URL, WHISPERWELL_S3_REGION, WHISPERWELL_S3_ACCESS_KEY and WHISPERWELL_S3_SECRET_KEY to check files in storage")
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	missing, total, err := files.MissingFiles(ctx, db, bucket)
	if err != nil {
		return err
	}
	for _, f := range missing {
		if _, err := fmt.Fprintf(out, "Missing: file %d %q, object %s\n", f.ID, f.Name, f.Key); err != nil {
			return err
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%d of %d files are missing from storage", len(missing), total)
	}
	_, err = fmt.Fprintf(out, "All %d files are in storage.\n", total)
	return err
}

// readPassword asks at a terminal without showing the password. Otherwise it
// reads one line.
func readPassword(in *os.File, out io.Writer) (string, error) {
	return readSecret(in, out, "Password (at least 12 characters): ")
}

func readSecret(in *os.File, out io.Writer, prompt string) (string, error) {
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		_, _ = fmt.Fprint(out, prompt)
		password, err := term.ReadPassword(fd)
		_, _ = fmt.Fprintln(out)
		return string(password), err
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}
