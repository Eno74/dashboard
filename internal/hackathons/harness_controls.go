package hackathons

import (
	"context"
	"dashboard/internal/shared"
	"log"
	"reflect"
)

func (s *Server) CommandsEnabled() bool { return s.commands != nil && s.harness != nil }

// controls are the owner's buttons for e. approve_submit sends the export's request_token as
// expected_request; the harness changes that token whenever the readiness record changes, and that
// record holds the final files' sha256, so an approval is bound to exactly the files listed. The
// button is offered only when finalsShown (every listed final file went to the owner, see
// finalsReady) or when e lists none.
func controls(e HarnessEntry, attention []HarnessAttention, finalsShown bool) []shared.ContestControl {
	out := []shared.ContestControl{{Action: "answer", Label: "답하기"}}
	switch e.State {
	case "running":
		out = append(out, shared.ContestControl{Action: "stop", Label: "중지"})
	case "plan_review":
		out = append(out, shared.ContestControl{Action: "approve_plan", Label: "계획 승인"})
	case "awaiting_approval":
		if e.ApprovalEligible && e.RequestToken != "" && !e.SubmitApproved && (len(e.FinalFiles) == 0 || finalsShown) {
			out = append(out, shared.ContestControl{Action: "approve_submit", Label: "제출 승인", Expected: e.RequestToken})
		}
	case "gate_pass", "routed":
		out = append(out, shared.ContestControl{Action: "launch", Label: "시작"})
	}
	switch e.State {
	case "hold", "discovered", "gate_pass", "routed":
		out = append(out, shared.ContestControl{Action: "skip", Label: "건너뛰기"})
	}
	for _, a := range attention {
		codes := a.blockers()
		if a.Next != nil {
			codes = append(codes, *a.Next)
		}
		for _, code := range codes {
			switch code {
			case "choose_concept", "select_concept", "user_concept_selection", "needs_concept_choice":
				for i, label := range []string{"콘셉트 1", "콘셉트 2", "콘셉트 3"} {
					out = append(out, shared.ContestControl{Action: "choose_concept", Label: label, Concept: i + 1})
				}
				return out
			}
		}
	}
	return out
}

func groupedAttention(s *HarnessSnapshot) map[string][]HarnessAttention {
	out := map[string][]HarnessAttention{}
	for _, a := range s.Attention {
		out[a.ID] = append(out[a.ID], a)
	}
	return out
}

type threadAlert func(context.Context, string, string, []shared.ContestControl, bool) error

// threadClose posts text in a contest's thread and archives it, locked when lock is set.
type threadClose func(ctx context.Context, id, text string, lock bool) error

// SendThreadAlerts gives each contest's thread its state changes through send, and closes the
// thread through closeThread when the contest ends (closingStates).
func (s *Server) SendThreadAlerts(send threadAlert, closeThread threadClose) {
	if s.CommandsEnabled() {
		s.harness.thread, s.harness.closeThread = send, closeThread
	}
}

// closingStates are the states that end a contest's thread: true locks it (the contest will not
// be done), false only archives it (submitted).
var closingStates = map[string]bool{"skipped": true, "rejected": true, "duplicate": true, "closed": true, "submitted": false}

// closeThreadText is the thread's last line when the contest moves to state.
func closeThreadText(state string) string {
	if closingStates[state] {
		return "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: " + state + ")"
	}
	return "제출을 마쳐서 스레드를 보관해요 (상태: " + state + ")"
}

type pendingThread struct {
	text     string
	controls []shared.ContestControl
	create   bool
	closing  string // a closingStates state: close the thread instead of posting
}

// threadEvents sends each contest's thread its changes. finalsShown reports whether an entry's
// final files all went to the owner (nil: none did), which gates its approval button. While new
// work is frozen a contest that was only judged (passed, or on hold with questions) gets no thread
// of its own: nothing can be started there, and the owner wants the weekly message alone. Its
// thread is not made up for when the freeze ends; only a later change of the contest opens one.
func (h *harnessPuller) threadEvents(ctx context.Context, prev, next *HarnessSnapshot, finalsShown func(HarnessEntry) bool) {
	baseline := prev == nil
	if baseline {
		prev = &HarnessSnapshot{}
	}
	firstPull := h.pendingThreads == nil
	if firstPull {
		h.pendingThreads = map[string]pendingThread{}
	}
	old := map[string]HarnessEntry{}
	for _, e := range prev.Entries {
		old[e.ID] = e
	}
	before, after := groupedAttention(prev), groupedAttention(next)
	frozen := next.NewWorkFrozen != nil && *next.NewWorkFrozen
	entries := append([]HarnessEntry(nil), next.Entries...)
	ids := map[string]bool{}
	for _, e := range entries {
		ids[e.ID] = true
	}
	for id := range after {
		if !ids[id] {
			entries = append(entries, HarnessEntry{ID: id})
		}
	}
	for _, e := range entries {
		p := old[e.ID]
		if baseline && e.State != "running" {
			continue
		}
		if !(firstPull && e.State == "running") && p.State == e.State && p.RequestToken == e.RequestToken && p.ApprovalEligible == e.ApprovalEligible && p.SubmitApproved == e.SubmitApproved && reflect.DeepEqual(p.Questions, e.Questions) && reflect.DeepEqual(before[e.ID], after[e.ID]) {
			continue
		}
		if _, ok := closingStates[e.State]; ok && p.State != e.State && !baseline {
			h.pendingThreads[e.ID] = pendingThread{text: closeThreadText(e.State), closing: e.State}
			continue
		}
		create := e.State == "running" || len(after[e.ID]) > 0 || e.State == "plan_review" || e.State == "awaiting_approval" ||
			(!frozen && (e.State == "gate_pass" || (e.State == "hold" && len(e.Questions) > 0)))
		shown := finalsShown != nil && finalsShown(e)
		h.pendingThreads[e.ID] = pendingThread{threadLine(e, after[e.ID]), controls(e, after[e.ID], shown), create || h.pendingThreads[e.ID].create, ""}
	}
	for id, event := range h.pendingThreads {
		if !ids[id] && len(after[id]) == 0 {
			delete(h.pendingThreads, id)
			continue
		}
		var err error
		if event.closing != "" {
			err = h.closeThread(ctx, id, event.text, closingStates[event.closing])
		} else {
			err = h.thread(ctx, id, event.text, event.controls, event.create)
		}
		if err != nil {
			log.Printf("contest thread alert: %v", err)
			continue
		}
		delete(h.pendingThreads, id)
	}
}

// threadLine is a thread alert's text: the contest, its state (and a recorded submit approval),
// its questions and what needs the owner.
func threadLine(e HarnessEntry, attention []HarnessAttention) string {
	line := entryName(e) + " · " + harnessStateName(e.State)
	if e.SubmitApproved {
		line += " · " + finalApprovedText
	}
	line += harnessItemLines("❓", e.Questions, harnessShownItems)
	for _, a := range attention {
		line += "\n" + attentionText(a, e.Title, a.blockers())
	}
	return line
}
