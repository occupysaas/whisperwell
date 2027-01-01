// Adapted from Zulip: zerver/lib/rest.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The routes come from the API
// contract, /api/v1/ takes only API keys and /json/ only sessions.

// Package zulipapi answers Zulip's API: it finds the operation for a request,
// checks who sent it, reads its values and answers in Zulip's form.
package zulipapi

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
)

//go:embed operations.json
var contract []byte

// operation is one of Zulip's operations, as api/extract.mjs writes it.
type operation struct {
	ID     string
	Method string
	Path   string
	// Who is "anyone", "key" or "both".
	Who string
	// Browser is true if /json/ has it for a session although Who isn't "both".
	Browser bool
	// Numbers are the values in the path that are whole numbers.
	Numbers []string
	Fields  map[string]field
	// Rest is true if the last value may contain slashes.
	Rest bool
	// LeftOut is true if 0.1.0 doesn't have it.
	LeftOut bool

	segments []string
}

// field is a value of a request besides those in the path.
type field struct {
	Types    []string
	JSON     bool
	File     bool
	Required bool
	// Enum lists the allowed values, if only some are.
	Enum []json.RawMessage
}

func operations() []operation {
	var all []operation
	if err := json.Unmarshal(contract, &all); err != nil {
		panic(err)
	}
	for i := range all {
		all[i].segments = strings.Split(all[i].Path[1:], "/")
	}
	// Fixed parts win over numbers, and numbers over any text.
	slices.SortStableFunc(all, func(a, b operation) int {
		for i := range min(len(a.segments), len(b.segments)) {
			if d := a.rank(i) - b.rank(i); d != 0 {
				return d
			}
		}
		return 0
	})
	return all
}

func (o operation) rank(i int) int {
	name, value := o.value(i)
	switch {
	case !value:
		return 0
	case slices.Contains(o.Numbers, name):
		return 1
	}
	return 2
}

// value returns the name of part i of the path if it is a value.
func (o operation) value(i int) (string, bool) {
	name, ok := strings.CutPrefix(o.segments[i], "{")
	return strings.TrimSuffix(name, "}"), ok
}

// match returns the values in the path if o has this address.
func (o operation) match(segments []string) (map[string]string, bool) {
	if last := len(o.segments) - 1; o.Rest && len(segments) > last {
		segments = append(slices.Clone(segments[:last]), strings.Join(segments[last:], "/"))
	}
	if len(segments) != len(o.segments) {
		return nil, false
	}
	values := map[string]string{}
	for i, part := range segments {
		switch o.rank(i) {
		case 0:
			if part != o.segments[i] {
				return nil, false
			}
			continue
		case 1:
			if part == "" || strings.Trim(part, "0123456789") != "" {
				return nil, false
			}
		default:
			if part == "" {
				return nil, false
			}
		}
		name, _ := o.value(i)
		values[name] = part
	}
	return values, true
}

func (o operation) sameAddress(p operation) bool {
	for i := range o.segments {
		if o.rank(i) != p.rank(i) || o.rank(i) == 0 && o.segments[i] != p.segments[i] {
			return false
		}
	}
	return len(o.segments) == len(p.segments)
}

// Handler does an operation. What it returns becomes a JSON object. Nil is an
// answer that only says that it worked.
type Handler func(*Call) (any, error)

// API answers the addresses below /api/ and /json/.
type API struct {
	Auth *auth.Service
	// FileLimit is the largest upload, in bytes. Nil means the limit in this
	// package. A pointer to 0 turns uploads off.
	FileLimit *int64
	// BotKey is called when by gave a bot a new key, before that is saved.
	BotKey func(ctx context.Context, tx pgx.Tx, by, bot auth.User) error

	operations []operation
	handlers   map[string]Handler
}

// New returns an API without any operations.
func New(accounts *auth.Service) *API {
	return &API{Auth: accounts, operations: operations(), handlers: map[string]Handler{}}
}

// Handle adds the operation with this ID in the contract. api/built.txt has to
// name it too.
func (a *API) Handle(id string, h Handler) {
	known := slices.ContainsFunc(a.operations, func(o operation) bool { return o.ID == id && id != "" })
	if !known || a.handlers[id] != nil {
		panic(fmt.Sprintf("zulipapi: %q is not in the contract, or is here twice", id))
	}
	a.handlers[id] = h
}

// Built returns the IDs of the operations that work, sorted.
func (a *API) Built() []string {
	ids := []string{}
	for id := range a.handlers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := a.serve(w, r); err != nil {
		WriteError(w, r, err)
	}
}

func (a *API) serve(w http.ResponseWriter, r *http.Request) error {
	path, isAPI := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1/")
	isJSON := false
	if !isAPI {
		path, isJSON = strings.CutPrefix(r.URL.EscapedPath(), "/json/")
	}
	if !isAPI && !isJSON {
		return errNoAddress
	}
	// The server's own protection doesn't look at GET. Old browsers don't say
	// where a request comes from, but they can't read the answer either.
	if from := r.Header.Get("Sec-Fetch-Site"); isJSON && from != "" && from != "same-origin" && from != "none" {
		return errCrossSite
	}
	segments := strings.Split(path, "/")
	for i, part := range segments {
		plain, err := url.PathUnescape(part)
		if err != nil {
			return errNoAddress
		}
		segments[i] = plain
	}

	o, values, methods := a.find(r.Method, segments, isJSON)
	if o != nil {
		return a.call(&Call{Request: r, Writer: w, path: values, operation: o, fileLimit: a.FileLimit}, isJSON)
	}
	if len(methods) == 0 {
		return errNoAddress
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return &Error{Status: http.StatusMethodNotAllowed, Message: "Method Not Allowed", Data: map[string]any{"allowed_methods": methods}}
}

// Run does an operation for the server itself, as user: path has the values in its address, and
// values the others, as texts. Checks and limits are those of a request from outside.
func (a *API) Run(w http.ResponseWriter, r *http.Request, user auth.User, id string, path, values map[string]string) (any, error) {
	i := slices.IndexFunc(a.operations, func(o operation) bool { return o.ID == id })
	if i < 0 || a.handlers[id] == nil {
		return nil, fmt.Errorf("zulipapi: there is no %q to run", id)
	}
	inside := r.Clone(r.Context())
	inside.Method, inside.Body = a.operations[i].Method, http.NoBody
	if values == nil {
		values = map[string]string{}
	}
	return a.handlers[id](&Call{Request: inside, Writer: w, User: user, path: path, operation: &a.operations[i], values: values, fileLimit: a.FileLimit})
}

// find returns the operation for a request and the values in its path. If the
// address only has other methods, it returns those.
func (a *API) find(method string, segments []string, isJSON bool) (*operation, map[string]string, []string) {
	// The first address that fits decides. Its other methods aren't looked for
	// at an address that is less exact.
	var first *operation
	methods := []string{}
	for i := range a.operations {
		o := &a.operations[i]
		values, ok := o.match(segments)
		if !ok || first != nil && !first.sameAddress(*o) || isJSON && o.Who == "anyone" && !o.Browser {
			continue
		}
		if first == nil {
			first = o
		}
		methods = append(methods, o.Method)
		if o.Method == "GET" {
			methods = append(methods, "HEAD")
		}
		if o.Method == method || o.Method == "GET" && method == "HEAD" {
			return o, values, nil
		}
	}
	slices.Sort(methods)
	return nil, nil, methods
}

func (a *API) call(c *Call, isJSON bool) error {
	o := c.operation
	if o.LeftOut || isJSON && o.Who == "key" {
		return notSupported(c.Request)
	}
	if isJSON || o.Who != "anyone" {
		var err error
		if c.User, err = a.user(c, isJSON); err != nil {
			return err
		}
	}
	if c.User.BotType == auth.WebhookBot && o.ID != "send-message" {
		return unauthorized("Basic", "This API is not available to incoming webhook bots.")
	}
	h := a.handlers[o.ID]
	if h == nil {
		return notSupported(c.Request)
	}
	if err := c.parse(); err != nil {
		return err
	}
	defer c.close()
	answer, err := h(c)
	if err != nil {
		return err
	}
	return c.succeed(answer)
}

// user finds who sent the request. An API key works only at /api/v1/ and a
// session only at /json/, so that a page can't use one to get the other.
func (a *API) user(c *Call, isJSON bool) (auth.User, error) {
	if isJSON {
		user, ok, err := a.Auth.SessionUser(c.Request)
		if err == nil && !ok {
			err = unauthorized("Session", "Not logged in: API authentication or user session required")
		}
		return user, err
	}
	header := c.Request.Header.Get("Authorization")
	if header == "" {
		return auth.User{}, unauthorized("Basic", "Not logged in: API authentication or user session required")
	}
	if scheme, _, _ := strings.Cut(header, " "); !strings.EqualFold(scheme, "Basic") {
		return auth.User{}, Fail("This endpoint requires HTTP basic authentication.")
	}
	if _, _, ok := c.Request.BasicAuth(); !ok {
		return auth.User{}, unauthorized("Basic", "Invalid authorization header for basic auth")
	}
	user, ok, err := a.Auth.KeyUser(c.Writer, c.Request)
	if errors.Is(err, auth.ErrKeyForm) {
		err = unauthorized("Basic", "Malformed API key")
	}
	if err == nil && !ok {
		err = unauthorized("Basic", "Invalid API key")
	}
	return user, err
}

// SignedOut is the answer if the session or key of a request has ended since.
func (c *Call) SignedOut() error {
	if strings.HasPrefix(c.Request.URL.Path, "/json/") {
		return unauthorized("Session", "Not logged in: API authentication or user session required")
	}
	return unauthorized("Basic", "Invalid API key")
}
