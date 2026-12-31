// Package parity asks a real Zulip and Whisperwell the same questions and
// compares their answers. docs/compat/parity.md shows the result, and
// CONTRIBUTING.md says how to add a case.
package parity

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Case is something that both servers must do in the same way.
type Case struct {
	PasswordsOff bool
	Area         string
	Name         string
	// Shows says what the case is about, for the page.
	Shows string
	// From names the tests of Zulip that it was made from.
	From []string
	// Waits lists the operations that its requests wait for, in their order.
	Waits []string
	Run   func(*Run)
}

// ID is the case's place in answers/.
func (c Case) ID() string { return c.Area + "/" + strings.ReplaceAll(c.Name, " ", "-") }

// Server is Zulip or Whisperwell.
type Server interface {
	// Start returns a new organization with the people in People.
	Start(ctx context.Context, passwordsOff bool) (*Organization, error)
	// Built says whether the operation works, by its ID in the contract.
	Built(operation string) bool
}

// Organization is where a case takes place.
type Organization struct {
	URL string
	// Realm is a name of the organization that may be part of answers.
	Realm string
	// Client sends requests. It keeps no cookies.
	Client   *http.Client
	Accounts map[string]Account
	// SignIn returns the cookies of a new session.
	SignIn func(ctx context.Context, a Account) ([]*http.Cookie, error)
	// Close may be nil.
	Close func()
}

// Account is a person in an organization.
type Account struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Key   string `json:"key"`
}

// Person is someone who is in every organization from the start.
type Person struct {
	Name, Email, Role string
	Deactivated       bool
}

// Password belongs to everyone.
const Password = "correct horse battery"

// People are made up. Ada also sends the marks that end a wait for events.
var People = []Person{
	{Name: "Ada Bello", Email: "ada@example.com", Role: "owner"},
	{Name: "Ines Prado", Email: "ines@example.com", Role: "administrator"},
	{Name: "Mei Tanaka", Email: "mei@example.com", Role: "member"},
	{Name: "Noam Levy", Email: "noam@example.com", Role: "member"},
	{Name: "Gus Okafor", Email: "gus@example.com", Role: "guest"},
	{Name: "Dora Lind", Email: "dora@example.com", Role: "member", Deactivated: true},
}

// Step is a request and its answer, as it is saved.
type Step struct {
	Request string            `json:"request"`
	Values  map[string]string `json:"values,omitempty"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body"`
}

// Run is one case on one server.
type Run struct {
	ctx    context.Context
	server Server
	org    *Organization
	began  time.Time
	steps  []Step
	names  *names
	queues []*Queue
	marks  int
	until  time.Time // when the last mark must have arrived
	client *http.Client
	waits  []string
}

// stop ends a case early.
type stop struct {
	err     error
	waiting string
}

func (r *Run) fail(format string, args ...any) {
	panic(stop{err: fmt.Errorf(format, args...)})
}

// Result is what a server did in a case.
type Result struct {
	Steps []Step `json:"steps"`
	// Waiting names the operation that isn't built yet and ended the case.
	Waiting string `json:"-"`
}

// Do runs a case on a server.
func Do(ctx context.Context, server Server, c Case) (result Result, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	org, err := server.Start(ctx, c.PasswordsOff)
	if err != nil {
		return Result{}, err
	}
	if org.Close != nil {
		defer org.Close()
	}
	r := &Run{ctx: ctx, server: server, org: org, began: time.Now(), names: newNames(), client: org.Client, waits: c.Waits}
	for _, p := range People {
		if err := r.names.add("person", org.Accounts[first(p)].ID, first(p)); err != nil {
			return Result{}, err
		}
	}
	func() {
		defer func() {
			if s := recover(); s != nil {
				end, ok := s.(stop)
				if !ok {
					panic(s)
				}
				err, result.Waiting = end.err, end.waiting
			}
		}()
		c.Run(r)
	}()
	if err != nil {
		return result, err
	}
	for i, step := range r.steps {
		clean := cleaner{names: r.names, org: org, began: r.began, ended: time.Now()}
		if r.steps[i], err = clean.step(step); err != nil {
			return result, fmt.Errorf("answer %d, %s: %w", i+1, step.Request, err)
		}
	}
	result.Steps = r.steps
	return result, nil
}

// first is the name that cases use for a person.
func first(p Person) string {
	name, _, _ := strings.Cut(p.Name, " ")
	return name
}

// Who says how a request is signed in.
type Who struct {
	text    string
	prepare func(*Run, *http.Request)
}

func (r *Run) account(name string) Account {
	a, ok := r.org.Accounts[name]
	if !ok {
		r.fail("there is nobody called %s", name)
	}
	return a
}

// Anyone isn't signed in.
var Anyone = Who{"without signing in", func(*Run, *http.Request) {}}

// Key is a person with their API key.
func Key(name string) Who {
	return Who{"as " + name, func(r *Run, req *http.Request) {
		a := r.account(name)
		req.SetBasicAuth(a.Email, a.Key)
	}}
}

// WrongKey is a person with a key that has the right form but isn't theirs or
// anyone's.
func WrongKey(name string) Who {
	return Who{"as " + name + " with a wrong key", func(r *Run, req *http.Request) {
		a := r.account(name)
		end := "aaaa"
		if strings.HasSuffix(a.Key, end) {
			end = "bbbb"
		}
		req.SetBasicAuth(a.Email, a.Key[:len(a.Key)-len(end)]+end)
	}}
}

// OthersKey is a person with the key of another.
func OthersKey(name, other string) Who {
	return Who{"as " + name + " with the key of " + other, func(r *Run, req *http.Request) {
		req.SetBasicAuth(r.account(name).Email, r.account(other).Key)
	}}
}

// KeyInAddress is a bot whose key is in the address, as webhooks have it.
func KeyInAddress(name string) Who {
	return Who{"with the key of " + name + " in the address", func(r *Run, req *http.Request) {
		query := req.URL.Query()
		query.Set("api_key", r.account(name).Key)
		req.URL.RawQuery = query.Encode()
	}}
}

// ShortKey is a person with a key that lacks its end.
func ShortKey(name string) Who {
	return Who{"as " + name + " with a key that is too short", func(r *Run, req *http.Request) {
		a := r.account(name)
		req.SetBasicAuth(a.Email, a.Key[:len(a.Key)-1])
	}}
}

// MalformedKey is a person with something that can't be a key.
func MalformedKey(name string) Who {
	return Who{"as " + name + " with a malformed key", func(r *Run, req *http.Request) {
		req.SetBasicAuth(r.account(name).Email, "x")
	}}
}

// Authorization sends this header.
func Authorization(value string) Who {
	return Who{"with Authorization: " + value, func(_ *Run, req *http.Request) { req.Header.Set("Authorization", value) }}
}

// Session is a person who signed in with a browser.
func Session(name string) Who {
	return Who{"with a session of " + name, func(r *Run, req *http.Request) {
		cookies, err := r.org.SignIn(r.ctx, r.account(name))
		if err != nil {
			r.fail("signing in: %v", err)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
	}}
}

// Values are sent in the address for GET, and in a form otherwise.
type Values map[string]string

// Request asks one operation.
type Request struct {
	Who    Who
	Method string
	// Path is all of the address, such as /api/v1/messages/{first message}. A
	// name in braces stands for its identifier.
	Path   string
	Values Values
	// Waits is the ID of the operation in the contract, if Whisperwell may not
	// have it yet. Requests about signing in and addresses never wait.
	Waits string
	// Only keeps these fields of the answer, if there are any.
	Only []string
	// Files are sent as multipart, so an upload can carry more than one. Other
	// requests stay form-urlencoded.
	Files []File
	// JSON is the body, with Values in the address. Header goes with it.
	JSON   string
	Header map[string]string
}

// File is one part of an upload.
type File struct {
	Name, Body, Type string
	// Field is the part's name, or empty for filename.
	Field string
}

// Answer is what came back.
type Answer struct {
	run  *Run
	body any
}

var inBraces = regexp.MustCompile(`\{[^}]+\}`)

// fill puts identifiers in the place of names.
func (r *Run) fill(text string) string {
	return inBraces.ReplaceAllStringFunc(text, func(name string) string {
		id, ok := r.names.id(name[1 : len(name)-1])
		if !ok {
			r.fail("nothing is called %s", name)
		}
		return url.PathEscape(id)
	})
}

// Send asks, and saves the answer.
func (r *Run) Send(q Request) Answer {
	step, answer := r.ask(q)
	r.steps = append(r.steps, step)
	return answer
}

// ask is Send without saving the answer.
func (r *Run) ask(q Request) (Step, Answer) {
	step, answer := r.send(q)
	if q.Waits != "" && !slices.Contains(r.waits, q.Waits) {
		r.fail("the case doesn't list %s in its Waits", q.Waits)
	}
	if q.Waits != "" && !r.server.Built(q.Waits) {
		body, _ := answer.body.(map[string]any)
		if step.Status != http.StatusNotFound || body["code"] != "NOT_SUPPORTED" {
			r.fail("%s waits for %s, but answers %d %v", step.Request, q.Waits, step.Status, answer.body)
		}
		panic(stop{waiting: q.Waits})
	}
	return step, answer
}

func (r *Run) send(q Request) (Step, Answer) {
	step := Step{Request: q.Method + " " + q.Path + " " + q.Who.text, Values: q.Values, Headers: map[string]string{}}
	if q.JSON != "" {
		// The saved request has the body, and the headers that matter.
		step.Values = maps.Clone(q.Values)
		if step.Values == nil {
			step.Values = Values{}
		}
		step.Values["body"] = q.JSON
		for name, value := range q.Header {
			step.Values[name] = value
		}
	}
	if len(q.Files) > 0 {
		// The saved request names the files. The bytes are the same every time.
		step.Values = maps.Clone(q.Values)
		if step.Values == nil {
			step.Values = Values{}
		}
		names := make([]string, len(q.Files))
		for i, f := range q.Files {
			names[i] = f.Name
		}
		step.Values["files"] = strings.Join(names, ", ")
	}
	values := url.Values{}
	for name, value := range q.Values {
		if name == "password" && value == "{password}" {
			value = Password
		}
		values.Set(name, r.fillJSON(value))
	}
	address := r.org.URL + r.fill(q.Path)
	var body io.Reader
	var contentType string
	if q.Method == http.MethodGet || q.Method == http.MethodHead {
		if len(values) > 0 {
			address += "?" + values.Encode()
		}
	} else if q.JSON != "" {
		address += "?" + values.Encode()
		body, contentType = strings.NewReader(q.JSON), "application/json"
	} else if len(q.Files) > 0 {
		body, contentType = r.multipart(values, q.Files)
	} else {
		body = strings.NewReader(values.Encode())
		contentType = "application/x-www-form-urlencoded"
	}
	req, err := http.NewRequestWithContext(r.ctx, q.Method, address, body)
	if err != nil {
		r.fail("%w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("User-Agent", "ZulipParity/1.0")
	for name, value := range q.Header {
		req.Header.Set(name, value)
	}
	q.Who.prepare(r, req)
	res, err := r.client.Do(req)
	if err != nil {
		r.fail("%w", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		r.fail("%w", err)
	}
	step.Status = res.StatusCode
	if allow := res.Header.Get("Allow"); allow != "" {
		methods := strings.Split(strings.ReplaceAll(allow, " ", ""), ",")
		slices.Sort(methods)
		step.Headers["Allow"] = strings.Join(methods, ", ")
	}
	if value := res.Header.Get("WWW-Authenticate"); value != "" {
		step.Headers["WWW-Authenticate"] = value
	}
	if res.Header.Get("Retry-After") != "" {
		step.Headers["Retry-After"] = "present"
	}
	isJSON := strings.HasPrefix(res.Header.Get("Content-Type"), "application/json")
	switch {
	case len(data) == 0:
	case isJSON || data[0] == '{':
		if !isJSON {
			step.Headers["Content-Type"] = "not JSON, although the body is"
		}
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		decoder.UseNumber()
		if err := decoder.Decode(&step.Body); err != nil {
			r.fail("%s: %w", step.Request, err)
		}
	default:
		step.Body = "a page"
	}
	if body, ok := step.Body.(map[string]any); ok && len(q.Only) > 0 {
		for name := range body {
			if !slices.Contains(q.Only, name) {
				delete(body, name)
			}
		}
	}
	return step, Answer{run: r, body: step.Body}
}

// inJSON is {{name}} in a value, because one brace is JSON.
var inJSON = regexp.MustCompile(`\{\{[^}]+\}\}`)

func (r *Run) fillJSON(text string) string {
	return inJSON.ReplaceAllStringFunc(text, func(name string) string {
		id, ok := r.names.id(name[2 : len(name)-2])
		if !ok {
			r.fail("nothing is called %s", name)
		}
		return id
	})
}

// multipart sends values and files. The part's name is filename unless the file says otherwise.
func (r *Run) multipart(values url.Values, files []File) (io.Reader, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, all := range values {
		for _, value := range all {
			if err := w.WriteField(name, value); err != nil {
				r.fail("%w", err)
			}
		}
	}
	for _, f := range files {
		kind := f.Type
		if kind == "" {
			kind = "application/octet-stream"
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": cmp.Or(f.Field, "filename"), "filename": f.Name}))
		h.Set("Content-Type", kind)
		part, err := w.CreatePart(h)
		if err != nil {
			r.fail("%w", err)
		}
		if _, err := part.Write([]byte(f.Body)); err != nil {
			r.fail("%w", err)
		}
	}
	if err := w.Close(); err != nil {
		r.fail("%w", err)
	}
	return &buf, w.FormDataContentType()
}

// Text is the string at a place in the answer, such as url.
func (a Answer) Text(at string) string {
	value, ok := lookup(a.body, at)
	if !ok {
		a.run.fail("there is no %s in %v", at, a.body)
	}
	text, ok := value.(string)
	if !ok {
		a.run.fail("%s is %v, not text", at, value)
	}
	return text
}

// Name calls the identifier at a place in the answer, such as
// events[0].message.id, by a name. kind is one of those in identifiers.
func (a Answer) Name(kind, at, name string) {
	value, ok := lookup(a.body, at)
	if !ok {
		a.run.fail("there is no %s in %v", at, a.body)
	}
	id, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if err != nil {
		a.run.fail("%s is %v, not an identifier", at, value)
	}
	if err := a.run.names.add(kind, id, name); err != nil {
		a.run.fail("%w", err)
	}
}

// Account lets the bot that this answer is about send requests. Its address is in another
// answer.
func (a Answer) Account(name string, other Answer, at string) {
	key, ok := lookup(a.body, "api_key")
	email, found := lookup(other.body, at)
	if !ok || !found {
		a.run.fail("there is no key or address of %s", name)
	}
	all := maps.Clone(a.run.org.Accounts) // other cases may have the same map
	all[name] = Account{Email: fmt.Sprint(email), Key: fmt.Sprint(key)}
	a.run.org.Accounts = all
}

// lookup finds a place such as events[0].message.id.
func lookup(value any, at string) (any, bool) {
	for part := range strings.SplitSeq(strings.ReplaceAll(at, "[", ".["), ".") {
		if part == "" {
			continue
		}
		if index, ok := strings.CutPrefix(part, "["); ok {
			list, _ := value.([]any)
			i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
			if err != nil || i >= len(list) {
				return nil, false
			}
			value = list[i]
			continue
		}
		object, _ := value.(map[string]any)
		var ok bool
		if value, ok = object[part]; !ok {
			return nil, false
		}
	}
	return value, true
}
