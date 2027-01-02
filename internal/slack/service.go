package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	slackapi "github.com/occupysaas/whisperwell/api/slack"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/outbound"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service answers programs that were made for Slack.
type Service struct {
	DB    *pgxpool.Pool
	Auth  *auth.Service
	API   *zulipapi.API // whose operations do the work, with its checks
	Posts *messages.Service
	Files *files.Service
	// Sites can be in a local network, and programs there hear of events.
	Sites outbound.Sites
	// Site is this server's own address.
	Site    string
	Version string

	once   sync.Once
	client *http.Client

	mu      sync.Mutex
	sockets map[int64]int // open connections of each program
	open    sync.WaitGroup
	stop    chan struct{}
	stopped bool
	clicks  map[int64]int // of each person that wait
}

// Address is where the methods are.
const Address = "/slack/api/"

const maxBody = 1 << 20

// failure is an error by Slack's name for it. Programs compare these.
type failure struct {
	name string
	why  string // for whoever writes the program
}

func (f failure) Error() string { return f.name }

func fail(name string) error { return failure{name: name} }

// call is a request for a method.
type call struct {
	*Service
	w      http.ResponseWriter
	r      *http.Request
	user   auth.User
	key    string
	args   map[string]string // lists and objects are JSON
	warned []string
	parts  messages.Parts // of the message that it sends
	from   string         // the message or form that someone uses
}

type answer = map[string]any

// methods are those that work.
var methods = map[string]func(*call) (answer, error){}

// Built are their names.
func Built() []string { return slices.Sorted(maps.Keys(methods)) }

// Routes adds the address of the methods.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc(Address+"{method}", s.serve)
	mux.HandleFunc("POST "+uploads+"{token}", s.receive)
	mux.HandleFunc("GET /slack/files/{file}/{name}", s.download)
	mux.HandleFunc("GET "+socketAddress+"{ticket}", s.socket)
	mux.HandleFunc("POST "+answerAddress+"{token}", s.answered)
	mux.HandleFunc("POST /whisperwell/1/messages/{messageId}/actions", s.Auth.Require(s.click))
	mux.HandleFunc("POST /whisperwell/1/views/{viewId}/actions", s.Auth.Require(s.clickView))
	mux.HandleFunc("POST /whisperwell/1/views/{viewId}/submit", s.Auth.Require(s.submitView))
	mux.HandleFunc("POST /whisperwell/1/views/{viewId}/close", s.Auth.Require(s.closeView))
	mux.HandleFunc("POST /whisperwell/1/slack-options", s.Auth.Require(s.options))
	s.appRoutes(mux)
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("method")
	c := &call{Service: s, w: w, r: r}
	out, err := c.run(name)
	if out == nil || err != nil {
		out = answer{}
	}
	status := http.StatusOK
	out["ok"] = err == nil
	var notes []string
	for _, text := range c.warned {
		notes = append(notes, "[WARN] "+text)
	}
	if err != nil {
		f := c.known(err)
		if out["error"] = f.name; f.name == "ratelimited" {
			status = http.StatusTooManyRequests
		}
		if f.why != "" {
			notes = append(notes, "[ERROR] "+f.why)
		}
	}
	if len(notes) > 0 {
		more, _ := out["response_metadata"].(answer)
		if more == nil {
			more = answer{}
		}
		more["messages"] = notes
		if len(c.warned) > 0 {
			more["warnings"] = c.warned
		}
		out["response_metadata"] = more
	}
	httpapi.JSON(w, status, out)
}

func (c *call) run(name string) (answer, error) {
	if c.r.Method != http.MethodGet && c.r.Method != http.MethodPost {
		return nil, fail("invalid_post_type")
	}
	do := methods[name]
	if do == nil {
		return nil, fail("unknown_method")
	}
	if err := c.read(); err != nil {
		return nil, err
	}
	about := slackapi.Methods()[name]
	connects := name == "apps.connections.open"
	if name != "api.test" {
		if err := c.signIn(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(c.key, appPrefix) && !connects {
			return nil, fail("not_allowed_token_type")
		}
		c.w.Header().Set("X-OAuth-Scopes", strings.Join(scopes, ","))
		c.w.Header().Set("X-Accepted-OAuth-Scopes", strings.Join(spelled(about.Scopes), ","))
	}
	for _, arg := range slices.Sorted(maps.Keys(about.Arguments)) {
		if about.Arguments[arg].Required && c.args[arg] == "" {
			return nil, failure{"invalid_arguments", "missing required field: " + arg}
		}
	}
	return do(c)
}

// spelled are scopes with each kind of conversation that KIND stands for.
func spelled(names []string) (all []string) {
	for _, name := range names {
		rest, kinds := strings.CutPrefix(name, "KIND:")
		if !kinds {
			all = append(all, name)
			continue
		}
		for _, kind := range []string{"channels", "groups", "im", "mpim"} {
			if kind == "channels" && rest == "write" {
				all = append(all, "channels:manage")
				continue
			}
			all = append(all, kind+":"+rest)
		}
	}
	return all
}

// scopes are all that the methods need. A key here isn't limited to some.
var scopes = func() []string {
	all := map[string]bool{}
	for _, m := range slackapi.Methods() {
		if m.Step == "S2" {
			for _, name := range spelled(m.Scopes) {
				all[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(all))
}()

func (c *call) signIn() error {
	// A key in the address would end up in logs.
	c.key = c.args["token"]
	if header := c.r.Header.Get("Authorization"); header != "" {
		scheme, key, _ := strings.Cut(header, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return fail("invalid_auth")
		}
		c.key = strings.TrimSpace(key)
	}
	delete(c.args, "token")
	if c.key == "" {
		return fail("not_authed")
	}
	// A key for connections is good for nothing else.
	if strings.HasPrefix(c.key, appPrefix) {
		user, ok, err := c.appByKey(c.r.Context(), c.key)
		if err == nil && !ok {
			err = fail("invalid_auth")
		}
		c.user = user
		return err
	}
	user, ok, err := c.Auth.BearerUser(c.w, c.r, c.key)
	switch {
	case err != nil:
		return err
	case !ok:
		return fail("invalid_auth")
	case user.BotType == auth.WebhookBot:
		return fail("not_allowed_token_type")
	}
	c.user = user
	return nil
}

// read takes the arguments from the address, and from a form or JSON, which win.
func (c *call) read() error {
	c.args = map[string]string{}
	add := func(all url.Values) error {
		for name, values := range all {
			value := values[len(values)-1]
			if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				return fail("invalid_charset")
			}
			c.args[name] = value
		}
		return nil
	}
	query, err := url.ParseQuery(c.r.URL.RawQuery)
	if err != nil {
		return fail("invalid_form_data")
	}
	query.Del("token")
	if err := add(query); err != nil || c.r.Method == http.MethodGet {
		return err
	}
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, maxBody)
	kind, _, _ := mime.ParseMediaType(c.r.Header.Get("Content-Type"))
	switch kind {
	case "application/x-www-form-urlencoded":
		body, err := io.ReadAll(c.r.Body)
		if err != nil {
			return failure{"invalid_form_data", "the request is too large"}
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return fail("invalid_form_data")
		}
		return add(form)
	case "multipart/form-data":
		if err := c.r.ParseMultipartForm(maxBody); err != nil {
			return fail("invalid_form_data")
		}
		defer func() { _ = c.r.MultipartForm.RemoveAll() }()
		return add(c.r.MultipartForm.Value)
	case "application/json":
		data, err := io.ReadAll(c.r.Body)
		if err != nil {
			return failure{"invalid_json", "the request is too large"}
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			return nil
		}
		var body map[string]json.RawMessage
		if !json.Valid(data) {
			return fail("invalid_json")
		}
		if json.Unmarshal(data, &body) != nil || body == nil {
			return fail("json_not_object")
		}
		for name, raw := range body {
			var text string
			switch {
			case string(raw) == "null":
			case json.Unmarshal(raw, &text) == nil:
				if strings.ContainsRune(text, 0) {
					return fail("invalid_charset")
				}
				c.args[name] = text
			default:
				c.args[name] = string(raw)
			}
		}
	}
	return nil
}

// known is err as a program for Slack understands it.
func (c *call) known(err error) failure {
	var f failure
	var refused *zulipapi.Error
	switch {
	case errors.As(err, &f):
		return f
	case errors.Is(err, messages.ErrNoThread):
		return failure{name: "thread_not_found"}
	case errors.As(err, &refused):
		name := "restricted_action"
		switch refused.Code {
		case "STREAM_DOES_NOT_EXIST":
			name = "channel_not_found"
		case "UNAUTHORIZED":
			name = "invalid_auth"
		case "CHANNEL_ALREADY_EXISTS":
			name = "name_taken"
		}
		return failure{name, refused.Message}
	}
	answer := httpapi.Known(c.r, err)
	switch answer.Status {
	case http.StatusTooManyRequests:
		if c.w.Header().Get("Retry-After") == "" {
			c.w.Header().Set("Retry-After", "60")
		}
		return failure{name: "ratelimited"}
	case http.StatusUnauthorized:
		return failure{name: "invalid_auth"}
	case http.StatusInternalServerError:
		return failure{name: "internal_error"}
	}
	return failure{"restricted_action", answer.Message}
}

// instead gives a refusal of our API the name that a method has for it.
func instead(err error, name string) error {
	var refused *zulipapi.Error
	if errors.As(err, &refused) && refused.Code == "BAD_REQUEST" {
		return failure{name, refused.Message}
	}
	return err
}

// do runs an operation of our API as the user, and reads its answer.
func (c *call) do(id string, path, values map[string]string, into any) error {
	out, err := c.API.Run(c.w, c.r, c.user, id, path, values)
	if err != nil || into == nil {
		return err
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// without says that an argument has no effect here.
func (c *call) without(names ...string) {
	for _, name := range names {
		if c.args[name] != "" && !c.off(name) {
			c.warned = append(c.warned, name+" has no effect on this server")
		}
	}
}

// off is whether an argument is there and says no.
func (c *call) off(name string) bool {
	return slices.Contains([]string{"false", "0", "False", "[]", "{}"}, c.args[name])
}

func (c *call) on(name string) bool { return c.args[name] != "" && !c.off(name) }

// page reads limit and cursor. A cursor is made by next.
func (c *call) page(usual, most int) (limit int, after string, err error) {
	limit = usual
	if text := c.args["limit"]; text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 {
			return 0, "", fail("invalid_limit")
		}
		if n > 0 {
			limit = min(n, most)
		}
	}
	if text := c.args["cursor"]; text != "" {
		after, ok := strings.CutPrefix(text, "next:")
		if !ok {
			return 0, "", fail("invalid_cursor")
		}
		return limit, after, nil
	}
	return limit, "", nil
}

// more is the part of an answer that says where the next page begins, if there is one.
func more(next string) answer {
	if next != "" {
		next = "next:" + next
	}
	return answer{"next_cursor": next}
}

// list reads an argument with several values: JSON, or with commas between them.
func (c *call) list(name string) (all []string) {
	text := c.args[name]
	if json.Unmarshal([]byte(text), &all) == nil {
		return all
	}
	for one := range strings.SplitSeq(text, ",") {
		if one = strings.TrimSpace(one); one != "" {
			all = append(all, one)
		}
	}
	return all
}

func (c *call) site() string { return c.Auth.Origin(c.r) }

func num(n int64) string { return strconv.FormatInt(n, 10) }

func text(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("slack: a value can't be JSON", "error", err)
	}
	return string(data)
}

// numbers reads a position in a list of pages.
func numbers(text string) (n int64, err error) {
	if text == "" {
		return 0, nil
	}
	if n, err = strconv.ParseInt(text, 10, 64); err != nil || n < 0 {
		return 0, fmt.Errorf("%w", fail("invalid_cursor"))
	}
	return n, nil
}
