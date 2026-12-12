package hackathons

import (
	"context"
	"errors"
	"testing"

	"dashboard/internal/shared"
)

type threadCall struct {
	id, text string
	close    bool
	lock     bool
}

func TestThreadEventsCloseThreads(t *testing.T) {
	var calls []threadCall
	failClose := true
	h := &harnessPuller{
		thread: func(_ context.Context, id, text string, _ []shared.ContestControl, _ bool) error {
			calls = append(calls, threadCall{id: id, text: text})
			return nil
		},
		closeThread: func(_ context.Context, id, text string, lock bool) error {
			calls = append(calls, threadCall{id: id, text: text, close: true, lock: lock})
			if failClose {
				return errors.New("discord POST: unreachable")
			}
			return nil
		},
	}
	snap := func(states ...string) *HarnessSnapshot {
		s := &HarnessSnapshot{}
		for i, st := range states {
			s.Entries = append(s.Entries, HarnessEntry{ID: []string{"a", "b", "c", "d"}[i], Title: "T", State: st})
		}
		return s
	}
	prev := snap("running", "running", "skipped", "gate_pass")
	h.threadEvents(context.Background(), nil, prev, nil) // baseline
	calls = nil

	// a and b end; c stays skipped (no change); d is rejected.
	next := snap("skipped", "submitted", "skipped", "rejected")
	h.threadEvents(context.Background(), prev, next, nil)
	want := map[string]threadCall{
		"a": {id: "a", text: "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: skipped)", close: true, lock: true},
		"b": {id: "b", text: "제출을 마쳐서 스레드를 보관해요 (상태: submitted)", close: true, lock: false},
		"d": {id: "d", text: "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: rejected)", close: true, lock: true},
	}
	check := func() {
		t.Helper()
		if len(calls) != len(want) {
			t.Fatalf("calls %+v", calls)
		}
		for _, c := range calls {
			if c != want[c.id] {
				t.Fatalf("call %+v, want %+v", c, want[c.id])
			}
		}
		calls = nil
	}
	check()

	// A failed close is retried with the next pull, and only once it worked does it stop.
	failClose = false
	h.threadEvents(context.Background(), next, next, nil)
	check()
	h.threadEvents(context.Background(), next, next, nil)
	if len(calls) != 0 {
		t.Fatalf("closed again: %+v", calls)
	}

	// A re-gated contest gets a normal alert again (its new thread is the bot's to open).
	regated := snap("gate_pass", "submitted", "skipped", "rejected")
	h.threadEvents(context.Background(), next, regated, nil)
	if len(calls) != 1 || calls[0].close || calls[0].id != "a" {
		t.Fatalf("re-gate calls %+v", calls)
	}
}
