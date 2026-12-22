package hackathons

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
	"dashboard/internal/store"
)

// weeklyDoc is the export with a round of made-up contests.
func weeklyDoc(t *testing.T, id, result string, contests int) map[string]any {
	t.Helper()
	doc := harnessFixture(t)
	list := []any{}
	for i := range contests {
		list = append(list, map[string]any{"id": fmt.Sprintf("made-up-%d", i+1), "title": fmt.Sprintf("가상 해커톤 %c", 'A'+i),
			"url": fmt.Sprintf("https://contests.example/%d", i+1), "deadline": "2027-01-10T23:59:00+09:00",
			"build": "가상 데이터를 쓰는 웹 서비스", "prize": "총 100만 원", "checks": []string{"학생만 참가", "오프라인 참석 필수"}})
	}
	doc["weekly"] = map[string]any{"id": id, "at": "2026-12-27T10:00:03+09:00", "result": result, "contests": list}
	return doc
}

// weeklyHarness is a fake harness whose weekly posts land in the returned slice.
func weeklyHarness(t *testing.T) (*fakeHarness, *[]string) {
	t.Helper()
	f, _ := newFakeHarness(t, true)
	f.clock = time.Date(2026, 12, 27, 1, 10, 0, 0, time.UTC)
	return f, f.takeWeekly()
}

func (f *fakeHarness) takeWeekly() *[]string {
	posted := &[]string{}
	f.s.SendWeeklyRounds(func(_ context.Context, nonce, text string) error {
		if f.fail != nil {
			return f.fail
		}
		*posted = append(*posted, nonce+"\n"+text)
		return nil
	})
	return posted
}

func TestWeeklyRoundIsPostedOnce(t *testing.T) {
	f, posted := weeklyHarness(t)
	f.export(harnessFixture(t), 0) // the export of a harness that knows no rounds
	f.pull(0)
	if len(*posted) != 0 {
		t.Fatalf("posted %q", *posted)
	}
	f.export(weeklyDoc(t, "20261227-100003", "found", 2), 0)
	f.pull(5 * time.Minute)
	want := "20261227-100003\n🏁 이번 주 공모전 2개" +
		"\n\n**1\\. 가상 해커톤 A**\n마감: 2027\\-01\\-10 23\\:59 (D-14)\n만드는 것: 가상 데이터를 쓰는 웹 서비스\n상: 총 100만 원" +
		"\n자격에서 확인할 점: 학생만 참가 / 오프라인 참석 필수\n공식 링크: <https://contests.example/1>" +
		"\n\n**2\\. 가상 해커톤 B**\n마감: 2027\\-01\\-10 23\\:59 (D-14)\n만드는 것: 가상 데이터를 쓰는 웹 서비스\n상: 총 100만 원" +
		"\n자격에서 확인할 점: 학생만 참가 / 오프라인 참석 필수\n공식 링크: <https://contests.example/2>"
	if len(*posted) != 1 || (*posted)[0] != want {
		t.Fatalf("posted %q", *posted)
	}
	f.pull(5 * time.Minute)
	f.pull(5 * time.Minute)
	if len(*posted) != 1 {
		t.Fatalf("posted again: %q", *posted)
	}
	f.export(weeklyDoc(t, "20270103-100001", "none", 0), 0)
	f.pull(7 * 24 * time.Hour)
	if len(*posted) != 2 || (*posted)[1] != "20270103-100001\n🏁 이번 주는 없음" {
		t.Fatalf("posted %q", *posted)
	}
}

// What went out is in the database, so another server on it does not repeat the round.
func TestWeeklyRoundSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	total := 0
	for range 2 {
		f, _ := newFakeHarness(t, true)
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		s := New(db)
		s.harness, f.s = f.s.harness, s
		posted := f.takeWeekly()
		f.export(weeklyDoc(t, "20261227-100003", "found", 1), 0)
		f.pull(0)
		total += len(*posted)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if total != 1 {
		t.Fatalf("posted %d times", total)
	}
}

func TestWeeklyRoundIsTriedAgainAfterAFailedSend(t *testing.T) {
	f, posted := weeklyHarness(t)
	f.export(weeklyDoc(t, "20261227-100003", "skipped_usage", 0), 0)
	f.fail = errors.New("discord POST: unreachable")
	f.pull(0)
	var kept int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM harness_weekly`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("a failed send was written down: %d %v", kept, err)
	}
	f.fail = nil
	f.pull(5 * time.Minute)
	f.pull(5 * time.Minute)
	if len(*posted) != 1 || !strings.Contains((*posted)[0], "건너뜀: 구독의 5시간 사용률이 70% 이상") {
		t.Fatalf("posted %q", *posted)
	}
}

func TestWeeklyMessageNamesThreeAndFits(t *testing.T) {
	f, posted := weeklyHarness(t)
	f.export(weeklyDoc(t, "20261227-100003", "found", 5), 0)
	f.pull(0)
	if len(*posted) != 1 || !strings.Contains((*posted)[0], "이번 주 공모전 3개") || !strings.Contains((*posted)[0], "해커톤 C") ||
		strings.Contains((*posted)[0], "해커톤 D") {
		t.Fatalf("posted %q", *posted)
	}
	long := weeklyContest{Title: strings.Repeat("*", 300), URL: "https://contests.example/" + strings.Repeat("a", 270), Deadline: "2027-01-10T23:59:00+09:00",
		Build: strings.Repeat("_", 300), Prize: strings.Repeat("#", 300), Checks: []string{strings.Repeat("@", 300)}}
	msg := weeklyMessage(&weeklyRound{Result: "found", Contests: []weeklyContest{long, long, long}}, f.clock)
	if n := utf8.RuneCountInString(msg); n > maxWeeklyMessage || strings.Count(msg, "<https://") != 3 {
		t.Fatalf("message has %d characters: %q", n, msg)
	}
	// Export text cannot mention, link or format, and a link Discord cannot take is encoded or left out.
	msg = weeklyMessage(&weeklyRound{Result: "found", Contests: []weeklyContest{
		{Title: "@everyone [x](https://evil.example)", URL: "https://contests.example/공고", Deadline: "2027-01-10"}, {Title: "b", URL: "https://contests.example/?q=공고"}}}, f.clock)
	for _, bad := range []string{"@everyone", "](", "https://evil"} {
		if strings.Contains(strings.ReplaceAll(msg, "\\@", ""), bad) {
			t.Errorf("message lets %q through: %q", bad, msg)
		}
	}
	if !strings.Contains(msg, "<https://contests.example/%EA%B3%B5%EA%B3%A0>") || !strings.Contains(msg, "대시보드의 통과 목록에서 확인") {
		t.Errorf("links: %q", msg)
	}
}

func TestWeeklyRoundIsValidated(t *testing.T) {
	first := func(doc map[string]any) map[string]any {
		return doc["weekly"].(map[string]any)["contests"].([]any)[0].(map[string]any)
	}
	for field, broken := range map[string]func(doc map[string]any){
		"shape":       func(doc map[string]any) { doc["weekly"].(map[string]any)["extra"] = 1 },
		"id":          func(doc map[string]any) { doc["weekly"].(map[string]any)["id"] = "x" },
		"at":          func(doc map[string]any) { doc["weekly"].(map[string]any)["at"] = "soon" },
		"result":      func(doc map[string]any) { doc["weekly"].(map[string]any)["result"] = "won" },
		"contests":    func(doc map[string]any) { doc["weekly"].(map[string]any)["contests"] = []any{} },
		"contests[0]": func(doc map[string]any) { first(doc)["url"] = "javascript:alert(1)" },
	} {
		doc := weeklyDoc(t, "20261227-100003", "found", 1)
		broken(doc)
		if _, fail := parseHarnessExport(encode(t, doc)); fail == nil || fail.code != "invalid:weekly."+field {
			t.Errorf("%s: %v", field, fail)
		}
	}
}

// While new work is frozen a contest that passes the gate gets no thread of its own (the weekly
// message names it); every other thread event stays, and so does the gate's once the freeze is off.
func TestFrozenHarnessOpensNoThreadForAPassedContest(t *testing.T) {
	created := map[string]bool{}
	h := &harnessPuller{thread: func(_ context.Context, id, _ string, _ []shared.ContestControl, create bool) error {
		created[id] = create
		return nil
	}}
	frozen, open := true, false
	prev := &HarnessSnapshot{Entries: []HarnessEntry{{ID: "a", State: "discovered"}, {ID: "b", State: "gate_pass"}, {ID: "c", State: "discovered"}}}
	next := func(freeze *bool) *HarnessSnapshot {
		return &HarnessSnapshot{NewWorkFrozen: freeze, Entries: []HarnessEntry{
			{ID: "a", State: "gate_pass"}, {ID: "b", State: "running"}, {ID: "c", State: "hold", Questions: []string{"Q"}}}}
	}
	for _, c := range []struct {
		freeze *bool
		want   bool
	}{{&frozen, false}, {&open, true}, {nil, true}} {
		clear(created)
		h.threadEvents(context.Background(), prev, next(c.freeze), nil)
		if got, told := created["a"]; !told || got != c.want || !created["b"] || !created["c"] {
			t.Errorf("frozen %v: created %v", c.freeze, created)
		}
	}
}
