package hackathons

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// fakeCard records what HarnessPanel writes, as the contest bot's embed would hold it.
type fakeCard struct {
	title, description string
	color              int
	fields             [][2]string
}

func (c *fakeCard) SetTitle(title string)       { c.title = title }
func (c *fakeCard) SetDescription(text string)  { c.description = text }
func (c *fakeCard) SetColor(rgb int)            { c.color = rgb }
func (c *fakeCard) AddField(name, value string) { c.fields = append(c.fields, [2]string{name, value}) }

func panelOf(s *Server, view string) *fakeCard {
	c := &fakeCard{}
	s.HarnessPanel(view, c)
	return c
}

// checkLimits fails when a field or the whole card is past what Discord takes.
func (c *fakeCard) checkLimits(t *testing.T, view string) {
	t.Helper()
	size := utf8.RuneCountInString(c.title) + utf8.RuneCountInString(c.description)
	for _, f := range c.fields {
		if n := utf8.RuneCountInString(f[1]); n > 1024 || n == 0 {
			t.Errorf("%s: field %q holds %d characters", view, f[0], n)
		}
		size += utf8.RuneCountInString(f[0]) + utf8.RuneCountInString(f[1])
	}
	if size > 6000 || len(c.fields) > 25 || utf8.RuneCountInString(c.description) > 4096 {
		t.Errorf("%s: %d characters in %d fields", view, size, len(c.fields))
	}
}

// panelFixture is the sample export with contests in every list of the panel (the clock is
// 2026-12-04 in Seoul).
func panelFixture(t *testing.T) map[string]any {
	doc := harnessFixture(t)
	for _, e := range []struct{ id, title, state, deadline string }{
		{"routed-one", "Routed one", "routed", "2026-12-08"},
		{"run-late", "Run late", "running", "2027-01-30"},
		{"closed-soon", "Closed soon", "closed", "2026-12-05"},
		{"review-x", "Review x", "plan_review", "2026-12-11"},
		{"gate-far", "Gate far", "gate_pass", "2026-12-31"},
		{"past-due", "Past due", "running", "2026-12-01"},
	} {
		entry := entryWith(e.id, e.title, e.state)
		entry["deadline"] = e.deadline
		addEntry(doc, entry)
	}
	doc["attention"] = append(doc["attention"].([]any),
		map[string]any{"id": "orphan", "code": "runtime:missing, a, b, c, d, e", "next": "inspect_runtime"})
	doc["counts"].(map[string]any)["mystery_state"] = 2
	return doc
}

// Each view shows the pull, the counts and its lists; export text stays inert, and every pull,
// failed or not, asks for a panel update.
func TestHarnessPanel(t *testing.T) {
	f, _ := newFakeHarness(t, true)
	if c := panelOf(f.s, HarnessViewProgress); c.description != "새 작업 동결 · 확인 전\n아직 공모전 하네스 자료를 받지 못했습니다." || c.color != panelGrey || len(c.fields) != 0 {
		t.Fatalf("before a pull = %+v", c)
	}
	doc := panelFixture(t)
	doc["new_work_frozen"] = true
	f.export(doc, 0)
	f.pull(0)
	if f.panels != 1 {
		t.Fatalf("%d panel updates after a pull", f.panels)
	}
	at := f.clock.Unix()

	progress := panelOf(f.s, HarnessViewProgress)
	wantDescription := fmt.Sprintf("새 작업 동결 · 동결 중\n마지막 받기 <t:%d:t> (<t:%d:R>)\n게이트 통과 1 · 진행 중 1 · 제출 승인 대기 1 · 보류 1 · 새로 발견 12 · mystery\\_state 2", at, at)
	if progress.title != "🏁 공모전 하네스" || progress.description != wantDescription || progress.color != panelYellow || len(progress.fields) != 3 {
		t.Fatalf("progress = %+v", progress)
	}
	running := strings.Split(progress.fields[0][1], "\n")
	if progress.fields[0][0] != "🏃 진행 중 · 5" || len(running) != 5 || running[0] != "`D+3` **Past due** · L1 · 진행 중" ||
		running[1] != "`D-4` **Routed one** · L1 · 배정됨" || !strings.HasPrefix(running[2], "`D-16` **Sample \\<b\\>AI\\</b\\> Hackathon \\[2026\\]\\(https\\://evil\\.example\\)") ||
		running[4] != "`D-57` **Run late** · L1 · 진행 중" {
		t.Fatalf("running =\n%s", progress.fields[0][1])
	}
	if progress.fields[1] != [2]string{"⚠️ 확인 필요 · 4", "📤 **Data challenge** · 제출 승인 대기\n📝 **Review x** · 계획 검수 대기\n" +
		"⏸️ **Idea contest** · 보류 · 질문 1개\n⚠️ `runtime:missing` `a` `b` `c` 외 2개 `orphan` → `inspect_runtime`"} {
		t.Fatalf("needs = %q", progress.fields[1])
	}
	if progress.fields[2] != [2]string{"⏰ 마감 임박 · 3", "`D-4` **Routed one** · 배정됨\n`D-6` **Data challenge** · 제출 승인 대기\n`D-7` **Review x** · 계획 검수 대기"} {
		t.Fatalf("soon = %q", progress.fields[2])
	}
	if strings.Contains(progress.fields[0][1], "](https") || strings.Contains(progress.fields[0][1], "<b>") {
		t.Fatalf("export text formats: %s", progress.fields[0][1])
	}

	attention := panelOf(f.s, HarnessViewAttention)
	want := [][2]string{
		{"📤 제출 승인 대기 · 1", "**Data challenge** `data-challenge` · `D-6` · final 88.5/85 · ready"},
		{"📝 계획 검수 대기 · 1", "**Review x** `review-x` · `D-7`"},
		{"⏸️ 보류 · 1", "**Idea contest** `idea-contest`\n  ❓ Are students eligible? The page is unclear\\."},
		{"🚧 막힘 코드 · 2", "`approval_needed` **Data challenge** → `user_submit_approval`\n`runtime:missing` `a` `b` `c` 외 2개 `orphan` → `inspect_runtime`"},
	}
	if fmt.Sprint(attention.fields) != fmt.Sprint(want) || attention.description != progress.description {
		t.Fatalf("attention = %q", attention.fields)
	}
	soon := panelOf(f.s, HarnessViewSoon)
	if fmt.Sprint(soon.fields) != fmt.Sprint([][2]string{{"⏰ 마감 7일 안 · 3", "`D-4` **Routed one** `routed-one` · 배정됨 · L1\n" +
		"`D-6` **Data challenge** `data-challenge` · 제출 승인 대기 · L3\n`D-7` **Review x** `review-x` · 계획 검수 대기 · L1"}}) {
		t.Fatalf("soon = %q", soon.fields)
	}
	passed := panelOf(f.s, HarnessViewPassed)
	if len(passed.fields) != 1 || passed.fields[0][0] != "✅ 게이트 통과 · 2" ||
		!strings.HasSuffix(passed.fields[0][1], "`2026-sample-hackathon` · L2 · 우선순위 5\n`D-27` **Gate far** `gate-far` · L1 · 우선순위 2") {
		t.Fatalf("passed = %q", passed.fields)
	}
	if other := panelOf(f.s, "anything"); fmt.Sprint(other) != fmt.Sprint(progress) {
		t.Fatalf("unknown view = %+v", other)
	}

	// A failed pull turns the panel red and says since when; the lists stay.
	f.export(nil, 255)
	f.pull(5 * time.Minute)
	failing := panelOf(f.s, HarnessViewProgress)
	if f.panels != 2 || failing.color != panelRed ||
		!strings.Contains(failing.description, fmt.Sprintf("\n⚠️ 받기 실패 `ssh_failed` · <t:%d:R>부터\n", f.clock.Unix())) ||
		!strings.HasPrefix(failing.description, fmt.Sprintf("새 작업 동결 · 동결 중\n마지막 받기 <t:%d:t>", at)) || len(failing.fields) != 3 {
		t.Fatalf("failing (%d updates) = %+v", f.panels, failing)
	}

	// With nothing to show the lists say so and the panel is green.
	doc = harnessFixture(t)
	doc["entries"], doc["attention"] = []any{}, []any{}
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if c := panelOf(f.s, HarnessViewProgress); c.color != panelGreen || c.fields[0][1] != "없음" || c.fields[1][1] != "없음" {
		t.Fatalf("empty = %+v", c)
	}
	if c := panelOf(f.s, HarnessViewAttention); fmt.Sprint(c.fields) != fmt.Sprint([][2]string{{"⚠️ 확인 필요 · 0", "없음"}}) {
		t.Fatalf("empty attention = %q", c.fields)
	}

	f.s.harness = nil
	if c := panelOf(f.s, HarnessViewProgress); c.description != "공모전 하네스 연동이 꺼져 있습니다." || len(c.fields) != 0 {
		t.Fatalf("off = %+v", c)
	}
}

// However long and many the export's texts, every view keeps within Discord's embed limits and
// counts what it leaves out.
func TestHarnessPanelLimits(t *testing.T) {
	f, h := newFakeHarness(t, false)
	doc := harnessFixture(t)
	doc["entries"], doc["attention"] = []any{}, []any{}
	long := strings.Repeat("*", 300)
	codes := make([]string, 16)
	for i := range codes {
		codes[i] = strings.Repeat("x", 63) + string(rune('a'+i))
	}
	questions := []string{strings.Repeat("*", 1000), strings.Repeat("*", 1000), strings.Repeat("*", 1000)}
	for i, state := range []string{"running", "gate_pass", "hold", "awaiting_approval", "plan_review"} {
		for j := range 60 {
			id := fmt.Sprintf("%s-%02d", strings.ReplaceAll(state, "_", "-"), j)
			e := entryWith(id, long, state)
			e["deadline"] = fmt.Sprintf("2026-12-%02d", 5+i)
			if state == "hold" {
				e["questions"] = questions
				doc["attention"] = append(doc["attention"].([]any), map[string]any{"id": id, "code": strings.Join(codes, ", "), "next": "user_input"})
			}
			addEntry(doc, e)
		}
	}
	// 59 states with long names and big counts: more than the counts line holds.
	for i := range 54 {
		doc["counts"].(map[string]any)[fmt.Sprintf("s%s_%c%c", strings.Repeat("z", 30), 'a'+i/26, 'a'+i%26)] = 1_000_000
	}
	f.export(doc, 0)
	f.pull(0)
	if v := readView(t, h); v.Snapshot == nil {
		t.Fatalf("export refused: %v", *v.Error)
	}
	for _, view := range []string{HarnessViewProgress, HarnessViewAttention, HarnessViewSoon, HarnessViewPassed} {
		c := panelOf(f.s, view)
		c.checkLimits(t, view)
		for _, field := range c.fields {
			if !strings.Contains(field[1], "… 외 ") {
				t.Errorf("%s: %q counts nothing it left out", view, field[0])
			}
		}
		if !strings.Contains(c.description, "외 ") {
			t.Errorf("%s: counts line %q", view, c.description)
		}
	}
}

// /contest <id> keeps the heading, the dashboard link and the contest's attention lines whole
// however long its questions and reasons are; what does not fit is counted.
func TestHarnessAnswerBudget(t *testing.T) {
	f, _ := newFakeHarness(t, true)
	doc := harnessFixture(t)
	items := make([]string, 20)
	for i := range items {
		items[i] = fmt.Sprintf("%02d %s", i, strings.Repeat("긴", 900))
	}
	long := entryWith("long-one", strings.Repeat("*", 300), "hold")
	long["organizer"] = strings.Repeat("주", 200)
	long["url"] = "https://long.example/" + strings.Repeat("a", 1500)
	long["questions"], long["reasons"] = items, items
	addEntry(doc, long)
	var attention []string
	for i := range 3 {
		row := map[string]any{"id": "long-one", "code": fmt.Sprintf("readiness_missing, needs_user_input, flag_%d", i), "next": "user_input"}
		doc["attention"] = append(doc["attention"].([]any), row)
		attention = append(attention, fmt.Sprintf("⚠️ `readiness_missing` `needs_user_input` `flag_%d` `long-one` → `user_input`", i))
	}
	codes := make([]string, 16)
	for i := range codes {
		codes[i] = strings.Repeat("y", 63) + string(rune('a'+i))
	}
	addEntry(doc, entryWith("many-flags", "Many flags", "running"))
	for range 40 {
		doc["attention"] = append(doc["attention"].([]any), map[string]any{"id": "many-flags", "code": strings.Join(codes, ", "), "next": nil})
	}
	f.export(doc, 0)
	f.pull(0)
	link := "자세히: <" + testHarnessPage + ">"
	check := func(name, got string) []string {
		t.Helper()
		lines := strings.Split(got, "\n")
		if n := utf8.RuneCountInString(got); n > maxHarnessMessage || !strings.HasPrefix(lines[0], "🏁 공모전 하네스 · ") || lines[len(lines)-1] != link {
			t.Fatalf("%s (%d characters) =\n%s", name, n, got)
		}
		return lines
	}

	lines := check("long-one", f.s.HarnessAnswer("long-one"))
	for _, want := range attention {
		if !strings.Contains(strings.Join(lines, "\n"), "\n"+want+"\n") {
			t.Errorf("long-one lacks %q", want)
		}
	}
	got := strings.Join(lines, "\n")
	if !strings.Contains(got, "\n상태: 보류 (") || !strings.Contains(got, "\n질문:\n  ❓ 00 ") || !strings.Contains(got, "\n  외 ") ||
		strings.Contains(got, "공고:") {
		t.Errorf("long-one =\n%s", got)
	}

	lines = check("many-flags", f.s.HarnessAnswer("many-flags"))
	flags := "⚠️ `" + strings.Join(codes, "` `") + "` `many-flags`"
	if lines[1] != "**Many flags** `many-flags`" || lines[len(lines)-3] != flags || lines[len(lines)-2] != "⚠️ 외 39건" {
		t.Errorf("many-flags =\n%s", strings.Join(lines, "\n"))
	}

	// The list keeps whole lines too.
	doc["entries"] = []any{}
	for i := range 12 {
		addEntry(doc, entryWith(fmt.Sprintf("star-%02d", i), strings.Repeat("*", 300), "gate_pass"))
	}
	doc["attention"] = []any{}
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	lines = check("list", f.s.HarnessAnswer(""))
	if len(lines) != 5 || lines[3] != "… 외 10건" || !strings.HasSuffix(lines[2], "`star-01` · 게이트 통과 · L1 · 우선순위 2") {
		t.Errorf("list =\n%s", strings.Join(lines, "\n"))
	}
}

// 새로고침 on the panel asks for one pull at most once a minute, counting from the last pull.
func TestPullHarnessSoon(t *testing.T) {
	f, _ := newFakeHarness(t, false)
	f.export(harnessFixture(t), 0)
	f.pull(0)
	woken := func() bool {
		select {
		case <-f.s.harness.wake:
			return true
		default:
			return false
		}
	}
	f.s.PullHarnessSoon()
	if woken() {
		t.Fatal("a pull asked for right after one")
	}
	f.clock = f.clock.Add(time.Minute)
	f.s.PullHarnessSoon()
	f.s.PullHarnessSoon()
	if !woken() || woken() {
		t.Fatal("a minute later: want one pull")
	}
	f.clock = f.clock.Add(59 * time.Second)
	f.s.PullHarnessSoon()
	if woken() {
		t.Fatal("two pulls asked for within a minute")
	}
	f.clock = f.clock.Add(time.Second)
	f.s.PullHarnessSoon()
	if !woken() {
		t.Fatal("no pull a minute after the last one was asked for")
	}
	f.s.harness = nil
	f.s.PullHarnessSoon()
}
