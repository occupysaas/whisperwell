package s3

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
	"time"
)

var example = credentials{
	accessKey: "AKIAIO...MPLE",
	secretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	region:    "us-east-1",
}

var exampleTime = time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

// TestSignGetObject checks the worked example from AWS's documentation of
// Signature Version 4 for a GET Object with a range.
func TestSignGetObject(t *testing.T) {
	t.Parallel()
	req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-9")
	sign(req, emptyHash, example, exampleTime)
	canonical, _ := canonicalRequest(req, emptyHash)
	sum := sha256.Sum256([]byte(canonical))
	if got := hex.EncodeToString(sum[:]); got != "7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972" {
		t.Errorf("canonical request hash = %s", got)
	}
	const authorization = "AWS4-HMAC-SHA256 Credential=AKIAIO...MPLE/20130524/us-east-1/s3/aws4_request,SignedHeaders=host;range;x-amz-content-sha256;x-amz-date,Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != authorization {
		t.Errorf("Authorization = %q, want %q", got, authorization)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "20130524T000000Z" {
		t.Errorf("x-amz-date = %q", got)
	}
	if got := req.Header.Get("X-Amz-Content-Sha256"); got != emptyHash {
		t.Errorf("x-amz-content-sha256 = %q", got)
	}
}

// TestSignPutObject checks the worked example from AWS's documentation of
// Signature Version 4 for a PUT Object.
func TestSignPutObject(t *testing.T) {
	t.Parallel()
	body := []byte("Welcome to Amazon S3.")
	req, err := http.NewRequest(http.MethodPut, "https://examplebucket.s3.amazonaws.com/test%24file.text", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
	req.Header.Set("X-Amz-Storage-Class", "REDUCED_REDUNDANCY")
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	if payload != "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072" {
		t.Fatalf("payload hash = %s", payload)
	}
	sign(req, payload, example, exampleTime)
	canonical, _ := canonicalRequest(req, payload)
	hash := sha256.Sum256([]byte(canonical))
	if got := hex.EncodeToString(hash[:]); got != "9e0e90d9c76de8fa5b200d8c849cd5b8dc7a3be3951ddb7f6a76b4158342019d" {
		t.Errorf("canonical request hash = %s", got)
	}
	const authorization = "AWS4-HMAC-SHA256 Credential=AKIAIO...MPLE/20130524/us-east-1/s3/aws4_request,SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class,Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"
	if got := req.Header.Get("Authorization"); got != authorization {
		t.Errorf("Authorization = %q, want %q", got, authorization)
	}
}

func TestURIEncode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text        string
		encodeSlash bool
		want        string
	}{
		{"test$file.text", false, "test%24file.text"},
		{"two words", false, "two%20words"},
		{"café/два.txt", false, "caf%C3%A9/%D0%B4%D0%B2%D0%B0.txt"},
		{"a+b=c", false, "a%2Bb%3Dc"},
		{"a/b", true, "a%2Fb"},
		{"a-._~Z9", false, "a-._~Z9"},
	} {
		if got := uriEncode(c.text, c.encodeSlash); got != c.want {
			t.Errorf("uriEncode(%q, %v) = %q, want %q", c.text, c.encodeSlash, got, c.want)
		}
	}
}
