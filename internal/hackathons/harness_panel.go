package hackathons

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The contest bot's panel (docs/architecture.md '디스코드 봇'): one message in the contest channel
// that the bot edits after each pull, with a button per view. HarnessPanel writes a view; the
// discord package keeps the message and its buttons. Export text goes through mdText as in the
// alerts, and every field is built to a budget under Discord's embed limits.

// The panel's views; the contest bot's view buttons send these ids (contestApp in internal/discord).
const (
	HarnessViewProgress  = "progress"
	HarnessViewAttention = "attention"
	HarnessViewSoon      = "soon"
	HarnessViewPassed    = "passed"
)

const (
	// panelField is how many characters one field's lines take; Discord allows 1024.
	panelField = 900
	// panelCounts bounds the line of counts by state.
	panelCounts = 400
	// panelTitle is how many characters of a contest title a panel line shows.
	panelTitle = 60
	// panelQuestion is how many characters of a question a panel line shows.
	panelQuestion = 100
	// panelListed is how many contests a field names at most; panelPeek in the progress view's
	// attention and deadline fields.
	panelListed = 15
	panelPeek   = 5
	// panelSoonDays: a deadline this many days away or fewer is near.
	panelSoonDays = 7
	// panelCodes is how many blocker codes one line names; panelQuestions how many questions.
	panelCodes     = 4
	panelQuestions = 2

	panelGreen  = 0x57F287 // nothing waits on the owner
	panelYellow = 0xFEE75C // something does
	panelRed    = 0xED4245 // the latest pull failed
	panelGrey   = 0x95A5A6 // no snapshot yet or the pull is off
)

// HarnessCard is where HarnessPanel writes a view: the contest bot's embed (main.go passes it in;
// this package does not import discord).
type HarnessCard interface {
	SetTitle(title string)
	SetDescription(text string)
	SetColor(rgb int)
	AddField(name, value string)
}

var (
	// harnessProgress are the states the panel lists as under way (진행 중).
	harnessProgress = []string{"gate_pass", "routed", "running"}
	// harnessOpen are the states of a contest the harness still works on or waits on the owner for.
	harnessOpen = []string{"gate_pass", "routed", "running", "plan_review", "awaiting_approval", "hold"}
	// harnessCountOrder orders the counts by state; other states follow by name.
	harnessCountOrder = []string{"gate_pass", "routed", "running", "plan_review", "awaiting_approval", "hold",
		"submitted", "followup_pending", "discovered", "rejected", "skipped", "duplicate", "closed"}
)

// HarnessPanel writes one view of the panel (a HarnessView* id; anything else is the progress
// view) from the stored snapshot: when it was pulled, whether the latest pull failed and the
// counts by state on top, then the view's lists.
func (s *Server) HarnessPanel(view string, card HarnessCard) {
	card.SetTitle("🏁 공모전 하네스")
	if s.harness == nil {
		card.SetColor(panelGrey)
		card.SetDescription("공모전 하네스 연동이 꺼져 있습니다.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := s.readHarness(ctx)
	if err != nil {
		log.Printf("contest harness panel: %v", err)
		card.SetColor(panelRed)
		card.SetDescription("공모전 하네스 자료를 읽지 못했습니다.")
		return
	}
	freeze := "확인 전"
	if v.NewWorkFrozen != nil {
		if *v.NewWorkFrozen {
			freeze = "동결 중"
		} else {
			freeze = "해제"
		}
	}
	head := []string{"새 작업 동결 · " + freeze}
	var approved map[string]bool
	if s.CommandsEnabled() {
		auto, err := s.readAutoStart(ctx)
		if err == nil {
			approved, err = s.readApprovals(ctx)
		}
		if err != nil {
			log.Printf("contest harness panel: %v", err)
		}
		line := "자동 시작 · 꺼짐"
		switch {
		case auto.Enabled:
			line = "자동 시작 · 켜짐"
		case auto.StoppedCode != nil:
			line += " (멈춤 `" + *auto.StoppedCode + "`)"
		}
		head = append(head, line)
	}
	if v.PulledAt == nil {
		head = append(head, "아직 공모전 하네스 자료를 받지 못했습니다.")
	} else {
		head = append(head, "마지막 받기 "+discordTime(*v.PulledAt))
	}
	color := panelGrey
	if v.Error != nil {
		color = panelRed
		failing := fmt.Sprintf("⚠️ 받기 실패 `%s`", *v.Error)
		if v.FailingSince != nil {
			failing += fmt.Sprintf(" · <t:%d:R>부터", *v.FailingSince/1000)
		}
		head = append(head, failing)
	}
	if v.Snapshot == nil {
		card.SetColor(color)
		card.SetDescription(strings.Join(head, "\n"))
		return
	}
	card.SetDescription(strings.Join(append(head, countsLine(v.Snapshot.Counts)), "\n"))
	b := newHarnessBoard(v.Snapshot, s.harness.now())
	switch {
	case v.Error != nil:
	case len(b.needs) > 0:
		color = panelYellow
	default:
		color = panelGreen
	}
	card.SetColor(color)
	switch view {
	case HarnessViewAttention:
		b.attentionView(card)
	case HarnessViewSoon:
		lines := b.entryLines(b.soon, panelListed, func(e HarnessEntry) string {
			return panelDday(e, b.now) + " " + panelNameID(e) + " · " + harnessStateName(e.State) + " · " + entryLevel(e)
		})
		card.AddField(fmt.Sprintf("⏰ 마감 %d일 안 · %d", panelSoonDays, len(b.soon)), panelList(lines, len(b.soon)))
	case HarnessViewPassed:
		lines := b.entryLines(b.passed, panelListed, func(e HarnessEntry) string {
			line := panelDday(e, b.now) + " " + panelNameID(e) + " · " + entryRank(e)
			if approved != nil {
				mark := " · 보류"
				if approved[e.ID] {
					mark = " · **진행**"
				}
				line += mark
			}
			if launchTight(e, b.now) {
				line += " · 마감 빠듯"
			}
			return line
		})
		card.AddField(fmt.Sprintf("✅ 게이트 통과 · %d", len(b.passed)), panelList(lines, len(b.passed)))
	default:
		b.progressView(card)
	}
}

// harnessBoard is a snapshot sorted into the panel's lists, each soonest deadline first.
type harnessBoard struct {
	now                    time.Time
	progress, soon, passed []HarnessEntry
	approval, review, hold []HarnessEntry
	blocked                []HarnessAttention // attention rows with blocker codes, as the export lists them
	titles                 map[string]string
	// needs is one line for each contest waiting on the owner: submission approval, plan review,
	// hold, then blocker codes on a contest not already named.
	needs []string
}

func newHarnessBoard(snap *HarnessSnapshotView, now time.Time) *harnessBoard {
	b := &harnessBoard{
		now:      now,
		progress: harnessEntries(snap, harnessProgress...),
		passed:   harnessEntries(snap, "gate_pass"),
		approval: harnessEntries(snap, "awaiting_approval"),
		review:   harnessEntries(snap, "plan_review"),
		hold:     harnessEntries(snap, "hold"),
		titles:   make(map[string]string, len(snap.Entries)),
	}
	for _, e := range harnessEntries(snap, harnessOpen...) {
		if days, ok := harnessDays(e.Deadline, now); ok && days >= 0 && days <= panelSoonDays {
			b.soon = append(b.soon, e)
		}
	}
	for _, e := range snap.Entries {
		b.titles[e.ID] = e.Title
	}
	named := map[string]bool{}
	need := func(e HarnessEntry, line string) {
		named[e.ID] = true
		b.needs = append(b.needs, line)
	}
	for _, e := range b.approval {
		need(e, "📤 "+panelName(e.ID, e.Title)+" · 제출 승인 대기")
	}
	for _, e := range b.review {
		need(e, "📝 "+panelName(e.ID, e.Title)+" · 계획 검수 대기")
	}
	for _, e := range b.hold {
		line := "⏸️ " + panelName(e.ID, e.Title) + " · 보류"
		if n := len(e.Questions); n > 0 {
			line += fmt.Sprintf(" · 질문 %d개", n)
		}
		need(e, line)
	}
	for _, a := range snap.Attention {
		if len(a.blockers()) == 0 {
			continue
		}
		b.blocked = append(b.blocked, a)
		if !named[a.ID] {
			named[a.ID] = true
			b.needs = append(b.needs, "⚠️ "+b.blockedLine(a))
		}
	}
	return b
}

// progressView lists the contests under way, then the first of those waiting on the owner and
// of the near deadlines; their own buttons list them all.
func (b *harnessBoard) progressView(card HarnessCard) {
	lines := b.entryLines(b.progress, panelListed, func(e HarnessEntry) string {
		return panelDday(e, b.now) + " " + panelName(e.ID, e.Title) + " · " + entryLevel(e) + " · " + harnessStateName(e.State)
	})
	card.AddField(fmt.Sprintf("🏃 진행 중 · %d", len(b.progress)), panelList(lines, len(b.progress)))
	card.AddField(fmt.Sprintf("⚠️ 확인 필요 · %d", len(b.needs)), panelList(b.needs[:min(len(b.needs), panelPeek)], len(b.needs)))
	lines = b.entryLines(b.soon, panelPeek, func(e HarnessEntry) string {
		return panelDday(e, b.now) + " " + panelName(e.ID, e.Title) + " · " + harnessStateName(e.State)
	})
	card.AddField(fmt.Sprintf("⏰ 마감 임박 · %d", len(b.soon)), panelList(lines, len(b.soon)))
}

// attentionView lists what waits on the owner by kind, each kind its own field.
func (b *harnessBoard) attentionView(card HarnessCard) {
	if len(b.needs) == 0 {
		card.AddField("⚠️ 확인 필요 · 0", "없음")
		return
	}
	if n := len(b.approval); n > 0 {
		lines := b.entryLines(b.approval, panelListed, func(e HarnessEntry) string {
			line := panelNameID(e) + " · " + panelDday(e, b.now)
			if score := scoreText(e.LatestScore); score != "" {
				line += " · " + score
			}
			return line
		})
		card.AddField(fmt.Sprintf("📤 제출 승인 대기 · %d", n), panelList(lines, n))
	}
	if n := len(b.review); n > 0 {
		lines := b.entryLines(b.review, panelListed, func(e HarnessEntry) string { return panelNameID(e) + " · " + panelDday(e, b.now) })
		card.AddField(fmt.Sprintf("📝 계획 검수 대기 · %d", n), panelList(lines, n))
	}
	if n := len(b.hold); n > 0 {
		lines := b.entryLines(b.hold, panelListed, func(e HarnessEntry) string {
			var line strings.Builder
			line.WriteString(panelNameID(e))
			for i, q := range e.Questions {
				if i == panelQuestions {
					fmt.Fprintf(&line, "\n  외 %d개", len(e.Questions)-i)
					break
				}
				line.WriteString("\n  ❓ " + mdText(q, panelQuestion))
			}
			return line.String()
		})
		card.AddField(fmt.Sprintf("⏸️ 보류 · %d", n), panelList(lines, n))
	}
	if n := len(b.blocked); n > 0 {
		lines := make([]string, min(n, panelListed))
		for i := range lines {
			lines[i] = b.blockedLine(b.blocked[i])
		}
		card.AddField(fmt.Sprintf("🚧 막힘 코드 · %d", n), panelList(lines, n))
	}
}

// entryLines writes the first limit of entries with line.
func (b *harnessBoard) entryLines(entries []HarnessEntry, limit int, line func(HarnessEntry) string) []string {
	lines := make([]string, min(len(entries), limit))
	for i := range lines {
		lines[i] = line(entries[i])
	}
	return lines
}

// blockedLine is "`code` `code` 외 2개 **제목** → `next`", naming up to panelCodes codes.
func (b *harnessBoard) blockedLine(a HarnessAttention) string {
	codes := a.blockers()
	var line strings.Builder
	for _, code := range codes[:min(len(codes), panelCodes)] {
		line.WriteString("`" + code + "` ")
	}
	if extra := len(codes) - panelCodes; extra > 0 {
		fmt.Fprintf(&line, "외 %d개 ", extra)
	}
	line.WriteString(panelName(a.ID, b.titles[a.ID]))
	if a.Next != nil {
		line.WriteString(" → `" + *a.Next + "`")
	}
	return line.String()
}

// panelList is a field's lines within panelField characters, counting the rest of total; "없음"
// for none.
func panelList(lines []string, total int) string {
	if total == 0 {
		return "없음"
	}
	l := harnessLines{left: panelField}
	l.list(lines, total, "… 외 %d건")
	return strings.Join(l.lines, "\n")
}

// panelName is the title, short and in bold, or the id in code without a title.
func panelName(id, title string) string {
	if title == "" {
		return "`" + id + "`"
	}
	return "**" + mdText(title, panelTitle) + "**"
}

// panelNameID is the short title in bold and the id in code, the id the owner can ask /contest about.
func panelNameID(e HarnessEntry) string {
	if e.Title == "" {
		return "`" + e.ID + "`"
	}
	return panelName(e.ID, e.Title) + " `" + e.ID + "`"
}

// panelDday is the deadline in code: `D-3`, `D-day`, `D+2`, `마감 없음`.
func panelDday(e HarnessEntry, now time.Time) string {
	if e.Deadline == nil {
		return "`마감 없음`"
	}
	return "`" + harnessDday(e.Deadline, now) + "`"
}

// entryLevel is "L2", "L-" before the harness sets it.
func entryLevel(e HarnessEntry) string {
	if e.Level == nil {
		return "L-"
	}
	return "L" + strconv.Itoa(*e.Level)
}

// discordTime shows a Unix ms time in each reader's own zone and how long ago, which Discord
// keeps current: "<t:…:t> (<t:…:R>)".
func discordTime(ms int64) string {
	return fmt.Sprintf("<t:%d:t> (<t:%d:R>)", ms/1000, ms/1000)
}

// countsLine is "게이트 통과 3 · 진행 중 2 · …" in harnessCountOrder, then other states by name,
// within about panelCounts characters.
func countsLine(counts map[string]int) string {
	var states []string
	for _, state := range harnessCountOrder {
		if counts[state] > 0 {
			states = append(states, state)
		}
	}
	var other []string
	for state, n := range counts {
		if n > 0 && !slices.Contains(harnessCountOrder, state) {
			other = append(other, state)
		}
	}
	slices.Sort(other)
	states = append(states, other...)
	if len(states) == 0 {
		return "상태별 수: 없음"
	}
	var line strings.Builder
	size := 0
	for i, state := range states {
		part := harnessStateName(state) + " " + strconv.Itoa(counts[state])
		n := utf8.RuneCountInString(part)
		if i > 0 {
			if size+3+n > panelCounts {
				fmt.Fprintf(&line, " · 외 %d개 상태", len(states)-i)
				break
			}
			line.WriteString(" · ")
			size += 3
		}
		line.WriteString(part)
		size += n
	}
	return line.String()
}
