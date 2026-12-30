// Command upstream looks for security notices and releases of Zulip that nobody
// here has answered yet, and opens an issue for each. It decides nothing. Run it
// from the top of the repository; with -dry-run it only says what it would do.
// docs/upstream.md says how to answer one.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	label = "upstream-security"
	// The account of GitHub's workflows. Anyone may open an issue that names a
	// notice, and only this one's count as opened.
	robot = "github-actions[bot]"
)

var (
	advisoryID = regexp.MustCompile(`GHSA(-[23456789cfghjmpqrvwx]{4}){3}`)
	version    = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?(-[a-z0-9]+)?$`)
	pinned     = regexp.MustCompile(`(?m)^\| Version \| ([0-9.]+),`)
	nextPage   = regexp.MustCompile(`<([^>]+)>; rel="next"`)
)

type advisory struct {
	ID              string     `json:"ghsa_id"`
	Severity        string     `json:"severity"`
	WithdrawnAt     *time.Time `json:"withdrawn_at"`
	Vulnerabilities []struct {
		Patched string `json:"patched_versions"`
	} `json:"vulnerabilities"`
}

type release struct {
	Tag       string    `json:"tag_name"`
	Draft     bool      `json:"draft"`
	Published time.Time `json:"published_at"`
}

type issue struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

type watcher struct {
	api, token, repository string
	client                 *http.Client
}

func main() {
	log.SetFlags(0)
	dry := flag.Bool("dry-run", false, "only say what is new")
	flag.Parse()
	answers, err := os.ReadFile("docs/upstream.md")
	if err != nil {
		log.Fatal(err)
	}
	before, err := os.ReadFile("docs/upstream-before.md")
	if err != nil {
		log.Fatal(err)
	}
	w := watcher{api: "https://api.github.com", token: os.Getenv("GITHUB_TOKEN"), repository: os.Getenv("GITHUB_REPOSITORY"), client: &http.Client{Timeout: time.Minute}}
	if w.repository == "" {
		w.repository = "occupysaas/whisperwell"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	fresh, err := w.look(ctx, string(answers), string(before))
	if err != nil {
		log.Fatal(err)
	}
	for _, i := range fresh {
		if !*dry {
			if err := w.open(ctx, i); err != nil {
				log.Fatal(err)
			}
		}
		fmt.Println(i.Title)
	}
	fmt.Println(len(fresh), "new")
}

// look returns the issues to open. answers is docs/upstream.md, and before lists
// the notices from before the version that we port.
func (w *watcher) look(ctx context.Context, answers, before string) ([]issue, error) {
	pin := pinned.FindStringSubmatch(answers)
	if pin == nil {
		return nil, errors.New("docs/upstream.md doesn't say which version we port")
	}
	advisories, err := pages[advisory](ctx, w, "/repos/zulip/zulip/security-advisories?state=published&per_page=100")
	if err != nil {
		return nil, err
	}
	releases, err := pages[release](ctx, w, "/repos/zulip/zulip/releases?per_page=100")
	if err != nil {
		return nil, err
	}
	issues, err := pages[issue](ctx, w, "/repos/"+w.repository+"/issues?state=all&labels="+label+"&per_page=100")
	if err != nil {
		return nil, err
	}
	issues = slices.DeleteFunc(issues, func(i issue) bool { return i.User.Login != robot })
	opened := func(name string) bool {
		return slices.ContainsFunc(issues, func(i issue) bool { return i.Title == title(name) })
	}

	// A list that lost something was read wrongly, or a notice was withdrawn. A
	// person finds out which, and writes "withdrawn" on its line.
	there := map[string]bool{}
	for _, a := range advisories {
		there[a.ID] = true
	}
	known := map[string]bool{}
	for line := range strings.Lines(answers + "\n" + before) {
		for _, id := range advisoryID.FindAllString(line, -1) {
			known[id] = true
			if !there[id] && !strings.Contains(line, "withdrawn") {
				return nil, fmt.Errorf("Zulip's list has no %s any more. If it was withdrawn, say so on its line", id)
			}
		}
	}

	var fresh []issue
	for _, a := range slices.Backward(advisories) {
		if !advisoryID.MatchString(a.ID) || len(a.ID) != len("GHSA-0000-0000-0000") {
			return nil, fmt.Errorf("a notice has the odd identifier %q", a.ID)
		}
		if a.WithdrawnAt == nil && !known[a.ID] && !opened(a.ID) {
			fresh = append(fresh, a.issue())
		}
	}

	at := slices.IndexFunc(releases, func(r release) bool { return r.Tag == pin[1] })
	if at < 0 {
		return nil, fmt.Errorf("Zulip's releases have no %s, which we port", pin[1])
	}
	for _, r := range slices.Backward(releases) {
		if r.Draft || !r.Published.After(releases[at].Published) {
			continue
		}
		if !version.MatchString(r.Tag) {
			return nil, fmt.Errorf("a release has the odd name %q", r.Tag)
		}
		if !regexp.MustCompile(`(?m)^\| *`+regexp.QuoteMeta(r.Tag)+` *\|`).MatchString(answers) && !opened(r.Tag) {
			fresh = append(fresh, r.issue())
		}
	}
	return fresh, nil
}

func title(name string) string { return "Zulip: " + name }

const how = "\n\nIs it about us? [docs/upstream.md](https://github.com/occupysaas/whisperwell/blob/main/docs/upstream.md#answering) says how to answer. " +
	"**If we have the mistake, don't write that here** before the fix is out: report it in private, as [SECURITY.md](https://github.com/occupysaas/whisperwell/blob/main/SECURITY.md) says."

// issue has nothing that people wrote freely, because the notice is not ours.
func (a advisory) issue() issue {
	severity := a.Severity
	if !slices.Contains([]string{"low", "medium", "high", "critical"}, severity) {
		severity = "unknown"
	}
	var fixed []string
	for _, v := range a.Vulnerabilities {
		for _, one := range strings.FieldsFunc(v.Patched, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
			if version.MatchString(one) && !slices.Contains(fixed, one) {
				fixed = append(fixed, one)
			}
		}
	}
	in := strings.Join(fixed, ", ")
	if in == "" {
		in = "see the notice"
	}
	days := "14 days"
	if severity == "high" || severity == "critical" || severity == "unknown" {
		days = "2 days"
	}
	return issue{Title: title(a.ID), Body: fmt.Sprintf("Zulip published a security notice: https://github.com/zulip/zulip/security/advisories/%s\n\n- Severity: %s\n- Fixed in: %s\n- Answer within: %s", a.ID, severity, in, days) + how}
}

func (r release) issue() issue {
	return issue{Title: title(r.Tag), Body: fmt.Sprintf("Zulip released %s: https://github.com/zulip/zulip/releases/tag/%s\n\nA release can fix a security problem without a notice. Read what changed, also when the answer is that there is no security fix.", r.Tag, r.Tag) + how}
}

func (w *watcher) open(ctx context.Context, i issue) error {
	body, err := json.Marshal(map[string]any{"title": i.Title, "body": i.Body, "labels": []string{label}})
	if err != nil {
		return err
	}
	var made issue
	if _, err := w.ask(ctx, http.MethodPost, w.api+"/repos/"+w.repository+"/issues", body, &made); err != nil {
		return err
	}
	// Without both it would be opened again each day.
	if made.User.Login != robot || len(made.Labels) != 1 || made.Labels[0].Name != label {
		return fmt.Errorf("the issue %q was opened by %q and has the labels %v", i.Title, made.User.Login, made.Labels)
	}
	return nil
}

// pages reads a whole list.
func pages[T any](ctx context.Context, w *watcher, path string) ([]T, error) {
	var all []T
	for url := w.api + path; url != ""; {
		var page []T
		header, err := w.ask(ctx, http.MethodGet, url, nil, &page)
		if err != nil {
			return nil, err
		}
		if page == nil {
			return nil, fmt.Errorf("%s has no list", path)
		}
		all = append(all, page...)
		url = ""
		if next := nextPage.FindStringSubmatch(header.Get("Link")); next != nil {
			if !strings.HasPrefix(next[1], w.api+"/") {
				return nil, fmt.Errorf("the next page is at %s", next[1])
			}
			url = next[1]
		}
	}
	return all, nil
}

func (w *watcher) ask(ctx context.Context, method, url string, body []byte, into any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if w.token != "" {
		req.Header.Set("Authorization", "Bearer "+w.token)
	}
	res, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s %s gave %s", method, url, res.Status)
	}
	return res.Header, json.Unmarshal(data, into)
}
