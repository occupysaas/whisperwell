// Package httpapi holds what every API handler needs: reading and writing
// JSON, and answering with errors in the API's format.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/api"
)

const maxBody = 1 << 20

// Error is an answer other than success. Fields maps field names to messages.
type Error struct {
	Status  int
	Message string
	Fields  map[string]string
}

func (e *Error) Error() string { return e.Message }

// Fail returns an Error with a message.
func Fail(status int, message string) *Error { return &Error{Status: status, Message: message} }

// Invalid returns a 400 for the given fields.
func Invalid(fields map[string]string) *Error {
	return &Error{Status: http.StatusBadRequest, Fields: fields}
}

// Handle turns a returned error into an answer. Errors other than *Error are
// logged and their text is not sent.
func Handle(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			WriteError(w, r, err)
		}
	}
}

// WriteError answers with err.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	known := Known(r, err)
	messages, fields := []string{}, known.Fields
	if known.Message != "" {
		messages = append(messages, known.Message)
	}
	if fields == nil {
		fields = map[string]string{}
	}
	JSON(w, known.Status, api.Error{ErrorMessages: messages, Errors: fields})
}

// Known gives the answer for err. An error that isn't expected is logged, and
// the answer doesn't say what it was.
func Known(r *http.Request, err error) *Error {
	var known *Error
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &known):
		return known
	case errors.As(err, &pg) && (pg.Code == "22021" || pg.Code == "22P05"):
		return Fail(http.StatusBadRequest, "The request contains characters that can't be stored.")
	case errors.As(err, &pg) && pg.Code == "40P01":
		// PostgreSQL ended one of two requests that waited for each other.
		slog.Warn("two requests blocked each other", "method", r.Method, "path", r.URL.Path, "error", err)
		return Fail(http.StatusConflict, "Someone else changed this at the same moment. Try again.")
	}
	if r.Context().Err() == nil {
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	return Fail(http.StatusInternalServerError, "Something went wrong on the server.")
}

// JSON answers with body.
func JSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Read decodes the request body into a T.
func Read[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var body T
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	err := decoder.Decode(&body)
	if err == nil {
		if _, err = decoder.Token(); err == io.EOF {
			return body, nil
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return body, Fail(http.StatusRequestEntityTooLarge, "The request body is too large.")
	}
	return body, Fail(http.StatusBadRequest, "The request body is not valid JSON for this operation.")
}

// Page reads startAt and maxResults. A larger maxResults than the limit gives the
// limit.
func Page(q url.Values, size, limit int) (startAt int64, maxResults int, err error) {
	number := func(name string, fallback int64) int64 {
		if !q.Has(name) {
			return fallback
		}
		n, parseErr := strconv.ParseInt(q.Get(name), 10, 64)
		if parseErr != nil || n < 0 {
			err = Fail(http.StatusBadRequest, name+" must be a whole number that isn't negative.")
		}
		return n
	}
	startAt = number("startAt", 0)
	maxResults = int(min(number("maxResults", int64(size)), int64(limit)))
	return startAt, maxResults, err
}

// ID reads a number in the address of a request. 0 belongs to nothing.
func ID(r *http.Request, name string) int64 {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
