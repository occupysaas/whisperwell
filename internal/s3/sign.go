package s3

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// emptyHash is the hex SHA-256 of an empty body.
const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// credentials sign every request to the bucket.
type credentials struct {
	accessKey, secretKey, region string
}

// ignored are the headers that don't go into the signature. The host is
// added on its own, and the others change on the way or don't matter.
var ignored = map[string]bool{
	"authorization":     true,
	"connection":        true,
	"content-length":    true,
	"host":              true,
	"transfer-encoding": true,
	"user-agent":        true,
	"accept-encoding":   true,
}

// sign adds the date, the body's hash and the signature to a request.
// payload is the hex SHA-256 of the body, or emptyHash when there is none.
func sign(req *http.Request, payload string, c credentials, now time.Time) {
	when := now.UTC()
	date := when.Format("20060102")
	stamp := when.Format("20060102T150405Z")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payload)
	canonical, signed := canonicalRequest(req, payload)
	sum := sha256.Sum256([]byte(canonical))
	scope := date + "/" + c.region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	mac := hmac.New(sha256.New, signingKey(c.secretKey, date, c.region))
	mac.Write([]byte(toSign))
	signature := hex.EncodeToString(mac.Sum(nil))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.accessKey+"/"+scope+
		",SignedHeaders="+signed+",Signature="+signature)
}

// canonicalRequest returns the canonical request and the signed header names.
func canonicalRequest(req *http.Request, payload string) (canonical, signed string) {
	path := req.URL.Path
	if path == "" {
		path = "/"
	}
	names, values := signedHeaders(req)
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name)
		headers.WriteByte(':')
		headers.WriteString(values[name])
		headers.WriteByte('\n')
	}
	signed = strings.Join(names, ";")
	canonical = req.Method + "\n" + uriEncode(path, false) + "\n" + canonicalQuery(req.URL.Query()) +
		"\n" + headers.String() + "\n" + signed + "\n" + payload
	return canonical, signed
}

// signedHeaders returns the lower-case names of the headers to sign, sorted,
// and their canonical values. The host is always one of them.
func signedHeaders(req *http.Request) ([]string, map[string]string) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	values := map[string]string{"host": host}
	names := []string{"host"}
	for name, list := range req.Header {
		lower := strings.ToLower(name)
		if ignored[lower] {
			continue
		}
		trimmed := make([]string, len(list))
		for i, value := range list {
			trimmed[i] = trimSpace(value)
		}
		values[lower] = strings.Join(trimmed, ",")
		names = append(names, lower)
	}
	slices.Sort(names)
	return names, values
}

func trimSpace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// canonicalQuery encodes the query's names and values and sorts them, as
// Signature Version 4 requires.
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

// signingKey derives the key that signs requests for one day, region and
// service.
func signingKey(secret, date, region string) []byte {
	key := hmacSum([]byte("AWS4"+secret), date)
	key = hmacSum(key, region)
	key = hmacSum(key, "s3")
	return hmacSum(key, "aws4_request")
}

func hmacSum(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}

const upperHex = "0123456789ABCDEF"

// uriEncode encodes text the way Signature Version 4 asks: every byte
// except A-Z, a-z, 0-9, '-', '.', '_' and '~' becomes %XX with upper-case
// hex digits. A slash stays as it is unless encodeSlash is set.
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
