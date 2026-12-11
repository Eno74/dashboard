package hackathons

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// What the Discord channel hears about the contest harness, and the /contest answer. Every text
// from the export goes through mdText, so a title cannot format, link or mention anything.

const (
	// harnessFailAlertAfter is how long pulls must keep failing before the channel is told (once).
	harnessFailAlertAfter = time.Hour
	// maxHarnessMessage keeps a message under Discord's 2000 characters with room for the link.
	maxHarnessMessage = 1800
	// maxHarnessPending bounds the lines kept for the next message while sending fails.
	maxHarnessPending = 50
	// harnessListed is how many contests /contest lists.
	harnessListed = 10
	// harnessShownItems is how many questions or reasons one message line names.
	harnessShownItems = 3

	harnessRecoveredLine = "🟢 공모전 하네스 자료를 다시 받았습니다"
)

// harnessStateNames are the harness board's names for its states.
var harnessStateNames = map[string]string{
	"discovered":        "새로 발견",
	"gate_pass":         "게이트 통과",
	"hold":              "보류",
	"routed":            "배정됨",
	"running":           "진행 중",
	"plan_review":       "계획 검수 대기",
	"awaiting_approval": "제출 승인 대기",
	"submitted":         "제출 완료",
	"followup_pending":  "후속 일정 대기",
	"closed":            "종료",
	"rejected":          "게이트 탈락",
	"skipped":           "하지 않기로 함",
	"duplicate":         "중복",
}

func harnessStateName(state string) string {
	if name, ok := harnessStateNames[state]; ok {
		return name
	}
	return mdText(state, maxHarnessLabel)
}

// harnessEvents lists what changed from prev to next, grouped by kind: contests that newly passed
// the gate, went on hold, wait for plan review or for submission approval, and attention codes not
// in prev. Without prev (the first snapshot) everything is the baseline and nothing is new.
func harnessEvents(prev, next *HarnessSnapshot, now time.Time) []string {
	if prev == nil {
		return nil
	}
	was := make(map[string]string, len(prev.Entries))
	for _, e := range prev.Entries {
		was[e.ID] = e.State
	}
	titles := make(map[string]string, len(next.Entries))
	var gate, hold, review, approval []string
	for _, e := range next.Entries {
		titles[e.ID] = e.Title
		if state, ok := was[e.ID]; ok && state == e.State {
			continue
		}
		switch e.State {
		case "gate_pass":
			gate = append(gate, fmt.Sprintf("🆕 게이트 통과: %s · %s · %s", entryName(e), harnessDeadline(e.Deadline, now), entryRank(e)))
		case "hold":
			hold = append(hold, "⏸️ 보류: "+entryName(e)+harnessItemLines("❓", e.Questions, harnessShownItems))
		case "plan_review":
			review = append(review, "📝 계획 검수 대기: "+entryName(e))
		case "awaiting_approval":
			line := "📤 제출 승인 대기: " + entryName(e)
			if score := scoreText(e.LatestScore); score != "" {
				line += " · " + score
			}
			approval = append(approval, line)
		}
	}
	// Blocker codes are compared one by one: a row gaining a code tells only that code.
	type key struct{ id, code string }
	seen := make(map[key]bool, len(prev.Attention))
	for _, a := range prev.Attention {
		for _, code := range a.blockers() {
			seen[key{a.ID, code}] = true
		}
	}
	var attention []string
	for _, a := range next.Attention {
		var fresh []string
		for _, code := range a.blockers() {
			if k := (key{a.ID, code}); !seen[k] {
				seen[k] = true
				fresh = append(fresh, code)
			}
		}
		if len(fresh) > 0 {
			attention = append(attention, "⚠️ 확인 필요: "+attentionText(a, titles[a.ID], fresh))
		}
	}
	return slices.Concat(gate, hold, review, approval, attention)
}

// harnessFailingLine tells that pulls have failed since since; code is the latest failure.
func harnessFailingLine(code string, since time.Time) string {
	return fmt.Sprintf("🔴 공모전 하네스 자료를 %s부터 받지 못하고 있습니다 (`%s`)", since.In(shared.Seoul).Format("01/02 15:04"), code)
}

// notify sends lines, with any left from a failed send before them, as one message. A failed
// send keeps them for the next pull. Nothing new and nothing left: no message.
func (h *harnessPuller) notify(ctx context.Context, lines []string) {
	all := append(h.pending, lines...)
	h.pending = nil
	if len(all) == 0 {
		return
	}
	if err := h.send(ctx, harnessMessage(all, h.page)); err != nil {
		log.Printf("contest harness alert: %v", err)
		h.pending = all[max(0, len(all)-maxHarnessPending):]
	}
}

// harnessMessage puts the lines that fit under one heading and counts the rest.
func harnessMessage(lines []string, page string) string {
	var b strings.Builder
	b.WriteString("🏁 공모전 하네스")
	size := utf8.RuneCountInString(b.String())
	for i, line := range lines {
		n := utf8.RuneCountInString(line) + 1
		if i > 0 && size+n > maxHarnessMessage {
			fmt.Fprintf(&b, "\n… 외 %d건", len(lines)-i)
			break
		}
		b.WriteString("\n" + line)
		size += n
	}
	if page != "" {
		b.WriteString("\n자세히: <" + page + ">")
	}
	return b.String()
}

// HarnessAnswer is the /contest answer: the gate-passed and running contests by deadline, or the
// contest whose id is given. It is built to a budget: the heading and the link always go out, one
// contest's attention lines are kept before its own lines, and a line that does not fit is
// counted, never cut.
func (s *Server) HarnessAnswer(id string) string {
	if s.harness == nil {
		return "공모전 하네스 연동이 꺼져 있습니다."
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	view, err := s.readHarness(ctx)
	if err != nil {
		log.Printf("contest harness answer: %v", err)
		return "공모전 하네스 자료를 읽지 못했습니다."
	}
	now := s.harness.now()
	var head, tail []string
	if view.Snapshot == nil {
		head = append(head, "아직 공모전 하네스 자료를 받지 못했습니다.")
	} else {
		head = append(head, "🏁 공모전 하네스 · "+harnessAge(*view.PulledAt, now))
	}
	if view.Error != nil {
		head = append(head, fmt.Sprintf("⚠️ 마지막 받기 실패: `%s`", *view.Error))
	}
	if s.harness.page != "" {
		tail = append(tail, "자세히: <"+s.harness.page+">")
	}
	body := harnessLines{left: maxHarnessMessage - linesSize(head) - linesSize(tail)}
	if view.Snapshot != nil {
		if id == "" {
			harnessList(&body, view.Snapshot, now)
		} else {
			harnessOne(&body, view.Snapshot, id, now)
		}
	}
	return strings.Join(slices.Concat(head, body.lines, tail), "\n")
}

// harnessLines collects whole lines within a character budget, each line's newline counted: a
// line that does not fit is left out, never cut.
type harnessLines struct {
	lines []string
	left  int
}

// linesSize is what lines take of a budget.
func linesSize(lines []string) int {
	n := 0
	for _, line := range lines {
		n += utf8.RuneCountInString(line) + 1
	}
	return n
}

// add appends line when it fits and reports whether it did.
func (l *harnessLines) add(line string) bool {
	n := utf8.RuneCountInString(line) + 1
	if n > l.left {
		return false
	}
	l.left -= n
	l.lines = append(l.lines, line)
	return true
}

// list adds the first of total items' lines in order while they fit, keeping room for the line
// more (a format with one %d) that counts the rest. lines may hold fewer than total.
func (l *harnessLines) list(lines []string, total int, more string) {
	for i, line := range lines {
		room := 0
		if rest := total - i - 1; rest > 0 {
			room = utf8.RuneCountInString(fmt.Sprintf(more, rest)) + 1
		}
		if utf8.RuneCountInString(line)+1+room > l.left {
			l.add(fmt.Sprintf(more, total-i))
			return
		}
		l.add(line)
	}
	if len(lines) < total {
		l.add(fmt.Sprintf(more, total-len(lines)))
	}
}

// items adds heading and the items under it on their own indented lines, each cut to 200
// characters, counting those that do not fit; nothing when not even the count would.
func (l *harnessLines) items(heading, mark string, items []string) {
	const more = "  외 %d개"
	if len(items) == 0 || linesSize([]string{heading, fmt.Sprintf(more, len(items))}) > l.left {
		return
	}
	l.add(heading)
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = "  " + mark + " " + mdText(item, 200)
	}
	l.list(lines, len(lines), more)
}

// harnessAge is "15:04에 받음 (3분 전)".
func harnessAge(pulledAt int64, now time.Time) string {
	at := time.UnixMilli(pulledAt)
	ago := now.Sub(at)
	var since string
	switch {
	case ago < time.Minute:
		since = "방금"
	case ago < time.Hour:
		since = fmt.Sprintf("%d분 전", int(ago/time.Minute))
	case ago < 48*time.Hour:
		since = fmt.Sprintf("%d시간 전", int(ago/time.Hour))
	default:
		since = fmt.Sprintf("%d일 전", int(ago/(24*time.Hour)))
	}
	return fmt.Sprintf("%s에 받음 (%s)", at.In(shared.Seoul).Format("01/02 15:04"), since)
}

// harnessEntries are the contests in one of states, soonest deadline first (none last).
func harnessEntries(snap *HarnessSnapshotView, states ...string) []HarnessEntry {
	var shown []HarnessEntry
	for _, e := range snap.Entries {
		if slices.Contains(states, e.State) {
			shown = append(shown, e.HarnessEntry)
		}
	}
	slices.SortStableFunc(shown, func(x, y HarnessEntry) int {
		switch {
		case x.Deadline == nil && y.Deadline == nil:
			return 0
		case x.Deadline == nil:
			return 1
		case y.Deadline == nil:
			return -1
		}
		return cmp.Compare(*x.Deadline, *y.Deadline)
	})
	return shown
}

// harnessList writes the gate-passed and running contests, soonest deadline first (none last).
func harnessList(b *harnessLines, snap *HarnessSnapshotView, now time.Time) {
	shown := harnessEntries(snap, "gate_pass", "running")
	if len(shown) == 0 {
		b.add("게이트 통과·진행 중인 공모전이 없습니다.")
		return
	}
	lines := make([]string, min(len(shown), harnessListed))
	for i := range lines {
		e := shown[i]
		lines[i] = fmt.Sprintf("• %s %s · %s · %s", harnessDday(e.Deadline, now), entryName(e), harnessStateName(e.State), entryRank(e))
	}
	b.list(lines, len(shown), "… 외 %d건")
}

// harnessOne writes one contest in full, then the attention items on it. The attention lines
// take their share of the budget first, so long questions or reasons cannot push them out.
func harnessOne(b *harnessLines, snap *HarnessSnapshotView, id string, now time.Time) {
	if !isHarnessID(id) {
		b.add("공모전 id는 영문 소문자·숫자·하이픈입니다.")
		return
	}
	var attention []string
	for _, a := range snap.Attention {
		if a.ID == id {
			attention = append(attention, "⚠️ "+attentionText(a, "", a.blockers()))
		}
	}
	i := slices.IndexFunc(snap.Entries, func(e HarnessEntryView) bool { return e.ID == id })
	if i < 0 && len(attention) == 0 {
		b.add("그 id의 공모전이 자료에 없습니다.")
		return
	}
	after := harnessLines{left: b.left}
	after.list(attention, len(attention), "⚠️ 외 %d건")
	b.left = after.left
	if i < 0 {
		b.add("`" + id + "`")
	} else {
		harnessDetails(b, snap.Entries[i], now)
	}
	b.lines = append(b.lines, after.lines...)
}

// harnessDetails writes what the export says about one contest; the questions and reasons last,
// as they are the longest.
func harnessDetails(b *harnessLines, e HarnessEntryView, now time.Time) {
	b.add(entryName(e.HarnessEntry))
	state := "상태: " + harnessStateName(e.State)
	if e.Since != nil {
		state += fmt.Sprintf(" (%s부터)", time.UnixMilli(*e.Since).In(shared.Seoul).Format("01/02 15:04"))
	}
	b.add(state)
	if e.Organizer != "" {
		b.add("주최: " + mdText(e.Organizer, maxHarnessOrganizer))
	}
	line := harnessDeadline(e.Deadline, now) + " · " + entryRank(e.HarnessEntry)
	if e.Type != nil {
		line += " · " + mdText(*e.Type, maxHarnessType)
	}
	b.add(line)
	if score := scoreText(e.LatestScore); score != "" {
		b.add("점수: " + score)
	}
	if discordURLRe.MatchString(e.URL) {
		b.add("공고: <" + e.URL + ">")
	}
	b.items("질문:", "❓", e.Questions)
	b.items("이유:", "•", e.Reasons)
}

// entryName is the title in bold and the id in code: "**제목** `id`"; the id alone without a title.
func entryName(e HarnessEntry) string {
	if e.Title == "" {
		return "`" + e.ID + "`"
	}
	return "**" + mdText(e.Title, maxHarnessTitle) + "** `" + e.ID + "`"
}

// entryRank is "L2 · 우선순위 5", with "-" for what the harness has not set.
func entryRank(e HarnessEntry) string {
	level, priority := "L-", "-"
	if e.Level != nil {
		level = "L" + strconv.Itoa(*e.Level)
	}
	if e.Priority != nil {
		priority = strconv.FormatFloat(*e.Priority, 'f', -1, 64)
	}
	return level + " · 우선순위 " + priority
}

// harnessDeadline is "마감 2026-12-20 (D-16)" or "마감 없음".
func harnessDeadline(deadline *string, now time.Time) string {
	if deadline == nil {
		return "마감 없음"
	}
	return "마감 " + mdText(*deadline, maxHarnessTime) + " (" + harnessDday(deadline, now) + ")"
}

// harnessDays counts days from today in Seoul to the deadline's date as written; ok is false
// without a readable date.
func harnessDays(deadline *string, now time.Time) (days int, ok bool) {
	if deadline == nil || len(*deadline) < len(time.DateOnly) {
		return 0, false
	}
	end, err := time.ParseInLocation(time.DateOnly, (*deadline)[:10], shared.Seoul)
	if err != nil {
		return 0, false
	}
	y, m, d := now.In(shared.Seoul).Date()
	return int(end.Sub(time.Date(y, m, d, 0, 0, 0, 0, shared.Seoul)).Hours() / 24), true
}

// harnessDday is the deadline as D-3, D-day or D+2, and D-? without a readable date.
func harnessDday(deadline *string, now time.Time) string {
	days, ok := harnessDays(deadline, now)
	switch {
	case !ok:
		return "D-?"
	case days > 0:
		return fmt.Sprintf("D-%d", days)
	case days == 0:
		return "D-day"
	}
	return fmt.Sprintf("D+%d", -days)
}

// scoreText is "final 88/90 · ready", "" without a score.
func scoreText(s *HarnessScore) string {
	if s == nil {
		return ""
	}
	num := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	parts := make([]string, 0, 3)
	if s.Stage != nil {
		parts = append(parts, mdText(*s.Stage, maxHarnessLabel)+" "+num(s.Total)+"/"+num(s.Target))
	} else {
		parts = append(parts, num(s.Total)+"/"+num(s.Target))
	}
	if s.Verdict != nil {
		parts = append(parts, mdText(*s.Verdict, maxHarnessLabel))
	}
	return strings.Join(parts, " · ")
}

// attentionText is "`code` `code` 제목 → `next`" for the given blocker codes; title "" names the
// contest by its id. Codes and next are checked code text, safe in a code span.
func attentionText(a HarnessAttention, title string, codes []string) string {
	name := "`" + a.ID + "`"
	if title != "" {
		name = "**" + mdText(title, maxHarnessTitle) + "**"
	}
	var b strings.Builder
	for _, code := range codes {
		b.WriteString("`" + code + "` ")
	}
	b.WriteString(name)
	if a.Next != nil {
		b.WriteString(" → `" + *a.Next + "`")
	}
	return b.String()
}

// harnessItemLines puts up to limit items on their own indented lines, each cut to 200 characters.
func harnessItemLines(mark string, items []string, limit int) string {
	var b strings.Builder
	for i, item := range items {
		if i == limit {
			fmt.Fprintf(&b, "\n  외 %d개", len(items)-i)
			break
		}
		b.WriteString("\n  " + mark + " " + mdText(item, 200))
	}
	return b.String()
}

// mdMarks are the ASCII punctuation marks Discord's markdown reads.
const mdMarks = "\\*_~`|>#-[]()<:@!.+="

// mdText makes export text inert in a Discord message: whitespace runs become one space, the
// text is cut to limit characters, and every mark of mdMarks is escaped, so it cannot bold,
// quote, hide, link (masked or bare), mention or open a code block.
func mdText(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit-1]) + "…"
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/4)
	for _, r := range s {
		if strings.ContainsRune(mdMarks, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
