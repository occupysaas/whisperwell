package zulipapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/api"
)

// try sends a request for an operation to h, as someone who may do it.
func try(t *testing.T, id string, r *http.Request, h Handler) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	all := operations()
	for i := range all {
		if all[i].ID != id {
			continue
		}
		c := &Call{Request: r, Writer: w, operation: &all[i]}
		err := c.parse()
		var answer any
		if err == nil {
			answer, err = h(c)
		}
		if err == nil {
			err = c.succeed(answer)
		}
		if err != nil {
			WriteError(w, r, err)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%v in %s", err, w.Body)
		}
		return w.Code, body
	}
	t.Fatalf("no operation %s", id)
	return 0, nil
}

func form(method, path string, values url.Values) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestReadFilter(t *testing.T) {
	const narrow = `[{"operator":"channel","operand":"Café & co; + 100%"},{"negated":true,"operator":"sender","operand":7}]`
	q := url.Values{"anchor": {"newest"}, "num_before": {"20"}, "num_after": {"0"}, "narrow": {narrow}, "apply_markdown": {"false"}, "client": {"test"}, "zeta": {"1"}, "alpha": {"1"}}
	var got api.GetMessagesParams
	var raw struct{ Narrow json.RawMessage }
	status, body := try(t, "get-messages", httptest.NewRequest("GET", "/api/v1/messages?"+q.Encode(), nil), func(c *Call) (any, error) {
		if err := c.Read(&raw); err != nil {
			return nil, err
		}
		return map[string]any{"messages": []int{}}, c.Read(&got)
	})
	if status != 200 || body["result"] != "success" || body["msg"] != "" {
		t.Fatalf("%d %v", status, body)
	}
	if string(raw.Narrow) != narrow {
		t.Errorf("narrow = %s", raw.Narrow)
	}
	if got.Anchor == nil || *got.Anchor != "newest" || got.NumBefore == nil || *got.NumBefore != 20 || got.ApplyMarkdown == nil || *got.ApplyMarkdown {
		t.Errorf("got %+v", got)
	}
	ignored, _ := json.Marshal(body["ignored_parameters_unsupported"])
	if string(ignored) != `["alpha","zeta"]` {
		t.Errorf("ignored %s", ignored)
	}
}

func TestReadRecipients(t *testing.T) {
	for _, test := range []struct{ sent, want string }{
		{"[9,10]", "[9,10]"}, {`["mei@example.com"]`, `["mei@example.com"]`}, {"7", "7"},
		// Programs send the name of a channel with and without quotes.
		{`"Garden"`, `"Garden"`}, {"Garden; tools", `"Garden; tools"`}, {`"7"`, `"7"`},
	} {
		var got api.SendMessageFormdataRequestBody
		values := url.Values{"type": {"direct"}, "to": {test.sent}, "content": {"123"}, "read_by_sender": {"true"}}
		status, body := try(t, "send-message", form("POST", "/api/v1/messages?content=no", values), func(c *Call) (any, error) {
			return nil, c.Read(&got)
		})
		to, _ := got.To.MarshalJSON()
		if status != 200 || string(to) != test.want || got.Content != "123" || !*got.ReadBySender {
			t.Errorf("%s: %d %v %s %+v", test.sent, status, body, to, got)
		}
	}
}

// The web app's sender is tested with the same file.
func TestSharedRequests(t *testing.T) {
	data, err := os.ReadFile("testdata/requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []struct {
		ID, Method, Sent string
		Values           map[string]any
	}
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	for _, test := range all {
		r := httptest.NewRequest("GET", "/?"+test.Sent, nil)
		if test.Method != "GET" {
			r = httptest.NewRequest(test.Method, "/", strings.NewReader(test.Sent))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		}
		got := map[string]any{}
		status, body := try(t, test.ID, r, func(c *Call) (any, error) { return nil, c.Read(&got) })
		if status != 200 || !reflect.DeepEqual(got, test.Values) {
			t.Errorf("%s: %d %v, got %v, want %v", test.ID, status, body, got, test.Values)
		}
	}
}

func TestReadBodyOfDelete(t *testing.T) {
	var got struct {
		QueueID string `json:"queue_id"`
	}
	status, body := try(t, "delete-queue", form("DELETE", "/api/v1/events", url.Values{"queue_id": {"1:2"}}), func(c *Call) (any, error) {
		return nil, c.Read(&got)
	})
	if status != 200 || got.QueueID != "1:2" {
		t.Errorf("%d %v %+v", status, body, got)
	}
}

func TestWrongValues(t *testing.T) {
	for _, test := range []struct{ query, code, msg string }{
		{"num_before=x&num_after=1", "BAD_REQUEST", "num_before is not valid JSON"},
		{"num_before=true&num_after=1", "BAD_REQUEST", "num_before is not an integer"},
		{"num_before=1.0&num_after=1", "BAD_REQUEST", "num_before is not an integer"},
		{"num_before=99999999999999999999&num_after=1", "BAD_REQUEST", "num_before is too large"},
		{"num_before=1&num_after=1&apply_markdown=yes", "BAD_REQUEST", "apply_markdown is not valid JSON"},
		{"num_before=1&num_after=1&narrow={}", "BAD_REQUEST", "narrow is not a list"},
		{"num_before=1&num_after=1&message_ids=[%22a%22]", "BAD_REQUEST", "Invalid message_ids"},
		{"num_before=%zz", "BAD_REQUEST", "Malformed payload"},
		{"num_before=%ff", "BAD_REQUEST", "Malformed payload"},
	} {
		r := httptest.NewRequest("GET", "/api/v1/messages", nil)
		r.URL.RawQuery = test.query
		status, body := try(t, "get-messages", r, func(c *Call) (any, error) {
			var got api.GetMessagesParams
			return nil, c.Read(&got)
		})
		msg, _ := body["msg"].(string)
		if status != 400 || body["result"] != "error" || body["code"] != test.code || !strings.HasPrefix(msg, test.msg) {
			t.Errorf("%s: %d %v", test.query, status, body)
		}
	}
}

func TestMissingValue(t *testing.T) {
	status, body := try(t, "send-message", form("POST", "/api/v1/messages", url.Values{"type": {"direct"}, "to": {"[9]"}}), func(c *Call) (any, error) {
		var got api.SendMessageFormdataRequestBody
		return nil, c.Read(&got)
	})
	if status != 400 || body["code"] != "REQUEST_VARIABLE_MISSING" || body["var_name"] != "content" || body["msg"] != "Missing 'content' argument" {
		t.Errorf("%d %v", status, body)
	}
}

func TestReadFile(t *testing.T) {
	data := bytes.Repeat([]byte("\x00\xffWhisper\r\n--"), 200_000) // more than is kept in memory
	var sent bytes.Buffer
	w := multipart.NewWriter(&sent)
	part, err := w.CreateFormFile("any name", "Grüße 1.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = w.Close()
	r := httptest.NewRequest("POST", "/api/v1/user_uploads", &sent)
	r.Header.Set("Content-Type", w.FormDataContentType())
	status, body := try(t, "upload-file", r, func(c *Call) (any, error) {
		defer c.close()
		err := c.ReadFile(func(name, declared string, body io.Reader) error {
			if name != "Grüße 1.png" || !strings.HasPrefix(declared, "application/octet-stream") {
				t.Fatalf("file %q %q", name, declared)
			}
			got, err := io.ReadAll(body)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("the file arrived with %d of %d bytes: %v", len(got), len(data), err)
			}
			return nil
		})
		return nil, err
	})
	if status != 200 {
		t.Errorf("%d %v", status, body)
	}
}

func TestTooLarge(t *testing.T) {
	r := form("POST", "/api/v1/messages", url.Values{"content": {strings.Repeat("a", maxForm)}})
	status, body := try(t, "send-message", r, func(*Call) (any, error) { return nil, nil })
	if status != http.StatusRequestEntityTooLarge || body["code"] != "BAD_REQUEST" {
		t.Errorf("%d %v", status, body)
	}
}

// Each operation's own address leads to it, also with the most general values.
func TestAddresses(t *testing.T) {
	a := New(nil)
	values := map[string]string{"email": "mei@example.com", "user_id_or_email": "mei@example.com", "emoji_name": "tada", "domain": "example.com",
		"fragment": "narrow/is/dm", "filename": "4e/m2/zulip notes.txt"}
	for _, o := range a.operations {
		want := map[string]string{}
		for i := range o.segments {
			if name, ok := o.value(i); ok {
				want[name] = "12"
				if !slices.Contains(o.Numbers, name) {
					if want[name], ok = values[name]; !ok {
						t.Fatalf("%s: what does %s look like?", o.Path, name)
					}
				}
			}
		}
		path := o.Path[1:]
		for name, value := range want {
			path = strings.ReplaceAll(path, "{"+name+"}", value)
		}
		found, got, _ := a.find(o.Method, strings.Split(path, "/"), false)
		if found == nil || found.Path != o.Path || found.Method != o.Method || !maps.Equal(got, want) {
			t.Errorf("%s %s leads to %+v with %v", o.Method, path, found, got)
		}
	}
	for _, path := range []string{"messages/x", "messages/", "users/me/", "user_uploads/1/", "user_uploads/x/a", "users//presence"} {
		if found, _, methods := a.find("GET", strings.Split(path, "/"), false); found != nil || len(methods) > 0 {
			t.Errorf("%s leads to %+v", path, found)
		}
	}
	// PATCH /users/{email} isn't for a person called me.
	if found, _, methods := a.find("PATCH", []string{"users", "me"}, false); found != nil || !slices.Equal(methods, []string{"DELETE", "GET", "HEAD"}) {
		t.Errorf("PATCH /users/me leads to %+v, %v", found, methods)
	}
}

// The design's table, by hand, because every other test reads the list.
func TestWhoMayCall(t *testing.T) {
	special := map[string]string{"get-server-settings": "anyone false", "fetch-api-key": "anyone true", "regenerate-api-key": "key false"}
	seen := 0
	for _, o := range operations() {
		if o.LeftOut {
			continue
		}
		seen++
		want, ok := special[o.ID]
		if !ok {
			want = "both false"
		}
		if got := fmt.Sprint(o.Who, " ", o.Browser); got != want {
			t.Errorf("%s: %s, want %s", o.ID, got, want)
		}
	}
	if seen != 120 {
		t.Errorf("%d operations, want 120", seen)
	}
}

func TestAllowedValues(t *testing.T) {
	status, body := try(t, "send-message", form("POST", "/api/v1/messages", url.Values{"type": {"letter"}, "to": {"[9]"}, "content": {"a"}}), func(c *Call) (any, error) {
		var got api.SendMessageFormdataRequestBody
		return nil, c.Read(&got)
	})
	if status != 400 || body["msg"] != "Invalid type" {
		t.Errorf("%d %v", status, body)
	}
}
