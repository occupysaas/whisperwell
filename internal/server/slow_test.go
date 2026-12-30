package server

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSlowBody(t *testing.T) {
	t.Parallel()
	read := make(chan error, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		read <- err
		w.WriteHeader(http.StatusNoContent)
	})
	send := func(grace time.Duration, text string) net.Conn {
		t.Helper()
		srv := httptest.NewServer(inTime(handler, grace))
		t.Cleanup(srv.Close)
		conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := io.WriteString(conn, text); err != nil {
			t.Fatal(err)
		}
		return conn
	}

	// Half of a body, and then nothing. The connection ends without the sender.
	conn := send(time.Millisecond, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nhalf")
	if err := <-read; err == nil {
		t.Error("half of a body was read as a whole one")
	}
	_, _ = io.Copy(io.Discard, conn)

	// The same connection takes another request after a whole one.
	const whole = "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\n\r\nbody"
	conn = send(time.Hour, whole)
	answers := bufio.NewReader(conn)
	for range 2 {
		if err := <-read; err != nil {
			t.Error(err)
		}
		res, err := http.ReadResponse(answers, nil)
		if err != nil || res.StatusCode != http.StatusNoContent {
			t.Fatalf("got %v %v", res, err)
		}
		if _, err := io.WriteString(conn, whole); err != nil {
			t.Fatal(err)
		}
	}
	<-read
}
