package parity

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Queue is where a person's events arrive.
type Queue struct {
	run    *Run
	owner  string
	id     string
	last   string
	helper *Queue
}

// Queue starts to collect events of these types for a person, and always
// messages, because the marks of Settle are messages. So
// a case about leaving messages out has to register by itself, with Send.
func (r *Run) Queue(owner string, types ...string) *Queue {
	if !slices.Contains(types, "message") {
		types = append(types, "message")
	}
	q := r.register(owner, types, true)
	// Reading a queue can change it: Zulip joins some events until they are
	// read. So a second one shows when the first has everything.
	q.helper = r.register(owner, []string{"message"}, false)
	r.queues = append(r.queues, q)
	return q
}

func (r *Run) register(owner string, types []string, save bool) *Queue {
	list, err := json.Marshal(types)
	if err != nil {
		r.fail("%w", err)
	}
	request := Request{Who: Key(owner), Method: "POST", Path: "/api/v1/register", Waits: "register-queue",
		Values: Values{"event_types": string(list), "fetch_event_types": "[]"}}
	var answer Answer
	if save {
		answer = r.Send(request)
	} else {
		_, answer = r.ask(request)
	}
	id, _ := lookup(answer.body, "queue_id")
	last, ok := lookup(answer.body, "last_event_id")
	if !ok {
		r.fail("%s got no queue: %v", owner, answer.body)
	}
	return &Queue{run: r, owner: owner, id: fmt.Sprint(id), last: fmt.Sprint(last)}
}

func (q *Queue) request() Request {
	return Request{Who: Key(q.owner), Method: "GET", Path: "/api/v1/events", Waits: "get-events",
		Values: Values{"queue_id": q.id, "last_event_id": q.last, "dont_block": "true"}}
}

// settleFor is how long a mark may take. Only a test changes it.
var settleFor = 30 * time.Second

// Settle waits until everything that happened so far has reached every queue.
// Then Read gives it. Ada sends everyone a message, and it has arrived when
// their second queue has it.
func (r *Run) Settle() {
	r.marks++
	mark := fmt.Sprintf("mark %d", r.marks)
	to := []int64{}
	for _, q := range r.queues {
		to = append(to, r.account(q.owner).ID)
	}
	list, err := json.Marshal(to)
	if err != nil {
		r.fail("%w", err)
	}
	if step, answer := r.ask(Request{Who: Key("Ada"), Method: "POST", Path: "/api/v1/messages", Waits: "send-message",
		Values: Values{"type": "direct", "to": string(list), "content": mark}}); step.Status != 200 {
		r.fail("the mark wasn't sent: %d %v", step.Status, answer.body)
	}
	r.until = time.Now().Add(settleFor)
	for _, q := range r.queues {
		for arrived := false; !arrived; {
			_, answer := r.ask(q.helper.request())
			for _, event := range q.helper.take(answer) {
				arrived = arrived || isMark(event, mark)
			}
			if arrived {
				break
			}
			if time.Now().After(r.until) {
				r.fail("%s didn't get %q in %s", q.owner, mark, settleFor)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// Read gives what has arrived since the last time. Settle comes before it.
func (q *Queue) Read() Answer {
	var step Step
	var answer Answer
	mark := fmt.Sprintf("mark %d", q.run.marks)
	// The second queue has the mark, but this one may be later. Asking again after
	// the same event gives everything again.
	for from := q.last; ; time.Sleep(50 * time.Millisecond) {
		q.last = from
		step, answer = q.run.ask(q.request())
		if slices.ContainsFunc(q.take(answer), func(event any) bool { return isMark(event, mark) }) {
			break
		}
		if time.Now().After(q.run.until) {
			q.run.fail("the queue of %s didn't get %q in %s", q.owner, mark, settleFor)
		}
	}
	list, _ := lookup(answer.body, "events")
	events, _ := list.([]any)
	kept := []any{}
	for _, event := range events {
		object, _ := event.(map[string]any)
		marked := false
		for n := range q.run.marks {
			marked = marked || isMark(event, fmt.Sprintf("mark %d", n+1))
		}
		if !marked && object["type"] != "heartbeat" {
			kept = append(kept, event)
		}
	}
	if body, ok := answer.body.(map[string]any); ok && body["events"] != nil {
		body["events"] = kept
	}
	step.Values = Values{"dont_block": "true"} // the others are different each time
	q.run.steps = append(q.run.steps, step)
	return answer
}

// take returns the events, and moves on to the ones after them.
func (q *Queue) take(answer Answer) []any {
	list, ok := lookup(answer.body, "events")
	events, isList := list.([]any)
	if !ok || !isList {
		q.run.fail("%s got no events: %v", q.owner, answer.body)
	}
	if len(events) > 0 {
		last, _ := lookup(events[len(events)-1], "id")
		q.last = fmt.Sprint(last)
	}
	return events
}

func isMark(event any, mark string) bool {
	content, _ := lookup(event, "message.content")
	return content == mark || content == "<p>"+mark+"</p>"
}
