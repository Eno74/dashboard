package hackathons

import (
	"context"
	"dashboard/internal/shared"
	"log"
	"reflect"
)

func (s *Server) CommandsEnabled() bool { return s.commands != nil && s.harness != nil }

func controls(e HarnessEntry, attention []HarnessAttention) []shared.ContestControl {
	out := []shared.ContestControl{{Action: "answer", Label: "답하기"}}
	switch e.State {
	case "running":
		out = append(out, shared.ContestControl{Action: "stop", Label: "중지"})
	case "plan_review":
		out = append(out, shared.ContestControl{Action: "approve_plan", Label: "계획 승인"})
	case "awaiting_approval":
		if e.ApprovalEligible && e.RequestToken != "" {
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

func (s *Server) SendThreadAlerts(send func(context.Context, string, string, []shared.ContestControl, bool) error) {
	if s.CommandsEnabled() {
		s.harness.thread = send
	}
}

type pendingThread struct {
	text     string
	controls []shared.ContestControl
	create   bool
}

func (h *harnessPuller) threadEvents(ctx context.Context, prev, next *HarnessSnapshot) {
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
		if !(firstPull && e.State == "running") && p.State == e.State && p.RequestToken == e.RequestToken && p.ApprovalEligible == e.ApprovalEligible && reflect.DeepEqual(p.Questions, e.Questions) && reflect.DeepEqual(before[e.ID], after[e.ID]) {
			continue
		}
		create := e.State == "running" || len(after[e.ID]) > 0 || e.State == "gate_pass" || e.State == "plan_review" || e.State == "awaiting_approval" || (e.State == "hold" && len(e.Questions) > 0)
		line := entryName(e) + " · " + harnessStateName(e.State) + harnessItemLines("❓", e.Questions, harnessShownItems)
		for _, a := range after[e.ID] {
			line += "\n" + attentionText(a, e.Title, a.blockers())
		}
		h.pendingThreads[e.ID] = pendingThread{line, controls(e, after[e.ID]), create || h.pendingThreads[e.ID].create}
	}
	for id, event := range h.pendingThreads {
		if !ids[id] && len(after[id]) == 0 {
			delete(h.pendingThreads, id)
			continue
		}
		if err := h.thread(ctx, id, event.text, event.controls, event.create); err != nil {
			log.Printf("contest thread alert: %v", err)
			continue
		}
		delete(h.pendingThreads, id)
	}
}
