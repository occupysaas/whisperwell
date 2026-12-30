package parity

import (
	"encoding/json"
	"fmt"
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

// Queue starts to collect events of these types for a person.
func (r *Run) Queue(owner string, types ...string) *Queue {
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
		_, answer = r.send(request)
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
	if step, answer := r.send(Request{Who: Key("Ada"), Method: "POST", Path: "/api/v1/messages",
		Values: Values{"type": "direct", "to": string(list), "content": mark}}); step.Status != 200 {
		r.fail("the mark wasn't sent: %d %v", step.Status, answer.body)
	}
	until := time.Now().Add(settleFor)
	for _, q := range r.queues {
		for arrived := false; !arrived; {
			_, answer := r.send(q.helper.request())
			for _, event := range q.helper.take(answer) {
				arrived = arrived || isMark(event, mark)
			}
			if arrived {
				break
			}
			if time.Now().After(until) {
				r.fail("%s didn't get %q in %s", q.owner, mark, settleFor)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// Read gives what has arrived since the last time. Settle comes before it.
func (q *Queue) Read() Answer {
	answer := q.run.Send(q.request())
	events := q.take(answer)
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
	step := &q.run.steps[len(q.run.steps)-1]
	step.Values = Values{"dont_block": "true"} // the others are different each time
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
