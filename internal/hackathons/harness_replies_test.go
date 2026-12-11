package hackathons

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

const testRun = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// The reply is escaped so it cannot mention, link, format or open a code block, and split into
// messages Discord takes, at line ends where it can and never between an escape and its mark.
func TestReplyMessages(t *testing.T) {
	r := &HarnessReply{RunID: testRun, At: "2026-12-11T15:12:14+09:00",
		Text: "@everyone <@123> 보세요\n[눌러](https://evil.example) https://x.example/a\n**굵게** `코드` ```블록```\n# 제목\n> 인용\n- 목록\n1. 번호 ||숨김||"}
	got := replyMessages(r)
	want := "**세션 답변** · 12/11 15:12\n" +
		`\@everyone \<\@123\> 보세요` + "\n" +
		`\[눌러\]\(https\://evil\.example\) https\://x\.example/a` + "\n" +
		"\\*\\*굵게\\*\\* \\`코드\\` \\`\\`\\`블록\\`\\`\\`\n" +
		`\# 제목` + "\n" + `\> 인용` + "\n" + `\- 목록` + "\n" + `1\. 번호 \|\|숨김\|\|`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("messages = %q\nwant %q", got, want)
	}

	// 40 lines of 99 characters: whole lines per message, nothing lost or added.
	line := strings.Repeat("가", 99)
	r.Text = strings.TrimSuffix(strings.Repeat(line+"\n", 40), "\n")
	got = replyMessages(r)
	if len(got) != 3 {
		t.Fatalf("%d messages", len(got))
	}
	var lines []string
	for i, m := range got {
		if n := utf8.RuneCountInString(m); n > replyMessageSize {
			t.Fatalf("message %d has %d characters", i, n)
		}
		lines = append(lines, strings.Split(m, "\n")...)
	}
	if lines[0] != "**세션 답변** · 12/11 15:12" || len(lines) != 41 {
		t.Fatalf("lines = %d, first %q", len(lines), lines[0])
	}
	for _, l := range lines[1:] {
		if l != line {
			t.Fatalf("a line was broken: %q", l)
		}
	}

	// One line longer than a message, all of it escapes: broken inside, but never mid-escape.
	r.Text = strings.Repeat(".", 3500)
	got = replyMessages(r)
	total := 0
	for i, m := range got {
		if n := utf8.RuneCountInString(m); n > replyMessageSize {
			t.Fatalf("message %d has %d characters", i, n)
		}
		body := m
		if i == 0 {
			body = strings.TrimPrefix(m, "**세션 답변** · 12/11 15:12\n")
		}
		if strings.Trim(body, `\.`) != "" || strings.Count(body, `\.`)*2 != len(body) {
			t.Fatalf("message %d is not whole escapes: %q…", i, body[:20])
		}
		total += len(body) / 2
	}
	if total != 3500 {
		t.Fatalf("%d of 3500 marks went out", total)
	}
}

type replyCall struct{ kind, id, text string }

// newReplyServer is a server whose pulls post replies into fake threads: post fails with
// ErrNoContestThread for a contest without a thread, and with failAt when that many posts went out.
func newReplyServer(t *testing.T) (*Server, *[]replyCall, map[string]bool, *int) {
	t.Helper()
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "r.db"))
	var calls []replyCall
	threads := map[string]bool{}
	failAt := -1
	posts := 0
	s.harness = &harnessPuller{
		thread: func(_ context.Context, id, text string, _ []shared.ContestControl, create bool) error {
			if !create {
				t.Fatal("thread not created")
			}
			threads[id] = true
			calls = append(calls, replyCall{"thread", id, text})
			return nil
		},
		post: func(_ context.Context, id, text string) error {
			if !threads[id] {
				return shared.ErrNoContestThread
			}
			if posts == failAt {
				return errors.New("discord POST: 503")
			}
			posts++
			calls = append(calls, replyCall{"post", id, text})
			return nil
		},
	}
	return s, &calls, threads, &failAt
}

func replySnap(replies map[string]*HarnessReply) *HarnessSnapshot {
	snap := &HarnessSnapshot{}
	for _, id := range []string{"a", "b"} {
		snap.Entries = append(snap.Entries, HarnessEntry{ID: id, Title: "T " + id, State: "running", LastReply: replies[id]})
	}
	return snap
}

// A reply goes out once per run_id. A reply the dashboard sees for the first time goes out only
// when it is fresh, so the first pull after a deploy posts no backlog. A failed send resumes.
func TestReplyEvents(t *testing.T) {
	s, calls, threads, failAt := newReplyServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
	old := &HarnessReply{RunID: testRun, At: "2026-12-11T14:00:00+09:00", Text: "예전 답"}
	fresh := &HarnessReply{RunID: strings.Repeat("b", 64), At: "2026-12-11T15:20:00+09:00", Text: "새 답 @everyone"}

	// First pull: a is 90 minutes old (recorded, not posted), b is 10 minutes old (posted, its thread opened).
	s.replyEvents(ctx, replySnap(map[string]*HarnessReply{"a": old, "b": fresh}), now)
	want := []replyCall{
		{"thread", "b", "**T b** `b` · 진행 중"},
		{"post", "b", "**세션 답변** · 12/11 15:20\n새 답 \\@everyone"},
	}
	if !equalCalls(*calls, want) {
		t.Fatalf("first pull %q", *calls)
	}
	*calls = nil

	// The same runs again: nothing.
	s.replyEvents(ctx, replySnap(map[string]*HarnessReply{"a": old, "b": fresh}), now.Add(time.Hour))
	if len(*calls) != 0 {
		t.Fatalf("posted again %q", *calls)
	}

	// a's session answers: a new run_id goes out whatever its age, in its existing thread.
	threads["a"] = true
	newer := &HarnessReply{RunID: strings.Repeat("c", 64), At: "2026-12-11T14:10:00+09:00",
		Text: strings.Repeat(strings.Repeat("가", 99)+"\n", 30) + "끝"}
	*failAt = 1 + 1 // b's post and a's first message go out, the second fails
	s.replyEvents(ctx, replySnap(map[string]*HarnessReply{"a": newer, "b": fresh}), now.Add(2*time.Hour))
	if len(*calls) != 1 || (*calls)[0].id != "a" {
		t.Fatalf("partial send %q", *calls)
	}
	first := (*calls)[0].text
	*calls = nil
	*failAt = -1
	s.replyEvents(ctx, replySnap(map[string]*HarnessReply{"a": newer, "b": fresh}), now.Add(3*time.Hour))
	messages := replyMessages(newer)
	if len(messages) != 2 || first != messages[0] || len(*calls) != 1 || (*calls)[0].text != messages[1] {
		t.Fatalf("resume %q", *calls)
	}
	*calls = nil

	// A contest that leaves the snapshot is forgotten: seen again with an old reply, it is not posted.
	s.replyEvents(ctx, &HarnessSnapshot{Entries: []HarnessEntry{{ID: "b", State: "running", LastReply: fresh}}}, now.Add(4*time.Hour))
	s.replyEvents(ctx, replySnap(map[string]*HarnessReply{"a": newer, "b": fresh}), now.Add(5*time.Hour))
	if len(*calls) != 0 {
		t.Fatalf("returning contest posted %q", *calls)
	}
}

func equalCalls(got, want []replyCall) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// The page shows a session's reply to the owner only: it is the owner's work, not the contest list.
func TestHarnessViewReplyOwnerOnly(t *testing.T) {
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, h := newFakeHarness(t, false)
	doc := harnessFixture(t)
	setReply(doc, map[string]any{})
	f.export(doc, 0)
	f.pull(0)
	if r := readView(t, h).Snapshot.Entries[2].LastReply; r == nil || r.Text != goodReply()["text"] {
		t.Fatalf("owner sees %+v", r)
	}
	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	if r := readView(t, other).Snapshot.Entries[2].LastReply; r != nil {
		t.Fatalf("other account sees %+v", r)
	}
}
