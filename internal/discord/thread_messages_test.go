package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/store"
)

const (
	testThread      = "200000000000000001"
	testOtherThread = "200000000000000002"
	testContest     = "sample-contest"
)

// threadAPI is Discord's REST API as the thread inbox and the gateway use it.
type threadAPI struct {
	mu      sync.Mutex
	calls   []string // "METHOD path" with the emoji decoded
	replies []map[string]any
	// gatewayURL is what GET /gateway/bot answers.
	gatewayURL string
	// patchStatus answers PATCH /channels/{id} (0: 200).
	patchStatus int
}

func (f *threadAPI) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.replies = append(f.replies, body)
	}
}

func (f *threadAPI) take() ([]string, []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls, replies := f.calls, f.replies
	f.calls, f.replies = nil, nil
	return calls, replies
}

func (f *threadAPI) mux() *http.ServeMux {
	mux := http.NewServeMux()
	reaction := func(w http.ResponseWriter, r *http.Request) { f.record(r); w.WriteHeader(http.StatusNoContent) }
	mux.HandleFunc("PUT /channels/{channel}/messages/{id}/reactions/{emoji}/@me", reaction)
	mux.HandleFunc("DELETE /channels/{channel}/messages/{id}/reactions/{emoji}/@me", reaction)
	mux.HandleFunc("POST /channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		fmt.Fprint(w, `{"id":"300000000000000001"}`)
	})
	mux.HandleFunc("PATCH /channels/{channel}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		status := f.patchStatus
		f.mu.Unlock()
		if status != 0 {
			http.Error(w, `{"code":50013}`, status)
			return
		}
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("GET /gateway/bot", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fmt.Fprintf(w, `{"url":%q}`, f.gatewayURL)
	})
	return mux
}

// threadBot is the contest bot with commands on, a thread stored for testContest and the
// commands it was asked to run on commands. result answers each command.
func threadBot(t *testing.T, baseURL string, result func(shared.Command) shared.CommandResult) (*Bot, chan shared.Command) {
	t.Helper()
	b, _ := newBot(t, &contestApp, baseURL)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES(?,?,'n','[]')", testContest, testThread); err != nil {
		t.Fatal(err)
	}
	b.KeepPanel(db, "", func(string, *Embed) {}, nil)
	commands := make(chan shared.Command, 16)
	b.EnableCommands(func(_ context.Context, c shared.Command) shared.CommandResult {
		commands <- c
		return result(c)
	})
	return b, commands
}

func okResult(c shared.Command) shared.CommandResult {
	return shared.CommandResult{Version: 1, RequestID: c.RequestID, OK: true, Code: "ok", Message: "전달했습니다."}
}

// ownerMessage is a MESSAGE_CREATE payload; edit changes its fields.
func ownerMessage(id, content string, edit func(m map[string]any)) json.RawMessage {
	m := map[string]any{
		"id": id, "channel_id": testThread, "guild_id": testGuild, "type": 0, "content": content,
		"author": map[string]any{"id": testOwner}, "attachments": []any{},
	}
	if edit != nil {
		edit(m)
	}
	raw, _ := json.Marshal(m)
	return raw
}

func TestThreadMessageFilter(t *testing.T) {
	api := httptest.NewServer((&threadAPI{}).mux())
	defer api.Close()
	b, _ := threadBot(t, api.URL, okResult)
	in := newThreadInbox(b)
	cases := []struct {
		name  string
		raw   json.RawMessage
		queue bool
	}{
		{"owner in contest thread", ownerMessage("1", " 다음 단계로 가 주세요 ", nil), true},
		{"owner reply in thread", ownerMessage("2", "네", func(m map[string]any) { m["type"] = 19 }), true},
		{"other user", ownerMessage("3", "hi", func(m map[string]any) { m["author"] = map[string]any{"id": testOther} }), false},
		{"bot with the owner's id", ownerMessage("4", "hi", func(m map[string]any) { m["author"] = map[string]any{"id": testOwner, "bot": true} }), false},
		{"webhook", ownerMessage("5", "hi", func(m map[string]any) { m["webhook_id"] = "9" }), false},
		{"other guild", ownerMessage("6", "hi", func(m map[string]any) { m["guild_id"] = "999" }), false},
		{"direct message", ownerMessage("7", "hi", func(m map[string]any) { delete(m, "guild_id") }), false},
		{"system message", ownerMessage("8", "hi", func(m map[string]any) { m["type"] = 18 }), false},
		{"unknown thread", ownerMessage("9", "hi", func(m map[string]any) { m["channel_id"] = testOtherThread }), false},
		{"contest channel itself", ownerMessage("10", "hi", func(m map[string]any) { m["channel_id"] = testSettings[&contestApp].channel }), false},
		{"owner note", ownerMessage("11", "  // 나중에 볼 것", nil), false},
	}
	for _, c := range cases {
		in.offer(c.raw)
		select {
		case item := <-in.queue:
			if !c.queue {
				t.Errorf("%s: queued", c.name)
			} else if item.contest != testContest {
				t.Errorf("%s: contest %q", c.name, item.contest)
			}
		default:
			if c.queue {
				t.Errorf("%s: not queued", c.name)
			}
		}
	}
}

var uuidV4 = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func TestMessageUUID(t *testing.T) {
	a, again, other := messageUUID("1234567890"), messageUUID("1234567890"), messageUUID("1234567891")
	if a != again || a == other || !uuidV4.MatchString(a) || !uuidV4.MatchString(other) {
		t.Fatalf("request ids %q %q %q", a, again, other)
	}
	if a == pressUUID("1234567890") {
		t.Fatal("message request id collides with a button press seed")
	}
}

// handleOne runs one owner message through the inbox as the gateway would.
func handleOne(t *testing.T, in *threadInbox, raw json.RawMessage) {
	t.Helper()
	in.offer(raw)
	select {
	case item := <-in.queue:
		in.handle(context.Background(), item.m, item.contest)
	default:
		t.Fatal("owner message not queued")
	}
}

func TestThreadMessageAnswer(t *testing.T) {
	f := &threadAPI{}
	api := httptest.NewServer(f.mux())
	defer api.Close()
	failNext := false
	b, commands := threadBot(t, api.URL, func(c shared.Command) shared.CommandResult {
		if failNext {
			return shared.CommandResult{Version: 1, RequestID: c.RequestID, Code: "wrong_state", Message: "지금은 답할 수 없습니다."}
		}
		return okResult(c)
	})
	in := newThreadInbox(b)

	handleOne(t, in, ownerMessage("1001", "  계획대로 진행하세요 @everyone  ", nil))
	c := <-commands
	want := shared.Command{RequestID: messageUUID("1001"), ID: testContest, Action: "answer", Text: "계획대로 진행하세요 @everyone", By: "discord:" + testOwner}
	if c != want {
		t.Fatalf("command %+v, want %+v", c, want)
	}
	calls, replies := f.take()
	base := "/channels/" + testThread + "/messages/1001/reactions/"
	if strings.Join(calls, "|") != "PUT "+base+"⏳/@me|PUT "+base+"✅/@me|DELETE "+base+"⏳/@me" || len(replies) != 0 {
		t.Fatalf("calls %q replies %v", calls, replies)
	}

	// The same message again (a resumed session's redelivery) runs nothing.
	handleOne(t, in, ownerMessage("1001", "계획대로 진행하세요", nil))
	if calls, _ := f.take(); len(commands) != 0 || len(calls) != 0 {
		t.Fatalf("redelivery ran again: %q", calls)
	}

	failNext = true
	handleOne(t, in, ownerMessage("1002", "답", nil))
	if c := <-commands; c.RequestID != messageUUID("1002") {
		t.Fatalf("request id %q", c.RequestID)
	}
	calls, replies = f.take()
	base = "/channels/" + testThread + "/messages/1002/reactions/"
	if strings.Join(calls[:2], "|") != "PUT "+base+"⏳/@me|PUT "+base+"❌/@me" || len(replies) != 1 {
		t.Fatalf("calls %q replies %v", calls, replies)
	}
	if got := replies[0]["content"]; got != "지금은 답할 수 없습니다. (wrong\\_state)" {
		t.Fatalf("failure reply %q", got)
	}
	mentions, _ := json.Marshal(replies[0]["allowed_mentions"])
	if string(mentions) != `{"parse":[],"replied_user":false}` {
		t.Fatalf("allowed_mentions %s", mentions)
	}
}

func TestThreadMessageLimits(t *testing.T) {
	f := &threadAPI{}
	api := httptest.NewServer(f.mux())
	defer api.Close()
	b, commands := threadBot(t, api.URL, okResult)
	in := newThreadInbox(b)
	now := testNow
	in.now = func() time.Time { return now }
	replyText := func() string {
		t.Helper()
		_, replies := f.take()
		if len(replies) != 1 {
			t.Fatalf("replies %v", replies)
		}
		return replies[0]["content"].(string)
	}

	// Exactly 4000 characters after trimming is sent; one more is refused.
	handleOne(t, in, ownerMessage("2001", "\n"+strings.Repeat("가", maxThreadText)+"  ", nil))
	if c := <-commands; c.Text != strings.Repeat("가", maxThreadText) {
		t.Fatal("4000 characters not sent whole")
	}
	f.take()
	handleOne(t, in, ownerMessage("2002", strings.Repeat("가", maxThreadText+1), nil))
	if len(commands) != 0 || replyText() != escapeMarkup.Replace(tooLong) {
		t.Fatal("over-long message not refused")
	}

	// An attachment is not read: alone it only gets the note, with text the text is still sent.
	attach := func(m map[string]any) { m["attachments"] = []any{map[string]any{"id": "1"}} }
	handleOne(t, in, ownerMessage("2003", "", attach))
	if len(commands) != 0 || replyText() != attachmentsUnread {
		t.Fatal("attachment-only message")
	}
	handleOne(t, in, ownerMessage("2004", "이것도 봐 주세요", attach))
	if c := <-commands; c.Text != "이것도 봐 주세요" {
		t.Fatalf("text with attachment %q", c.Text)
	}
	if _, replies := f.take(); len(replies) != 1 || replies[0]["content"] != attachmentsUnread {
		t.Fatalf("replies %v", replies)
	}

	// Four messages counted so far; two more fit the minute, then one polite reply and silence.
	for i := range 2 {
		handleOne(t, in, ownerMessage(fmt.Sprint(2010+i), "답", nil))
		<-commands
	}
	f.take()
	handleOne(t, in, ownerMessage("2020", "답", nil))
	if len(commands) != 0 || replyText() != rateLimited {
		t.Fatal("seventh message in a minute not limited")
	}
	handleOne(t, in, ownerMessage("2021", "답", nil))
	if calls, _ := f.take(); len(commands) != 0 || len(calls) != 0 {
		t.Fatalf("limited again with calls %q", calls)
	}
	now = now.Add(threadWindow)
	handleOne(t, in, ownerMessage("2022", "답", nil))
	if c := <-commands; c.RequestID != messageUUID("2022") {
		t.Fatal("not allowed after the window")
	}
}

func TestCloseThread(t *testing.T) {
	f := &threadAPI{}
	api := httptest.NewServer(f.mux())
	defer api.Close()
	b, _ := threadBot(t, api.URL, okResult)
	in := newThreadInbox(b)
	db := b.panel.db
	if _, err := db.Exec("INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES('done',?,'n','[]')", testOtherThread); err != nil {
		t.Fatal(err)
	}
	threads := func() int {
		var n int
		_ = db.QueryRow("SELECT COUNT(*) FROM contest_threads").Scan(&n)
		return n
	}

	// A contest without a thread: nothing to close.
	if err := b.CloseThread(context.Background(), "no-thread", "닫아요", true); err != nil {
		t.Fatal(err)
	}
	if calls, _ := f.take(); len(calls) != 0 {
		t.Fatalf("calls %q", calls)
	}

	// Skipped: the line, then archived and locked; the owner's messages there are no longer read.
	if err := b.CloseThread(context.Background(), testContest, "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: skipped)", true); err != nil {
		t.Fatal(err)
	}
	calls, bodies := f.take()
	if strings.Join(calls, "|") != "POST /channels/"+testThread+"/messages|PATCH /channels/"+testThread || len(bodies) != 2 {
		t.Fatalf("calls %q", calls)
	}
	if bodies[0]["content"] != "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: skipped)" || bodies[1]["archived"] != true || bodies[1]["locked"] != true {
		t.Fatalf("bodies %v", bodies)
	}
	if threads() != 1 {
		t.Fatal("closed thread still stored")
	}
	in.offer(ownerMessage("4001", "아직 있어요?", nil))
	if len(in.queue) != 0 {
		t.Fatal("message in a closed thread queued")
	}

	// Submitted, and the archive fails (500): the line is posted once, the thread stays stored as
	// closing (its messages no longer read) and the next pull retries only the archive.
	f.patchStatus = http.StatusInternalServerError
	if err := b.CloseThread(context.Background(), "done", "제출을 마쳐서 스레드를 보관해요 (상태: submitted)", false); err == nil {
		t.Fatal("failed archive not reported")
	}
	calls, bodies = f.take()
	if strings.Join(calls, "|") != "POST /channels/"+testOtherThread+"/messages|PATCH /channels/"+testOtherThread || bodies[1]["locked"] != false {
		t.Fatalf("calls %q bodies %v", calls, bodies)
	}
	var marker string
	if err := db.QueryRow("SELECT nonce FROM contest_threads WHERE contest_id='done'").Scan(&marker); err != nil || marker != threadClosing {
		t.Fatalf("closing marker %q %v", marker, err)
	}
	in.offer(ownerMessage("4002", "아직 있어요?", func(m map[string]any) { m["channel_id"] = testOtherThread }))
	if len(in.queue) != 0 {
		t.Fatal("message in a closing thread queued")
	}

	// Without Manage Threads the retry is refused (403): the thread is forgotten anyway and the
	// next close does not try again.
	f.patchStatus = http.StatusForbidden
	if err := b.CloseThread(context.Background(), "done", "제출을 마쳐서 스레드를 보관해요 (상태: submitted)", false); err != nil {
		t.Fatalf("403 returned %v", err)
	}
	if calls, _ = f.take(); strings.Join(calls, "|") != "PATCH /channels/"+testOtherThread {
		t.Fatalf("retry calls %q", calls)
	}
	if threads() != 0 || !b.closeDenied.Load() {
		t.Fatal("refused close not recorded")
	}
	if err := b.CloseThread(context.Background(), "done", "다시", false); err != nil {
		t.Fatal(err)
	}
	if calls, _ := f.take(); len(calls) != 0 {
		t.Fatalf("retried a closed thread: %q", calls)
	}
}
