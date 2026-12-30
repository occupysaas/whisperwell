package server

import (
	"io"
	"net/http"
	"time"
)

// grace is how long a request's body may take, besides a second for each
// kilobyte that has arrived.
const grace = 30 * time.Second

// answer is how long working on a request and sending the answer may take.
const answer = 5 * time.Minute

// inTime ends requests that come in or are taken off too slowly. Otherwise a few
// computers could keep every connection busy with almost no data. Live
// notifications and files set their own limit for sending.
func inTime(next http.Handler, grace time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn := http.NewResponseController(w)
		_ = conn.SetWriteDeadline(time.Now().Add(answer))
		if r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		// An upload may be large. Each read may take a minute, and a read that
		// arrives resets that, so a slow but moving upload continues.
		if r.Method == http.MethodPost && (r.URL.Path == "/json/user_uploads" || r.URL.Path == "/api/v1/user_uploads") {
			r.Body = &uploadBody{ReadCloser: r.Body, conn: conn}
			next.ServeHTTP(w, r)
			return
		}
		body := &slowBody{ReadCloser: r.Body, conn: conn, until: time.Now().Add(grace)}
		r.Body = body
		next.ServeHTTP(w, r)
		if !body.ended {
			// The server reads some of the rest, to use the connection again.
			_ = conn.SetReadDeadline(time.Now().Add(min(grace, 5*time.Second)))
		}
	})
}

type slowBody struct {
	io.ReadCloser
	conn  *http.ResponseController
	until time.Time
	bytes time.Duration
	ended bool
}

type uploadBody struct {
	io.ReadCloser
	conn *http.ResponseController
}

func (b *uploadBody) Read(p []byte) (int, error) {
	now := time.Now()
	_ = b.conn.SetReadDeadline(now.Add(time.Minute))
	_ = b.conn.SetWriteDeadline(now.Add(time.Minute + answer))
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		_ = b.conn.SetReadDeadline(time.Time{})
		_ = b.conn.SetWriteDeadline(time.Now().Add(answer))
	}
	return n, err
}

func (b *slowBody) Read(p []byte) (int, error) {
	until := b.until.Add(b.bytes * time.Second / 1024)
	_ = b.conn.SetReadDeadline(until)
	_ = b.conn.SetWriteDeadline(until.Add(answer))
	n, err := b.ReadCloser.Read(p)
	b.bytes += time.Duration(n)
	if err == io.EOF {
		// From here the server waits on the connection to see whether the sender goes.
		b.ended = true
		_ = b.conn.SetReadDeadline(time.Time{})
		_ = b.conn.SetWriteDeadline(time.Now().Add(answer))
	}
	return n, err
}
