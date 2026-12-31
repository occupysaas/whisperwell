// Adapted from Zulip: zerver/lib/exceptions.py, zerver/lib/response.py and
// zerver/middleware.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with the code NOT_SUPPORTED added.

package zulipapi

import (
	"errors"
	"maps"
	"net/http"
	"strconv"

	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// Error is an answer other than success, in Zulip's form.
type Error struct {
	// Status is 400 if it's 0.
	Status  int
	Code    string
	Message string
	// Data has more fields of the answer.
	Data map[string]any
	// Authenticate names the way to sign in.
	Authenticate string
}

func (e *Error) Error() string { return e.Message }

// Fail returns an error that only has a message.
func Fail(message string) *Error { return &Error{Code: "BAD_REQUEST", Message: message} }

var errNoAddress = &Error{Status: http.StatusNotFound, Code: "BAD_REQUEST", Message: "There is nothing at this address."}

func (c *Call) Unsupported() error { return notSupported(c.Request) }

func notSupported(r *http.Request) *Error {
	return &Error{Status: http.StatusNotFound, Code: "NOT_SUPPORTED", Message: "Whisperwell doesn't support this operation: " + r.Method + " " + r.URL.Path}
}

func unauthorized(scheme, message string) *Error {
	return &Error{Status: http.StatusUnauthorized, Code: "UNAUTHORIZED", Message: message, Authenticate: scheme}
}

// CrossSite refuses a request that another site's page sent.
func CrossSite(w http.ResponseWriter, r *http.Request) {
	WriteError(w, r, errCrossSite)
}

const fromElsewhere = "the request comes from another site"

var errCrossSite = &Error{Status: http.StatusForbidden, Code: "CSRF_FAILED", Message: "CSRF error: " + fromElsewhere, Data: map[string]any{"reason": fromElsewhere}}

// WriteError answers with err. Errors of the rest of the server get Zulip's form.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		known := httpapi.Known(r, err)
		e = &Error{Status: known.Status, Code: "BAD_REQUEST", Message: known.Message}
		switch known.Status {
		case http.StatusTooManyRequests:
			e.Code = "RATE_LIMIT_HIT"
			if wait, err := strconv.Atoi(w.Header().Get("Retry-After")); err == nil {
				e.Data = map[string]any{"retry-after": wait}
			}
		case http.StatusUnauthorized:
			e.Code = "UNAUTHORIZED"
		case http.StatusInternalServerError:
			e.Code, e.Message = "", "Internal server error"
		}
	}
	body := map[string]any{}
	maps.Copy(body, e.Data)
	body["result"], body["msg"] = "error", e.Message
	if e.Code != "" {
		body["code"] = e.Code
	}
	if e.Authenticate != "" {
		w.Header().Set("WWW-Authenticate", e.Authenticate+` realm="whisperwell"`)
	}
	status := e.Status
	if status == 0 {
		status = http.StatusBadRequest
	}
	httpapi.JSON(w, status, body)
}
