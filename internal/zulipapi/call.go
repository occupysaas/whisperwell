// Adapted from Zulip: zerver/lib/typed_endpoint.py and zerver/lib/request.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The API contract says what each
// value may be, instead of the types of a Python function.

package zulipapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

const (
	// maxForm is the size of a request without files. Zulip takes 25 MB.
	maxForm = 1 << 20
	// maxUpload is the size of a request with files when the server sets none.
	// Zulip takes 100 MB unless it's set otherwise.
	maxUpload = 25 << 20
)

// ErrNoFile means the request had no file. ErrTwoFiles means it had two.
var (
	ErrNoFile   = errors.New("zulipapi: no file")
	ErrTwoFiles = errors.New("zulipapi: two files")
)

// Call is a request for an operation.
type Call struct {
	Request *http.Request
	Writer  http.ResponseWriter
	// User sent the request. It's empty if the operation is for anyone.
	User auth.User
	// Files are the uploaded files. As in Zulip, their names in the form don't matter.
	Files []*multipart.FileHeader

	path      map[string]string
	operation *operation
	values    map[string]string
	form      *multipart.Form
	ignored   []string
	// fileLimit is the largest file, in bytes. Nil means maxUpload. A pointer
	// to 0 turns uploads off and keeps the ordinary form limit.
	fileLimit *int64
}

// Path returns a value in the address.
func (c *Call) Path(name string) string {
	value, ok := c.path[name]
	if !ok {
		panic("zulipapi: " + c.operation.Path + " has no " + name)
	}
	return value
}

// ID returns a number in the address. One that is too large belongs to nothing,
// like 0.
func (c *Call) ID(name string) int64 {
	id, err := strconv.ParseInt(c.Path(name), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// parse reads the values and files of the request. A value in the body wins over
// one in the address, and the last of several over the others.
func (c *Call) parse() error {
	query, err := parseQuery(c.Request.URL.RawQuery)
	if err != nil {
		return err
	}
	c.values = map[string]string{}
	add := func(all url.Values) error {
		for name, values := range all {
			value := values[len(values)-1]
			if !utf8.ValidString(name) || !utf8.ValidString(value) {
				return Fail("Malformed payload")
			}
			c.values[name] = value
		}
		return nil
	}
	if err := add(query); err != nil {
		return err
	}
	if c.Request.Method == "GET" || c.Request.Method == "HEAD" {
		return nil
	}
	kind, _, _ := mime.ParseMediaType(c.Request.Header.Get("Content-Type"))
	switch kind {
	case "application/x-www-form-urlencoded":
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxForm))
		if err != nil {
			return bodyError(err)
		}
		form, err := parseQuery(string(body))
		if err != nil {
			return err
		}
		return add(form)
	case "multipart/form-data":
		file := false
		for _, f := range c.operation.Fields {
			if f.File {
				file = true
			}
		}
		if file {
			// The file is read later, by ReadFile, so it isn't kept in memory.
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, c.uploadCap())
			return nil
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxForm)
		reader, err := c.Request.MultipartReader()
		if err != nil {
			return Fail("Malformed payload")
		}
		if c.form, err = reader.ReadForm(maxForm); err != nil {
			return bodyError(err)
		}
		for _, files := range c.form.File {
			c.Files = append(c.Files, files...)
		}
		if err := add(c.form.Value); err != nil {
			c.close()
			return err
		}
	}
	return nil
}

// uploadCap is how many bytes a request with a file may have.
func (c *Call) uploadCap() int64 {
	switch c.operation.ID {
	case "upload-custom-emoji", "upload-avatar", "create-bot", "update-bot":
		return 6 << 20
	}
	if c.fileLimit == nil {
		return maxUpload
	}
	if *c.fileLimit <= 0 {
		return maxForm
	}
	return *c.fileLimit + (1 << 20) // room for the rest of the form
}

// ReadFile gives the one uploaded file to use, as a stream. The function has to
// read the body. A request that isn't multipart, or that has no file, is ErrNoFile.
func (c *Call) ReadFile(use func(name, declared string, body io.Reader) error) error {
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return ErrNoFile
	}
	saw := false
	left := maxForm // for all other fields together
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return bodyError(err)
		}
		name, file := partFileName(part)
		if !file {
			data, err := io.ReadAll(io.LimitReader(part, int64(left)+1))
			if err != nil {
				return bodyError(err)
			}
			// 100 for what a field needs besides its text.
			if left -= len(part.FormName()) + len(data) + 100; left < 0 {
				return &Error{Status: http.StatusRequestEntityTooLarge, Code: "BAD_REQUEST", Message: "The request is too large."}
			}
			if c.values == nil {
				c.values = map[string]string{}
			}
			field, value := part.FormName(), string(data)
			if !utf8.ValidString(field) || !utf8.ValidString(value) {
				return Fail("Malformed payload")
			}
			c.values[field] = value
			continue
		}
		if saw {
			return ErrTwoFiles // closing the part would read the rest of it first
		}
		saw = true
		err = use(name, part.Header.Get("Content-Type"), part)
		if err != nil {
			return err // the first failure is the answer; a later file isn't checked
		}
		if _, err = io.Copy(io.Discard, part); err != nil {
			return bodyError(err)
		}
	}
	if !saw {
		return ErrNoFile
	}
	return nil
}

// partFileName reports the file's name. An empty name is still a file when the
// part says it has one; a part without that is ordinary text.
func partFileName(part *multipart.Part) (string, bool) {
	if name := part.FileName(); name != "" {
		return name, true
	}
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil {
		return "", false
	}
	name, ok := params["filename"]
	return name, ok
}

// close removes files that didn't fit in memory.
func (c *Call) close() {
	if c.form != nil {
		_ = c.form.RemoveAll()
	}
}

func bodyError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &Error{Status: http.StatusRequestEntityTooLarge, Code: "BAD_REQUEST", Message: "The request is too large."}
	}
	return Fail("Malformed payload")
}

// parseQuery reads a query or a form. Unlike Go, Zulip takes a semicolon as text.
func parseQuery(text string) (url.Values, error) {
	values, err := url.ParseQuery(strings.ReplaceAll(text, ";", "%3B"))
	if err != nil {
		return nil, Fail("Malformed payload")
	}
	return values, nil
}

// Read puts the values of the request into the struct that into points to, by
// the names in its json tags: a type of package api, or part of one.
func (c *Call) Read(into any) error {
	object := map[string]json.RawMessage{}
	names := []string{}
	for name := range c.operation.Fields {
		names = append(names, name)
	}
	slices.Sort(names) // so that the same request always gets the same error
	for _, name := range names {
		f := c.operation.Fields[name]
		if f.File {
			continue
		}
		text, ok := c.values[name]
		if !ok {
			if f.Required {
				return &Error{Code: "REQUEST_VARIABLE_MISSING", Message: "Missing '" + name + "' argument", Data: map[string]any{"var_name": name}}
			}
			continue
		}
		value, err := f.read(name, text)
		if err != nil {
			return err
		}
		if len(f.Enum) > 0 && !slices.ContainsFunc(f.Enum, func(allowed json.RawMessage) bool { return bytes.Equal(allowed, bytes.TrimSpace(value)) }) {
			if c.operation.ID == "update-presence" && name == "status" {
				return Fail("Invalid status: " + text)
			}
			if slices.Contains(f.Types, "integer") || name == "type" && strings.HasSuffix(c.operation.ID, "-scheduled-message") {
				return Fail("Invalid " + name + ": Value error, Not in the list of possible values")
			}
			return Fail("Invalid " + name)
		}
		object[name] = value
	}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false) // values stay as they were sent
	if err := encoder.Encode(object); err != nil {
		return err
	}
	err := json.Unmarshal(data.Bytes(), into)
	var wrong *json.UnmarshalTypeError
	if errors.As(err, &wrong) {
		return typeError(wrong)
	}
	return err
}

// read turns the text of a value into JSON of a type that f allows.
func (f field) read(name, text string) (json.RawMessage, error) {
	isText := len(f.Types) == 0 && !f.JSON || slices.Contains(f.Types, "string")
	quoted := func() json.RawMessage {
		data, _ := json.Marshal(text)
		return data
	}
	if isText && !f.JSON && !slices.ContainsFunc(f.Types, func(t string) bool { return t != "string" && t != "null" }) {
		return quoted(), nil
	}
	valid := json.Valid([]byte(text))
	if valid && (len(f.Types) == 0 || slices.Contains(f.Types, typeOf(text))) {
		return json.RawMessage(text), nil
	}
	// Programs send some texts without quotes, such as the name of a channel.
	if isText {
		return quoted(), nil
	}
	if !valid {
		return nil, Fail(name + " is not valid JSON")
	}
	if len(f.Types) == 1 {
		if what, ok := typeNames[f.Types[0]]; ok {
			return nil, Fail(name + " is not " + what)
		}
	}
	return nil, Fail("Invalid " + name)
}

var typeNames = map[string]string{
	"boolean": "a boolean", "integer": "an integer", "number": "a float",
	"array": "a list", "object": "a dict", "string": "a string",
}

// typeOf returns the type of valid JSON.
func typeOf(text string) string {
	text = strings.TrimSpace(text)
	switch text[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	if strings.ContainsAny(text, ".eE") {
		return "number"
	}
	return "integer"
}

// typeError names the wrong value inside JSON in Zulip's way: narrow["operator"].
func typeError(wrong *json.UnmarshalTypeError) error {
	name, rest, inside := strings.Cut(wrong.Field, ".")
	if inside {
		for part := range strings.SplitSeq(rest, ".") {
			if _, err := strconv.Atoi(part); err == nil {
				name += "[" + part + "]"
			} else {
				name += fmt.Sprintf("[%q]", part)
			}
		}
	}
	if strings.HasSuffix(name, "]") && wrong.Type.Kind() == reflect.Int64 && !strings.HasPrefix(wrong.Value, "number ") {
		return Fail(name + " is not an integer")
	}
	if strings.HasPrefix(wrong.Value, "number ") {
		if n, err := strconv.ParseFloat(strings.TrimPrefix(wrong.Value, "number "), 64); err == nil && math.Abs(n) > math.MaxInt32 && n == math.Trunc(n) {
			return Fail(name + " is too large")
		}
	}
	return Fail("Invalid " + name)
}

// Ignore names a value that the contract has but this server does nothing with yet.
func (c *Call) Ignore(name string) { c.ignored = append(c.ignored, name) }

// Default sets a value that the request leaves out.
func (c *Call) Default(name, value string) {
	if _, ok := c.values[name]; !ok {
		c.values[name] = value
	}
}

// Undocumented returns a value that the contract doesn't have, for those that a request
// must not have either.
func (c *Call) Undocumented(name string) (string, bool) {
	value, ok := c.values[name]
	return value, ok
}

var agent = regexp.MustCompile(`^[^/ ]*[^0-9/(]*`)

// Client is the name of the program that sent the request: what it calls itself, or
// else the start of its User-Agent. The web app has no name of its own.
func (c *Call) Client() string {
	name, ok := c.values["client"]
	switch {
	case ok:
	case strings.HasPrefix(c.Request.URL.Path, "/json/"):
		name = "website"
	default:
		name = strings.TrimSpace(agent.FindString(c.Request.UserAgent()))
	}
	name = strings.ToValidUTF8(strings.ReplaceAll(name, "\x00", ""), "")
	if name == "" {
		return "Unspecified"
	}
	if long := []rune(name); len(long) > 30 {
		name = string(long[:30])
	}
	return name
}

// succeed answers with answer and Zulip's common fields.
func (c *Call) succeed(answer any) error {
	object := map[string]json.RawMessage{}
	if answer != nil {
		data, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		if err := decoder.Decode(&object); err != nil {
			return fmt.Errorf("the answer of %s is not an object: %w", c.operation.ID, err)
		}
	}
	object["result"], object["msg"] = json.RawMessage(`"success"`), json.RawMessage(`""`)
	ignored := slices.Clone(c.ignored)
	for name := range c.values {
		// Zulip reads client everywhere: a program's name for itself.
		if _, ok := c.operation.Fields[name]; !ok && name != "client" {
			ignored = append(ignored, name)
		}
	}
	delete(object, "ignored_parameters_unsupported")
	if len(ignored) > 0 {
		slices.Sort(ignored)
		data, err := json.Marshal(ignored)
		if err != nil {
			return err
		}
		object["ignored_parameters_unsupported"] = data
	}
	httpapi.JSON(c.Writer, http.StatusOK, object)
	return nil
}
