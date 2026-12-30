// Package s3 stores files in a bucket of a service that speaks the Amazon S3
// REST API. Every request is signed with AWS Signature Version 4.
package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config is the storage service, from the environment.
type Config struct {
	// URL is the bucket's address, in path style (https://host/bucket) or
	// virtual-hosted style (https://bucket.host).
	URL       string
	Region    string
	AccessKey string
	SecretKey string
}

// longest is how long a request that isn't a download may take, with its body.
const longest = 10 * time.Minute

// Client keeps files in one bucket.
type Client struct {
	creds                credentials
	scheme, host, prefix string
	http                 *http.Client
}

// Error is what the storage service answered when it refused a request.
type Error struct {
	// Status is the HTTP status code.
	Status int
	// Code and Message are what the service said, when it said anything.
	Code, Message string
}

func (e *Error) Error() string {
	text := fmt.Sprintf("Storage returned HTTP %d", e.Status)
	if e.Code != "" {
		text += " (" + e.Code + ")"
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

// New checks the settings. It returns nil if storage isn't set up.
func New(c Config) (*Client, error) {
	if c.URL == "" {
		if c != (Config{}) {
			return nil, errors.New("Set WHISPERWELL_S3_URL to the bucket's address, such as https://s3.example.com/bucket or https://bucket.s3.example.com.")
		}
		return nil, nil
	}
	if c.Region == "" || c.AccessKey == "" || c.SecretKey == "" {
		return nil, errors.New("Set WHISPERWELL_S3_REGION, WHISPERWELL_S3_ACCESS_KEY and WHISPERWELL_S3_SECRET_KEY with WHISPERWELL_S3_URL.")
	}
	bad := errors.New("WHISPERWELL_S3_URL must be an HTTPS address of the bucket, such as https://s3.example.com/bucket or https://bucket.s3.example.com.")
	u, err := url.Parse(strings.TrimSuffix(c.URL, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Host, "%") {
		return nil, bad
	}
	loopback := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(loopback && u.Scheme == "http") {
		return nil, bad
	}
	bucket := strings.Trim(u.Path, "/")
	if strings.Contains(bucket, "/") {
		return nil, bad
	}
	prefix := ""
	if bucket != "" {
		prefix = "/" + bucket
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = time.Minute
	h := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Client{
		creds:  credentials{accessKey: c.AccessKey, secretKey: c.SecretKey, region: c.Region},
		scheme: u.Scheme,
		host:   u.Host,
		prefix: prefix,
		http:   h,
	}, nil
}

func (c *Client) objectURL(key string) *url.URL {
	return &url.URL{
		Scheme:  c.scheme,
		Host:    c.host,
		Path:    c.prefix + "/" + key,
		RawPath: c.prefix + "/" + uriEncode(key, false),
	}
}

// request builds an unsigned request for an object.
func (c *Client) request(ctx context.Context, method, key string, body io.Reader, size int64) (*http.Request, error) {
	if key == "" {
		return nil, errors.New("The object key is empty.")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.objectURL(key).String(), body)
	if err != nil {
		return nil, fmt.Errorf("Could not build the storage request: %w", err)
	}
	req.ContentLength = size
	return req, nil
}

// Store puts an object in the bucket with its content type.
func (c *Client) Store(ctx context.Context, key, contentType string, size int64, r io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	if key == "" {
		return errors.New("The object key is empty.")
	}
	if size < 0 {
		return errors.New("The object's size is negative.")
	}
	var data []byte
	if r != nil {
		var err error
		data, err = io.ReadAll(io.LimitReader(r, size+1))
		if err != nil {
			return fmt.Errorf("Could not read the object: %w", err)
		}
		if int64(len(data)) != size {
			return fmt.Errorf("The object has %d bytes, not %d.", len(data), size)
		}
	} else if size != 0 {
		return fmt.Errorf("The object has 0 bytes, not %d.", size)
	}
	sum := sha256.Sum256(data)
	req, err := c.request(ctx, http.MethodPut, key, bytes.NewReader(data), size)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	sign(req, hex.EncodeToString(sum[:]), c.creds, time.Now())
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Could not reach the storage service: %w", err)
	}
	if !success(res.StatusCode) {
		return failure(res)
	}
	drain(res)
	return nil
}

// Read opens an object, or the range byteRange names, such as "bytes=0-9".
// The caller closes the reader.
func (c *Client) Read(ctx context.Context, key, byteRange string) (io.ReadCloser, error) {
	req, err := c.request(ctx, http.MethodGet, key, nil, 0)
	if err != nil {
		return nil, err
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	sign(req, emptyHash, c.creds, time.Now())
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Could not reach the storage service: %w", err)
	}
	switch {
	// From the start, a whole object is as good, because the caller knows how much it wants.
	case res.StatusCode == http.StatusOK && byteRange != "" && !strings.HasPrefix(byteRange, "bytes=0-"):
		res.Body.Close()
		return nil, errors.New("The storage service ignored the range and sent the whole object.")
	case res.StatusCode == http.StatusOK, res.StatusCode == http.StatusPartialContent:
		return res.Body, nil
	default:
		return nil, failure(res)
	}
}

// Delete removes an object. Removing one that isn't there is not an error.
func (c *Client) Delete(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	req, err := c.request(ctx, http.MethodDelete, key, nil, 0)
	if err != nil {
		return err
	}
	sign(req, emptyHash, c.creds, time.Now())
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Could not reach the storage service: %w", err)
	}
	if !success(res.StatusCode) {
		return failure(res)
	}
	drain(res)
	return nil
}

// Exists says whether an object is in the bucket.
func (c *Client) Exists(ctx context.Context, key string) (bool, error) {
	_, found, err := c.Size(ctx, key)
	return found, err
}

// Size says how many bytes an object has. found is false if it isn't there.
func (c *Client) Size(ctx context.Context, key string) (size int64, found bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	req, err := c.request(ctx, http.MethodHead, key, nil, 0)
	if err != nil {
		return 0, false, err
	}
	sign(req, emptyHash, c.creds, time.Now())
	res, err := c.http.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("Could not reach the storage service: %w", err)
	}
	switch res.StatusCode {
	case http.StatusOK:
		res.Body.Close()
		size, err = strconv.ParseInt(res.Header.Get("Content-Length"), 10, 64)
		if err != nil {
			return 0, false, errors.New("The storage service gave no length for the object.")
		}
		return size, true, nil
	case http.StatusNotFound:
		res.Body.Close()
		return 0, false, nil
	default:
		return 0, false, failure(res)
	}
}

func success(code int) bool {
	return code >= 200 && code < 300
}

func drain(res *http.Response) {
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
}

// failure reads the service's error and closes the body.
func failure(res *http.Response) error {
	defer res.Body.Close()
	e := &Error{Status: res.StatusCode}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err == nil && len(body) > 0 {
		var answer struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		}
		if xml.Unmarshal(body, &answer) == nil {
			e.Code, e.Message = answer.Code, answer.Message
		}
	}
	if e.Code == "" {
		e.Code = res.Header.Get("X-Amz-Error-Code")
	}
	if e.Message == "" {
		e.Message = res.Header.Get("X-Amz-Error-Message")
	}
	if e.Code == "" && e.Message == "" && res.StatusCode >= 300 && res.StatusCode < 400 {
		e.Message = "The storage service redirected the request."
	}
	return e
}
