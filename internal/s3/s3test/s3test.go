// Package s3test is a made-up S3 service for tests.
package s3test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The credentials and region the service accepts.
const (
	AccessKey = "test-access-key"
	SecretKey = "test-secret-key"
	Region    = "us-east-1"
)

// bucket is the name in path-style addresses.
const bucket = "bucket"

// Object is an object the service keeps.
type Object struct {
	Key         string
	ContentType string
	Data        []byte
}

// Server is a made-up S3 service that keeps objects in memory and checks
// every request's signature.
type Server struct {
	// URL is the bucket's address in path style, such as
	// http://127.0.0.1:1234/bucket.
	URL string
	// VirtualURL is the bucket's address in virtual-hosted style: the host
	// stands for the bucket and the path is only the object's key.
	VirtualURL string
	// Requests counts the requests the service got.
	Requests atomic.Int64

	mu       sync.Mutex
	objects  map[string]Object
	failures []string
}

// New starts a service that ends with the test.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{objects: map[string]Object{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL + "/" + bucket
	s.VirtualURL = srv.URL
	return s
}

// Fail sets the answers for the requests that follow, one for each request:
// an HTTP status such as "500", "drop" to hang up, or empty for the usual
// answer. When the list ends, requests are answered as usual.
func (s *Server) Fail(answers ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = slices.Clone(answers)
}

func (s *Server) nextFailure() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) == 0 {
		return ""
	}
	answer := s.failures[0]
	s.failures = s.failures[1:]
	return answer
}

// Object returns what is stored under key.
func (s *Server) Object(key string) (Object, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return Object{}, false
	}
	obj.Data = bytes.Clone(obj.Data)
	return obj, true
}

// Objects returns what is stored, ordered by key.
func (s *Server) Objects() []Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Object, 0, len(s.objects))
	for _, obj := range s.objects {
		obj.Data = bytes.Clone(obj.Data)
		out = append(out, obj)
	}
	slices.SortFunc(out, func(a, b Object) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// Put stores an object without a request, as if a client had sent it.
func (s *Server) Put(key, contentType string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = Object{Key: key, ContentType: contentType, Data: bytes.Clone(data)}
}

// ServeHTTP answers one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Requests.Add(1)
	if answer := s.nextFailure(); answer != "" {
		if answer == "drop" {
			panic(http.ErrAbortHandler)
		}
		status, err := strconv.Atoi(answer)
		if err != nil {
			status = http.StatusInternalServerError
		}
		code := "InternalError"
		switch status {
		case http.StatusForbidden:
			code = "AccessDenied"
		case http.StatusNotFound:
			code = "NoSuchKey"
		}
		writeError(w, status, code, "The made-up service failed on purpose.")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "IncompleteBody", "The request body could not be read.")
		return
	}
	if refused := check(r, body); refused != nil {
		writeError(w, refused.status, refused.code, refused.message)
		return
	}
	key := objectKey(r)
	switch r.Method {
	case http.MethodPut:
		if key == "" {
			writeError(w, http.StatusBadRequest, "InvalidArgument", "The object key is empty.")
			return
		}
		s.mu.Lock()
		s.objects[key] = Object{Key: key, ContentType: r.Header.Get("Content-Type"), Data: body}
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodGet, http.MethodHead:
		obj, ok := s.Object(key)
		if !ok {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
			} else {
				writeError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
			}
			return
		}
		if obj.ContentType != "" {
			w.Header().Set("Content-Type", obj.ContentType)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(obj.Data))
	case http.MethodDelete:
		s.mu.Lock()
		delete(s.objects, key)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "The made-up service does not answer this method.")
	}
}

// objectKey is the key a request names. Path-style addresses put the bucket
// first; virtual-hosted ones start with the key.
func objectKey(r *http.Request) string {
	path := r.URL.Path
	if rest, ok := strings.CutPrefix(path, "/"+bucket+"/"); ok {
		return rest
	}
	if path == "/"+bucket || path == "/"+bucket+"/" {
		return ""
	}
	return strings.TrimPrefix(path, "/")
}

type refusal struct {
	status        int
	code, message string
}

const mismatch = "The request signature we calculated does not match the signature you provided. Check your key and signing method."

// check recomputes a request's signature with the service's key and secret.
func check(r *http.Request, body []byte) *refusal {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
		return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
	}
	var credential, signed, signature string
	for _, part := range strings.Split(strings.TrimPrefix(auth, "AWS4-HMAC-SHA256 "), ",") {
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch name {
		case "Credential":
			credential = value
		case "SignedHeaders":
			signed = value
		case "Signature":
			signature = value
		}
	}
	scope := strings.Split(credential, "/")
	if len(scope) != 5 || scope[0] != AccessKey || scope[3] != "s3" || scope[4] != "aws4_request" {
		return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
	}
	date, region := scope[1], scope[2]
	stamp := r.Header.Get("X-Amz-Date")
	when, err := time.Parse("20060102T150405Z", stamp)
	if err != nil || when.Format("20060102") != date || region != Region {
		return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
	}
	payload := r.Header.Get("X-Amz-Content-Sha256")
	if payload == "" {
		return &refusal{http.StatusBadRequest, "InvalidRequest", "The request has no x-amz-content-sha256 header."}
	}
	names := strings.Split(signed, ";")
	for i, name := range names {
		names[i] = strings.ToLower(name)
	}
	slices.Sort(names)
	if !slices.Contains(names, "host") {
		return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
	}
	var headers strings.Builder
	for _, name := range names {
		value := ""
		if name == "host" {
			value = r.Host
		} else {
			values := r.Header.Values(name)
			if len(values) == 0 {
				return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
			}
			trimmed := make([]string, len(values))
			for i, v := range values {
				trimmed[i] = trimValue(v)
			}
			value = strings.Join(trimmed, ",")
		}
		headers.WriteString(name + ":" + value + "\n")
	}
	signed = strings.Join(names, ";")
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := r.Method + "\n" + path + "\n" + canonicalQuery(r.URL.Query()) + "\n" +
		headers.String() + "\n" + signed + "\n" + payload
	sum := sha256.Sum256([]byte(canonical))
	mac := hmac.New(sha256.New, signingKey(date))
	mac.Write([]byte("AWS4-HMAC-SHA256\n" + stamp + "\n" + date + "/" + Region + "/s3/aws4_request\n" + hex.EncodeToString(sum[:])))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
		return &refusal{http.StatusForbidden, "SignatureDoesNotMatch", mismatch}
	}
	bodySum := sha256.Sum256(body)
	if payload != hex.EncodeToString(bodySum[:]) {
		return &refusal{http.StatusBadRequest, "XAmzContentSHA256Mismatch", "The provided x-amz-content-sha256 header does not match what we calculated."}
	}
	return nil
}

func signingKey(date string) []byte {
	key := hmacSum([]byte("AWS4"+SecretKey), date)
	key = hmacSum(key, Region)
	key = hmacSum(key, "s3")
	return hmacSum(key, "aws4_request")
}

func hmacSum(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}

func trimValue(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func canonicalQuery(q url.Values) string {
	type pair struct{ name, value string }
	var pairs []pair
	for name, values := range q {
		for _, value := range values {
			pairs = append(pairs, pair{uriEncode(name, true), uriEncode(value, true)})
		}
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		if c := strings.Compare(a.name, b.name); c != 0 {
			return c
		}
		return strings.Compare(a.value, b.value)
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.name + "=" + p.value
	}
	return strings.Join(parts, "&")
}

const upperHex = "0123456789ABCDEF"

func uriEncode(text string, encodeSlash bool) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
			c == '-' || c == '.' || c == '_' || c == '~':
			out.WriteByte(c)
		case c == '/' && !encodeSlash:
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(upperHex[c>>4])
			out.WriteByte(upperHex[c&0x0f])
		}
	}
	return out.String()
}

type errorResponse struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_ = xml.NewEncoder(w).Encode(errorResponse{Code: code, Message: message})
}
