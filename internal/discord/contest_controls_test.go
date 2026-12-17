package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/store"
)

func TestThreadReuseAndDeferredApproval(t *testing.T) {
	var created atomic.Int32
	posted := make(chan string, 4)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/threads"):
			created.Add(1)
			fmt.Fprint(w, `{"id":"123"}`)
		case r.URL.Path == "/channels/123/messages":
			var msg struct{ Content string }
			json.NewDecoder(r.Body).Decode(&msg)
			posted <- msg.Content
			fmt.Fprint(w, `{}`)
		default:
			fmt.Fprint(w, `{"id":"123"}`)
		}
	}))
	defer api.Close()
	b, key := newBot(t, &contestApp, api.URL)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.KeepPanel(db, "", func(string, *Embed) {}, nil)
	gate := make(chan struct{})
	commands := make(chan shared.Command, 1)
	b.EnableCommands(func(_ context.Context, c shared.Command) shared.CommandResult {
		commands <- c
		<-gate
		return shared.CommandResult{Code: "ok", Message: "접수했습니다."}
	})
	controls := []shared.ContestControl{{Action: "approve_submit", Label: "제출 승인", Expected: "current"}}
	for range 2 {
		if err := b.ThreadAlert(context.Background(), "sample", "검수", controls, true); err != nil {
			t.Fatal(err)
		}
		<-posted
	}
	if created.Load() != 1 {
		t.Fatal("opened multiple threads")
	}
	var nonce string
	if err := db.QueryRow("SELECT nonce FROM contest_threads WHERE contest_id='sample'").Scan(&nonce); err != nil {
		t.Fatal(err)
	}
	press := func(user, kind string, typ int, note string) string {
		data := map[string]any{"custom_id": kind + ":sample:" + nonce + ":0"}
		if typ == 5 {
			data["components"] = []any{map[string]any{"components": []any{map[string]any{"custom_id": "text", "value": note}}}}
		}
		raw, _ := json.Marshal(map[string]any{"id": interactionID(), "type": typ, "user": map[string]string{"id": user}, "channel_id": "123", "data": data})
		return serve(noAnswers(t), signed(b, key, testNow, string(raw)), b).Body.String()
	}
	if !strings.Contains(press(testOther, "note", 5, "unauthorized"), buttonRefusal) {
		t.Fatal("nonowner modal accepted")
	}
	if !strings.Contains(press(testOwner, "act", 3, ""), `"type":9`) {
		t.Fatal("missing modal")
	}
	if !strings.Contains(press(testOwner, "note", 5, "승인 @everyone"), `"type":6`) {
		t.Fatal("missing deferral")
	}
	c := <-commands
	close(gate)
	if c.Text != "승인 @everyone" || c.Expected != "current" || c.By != "discord:"+testOwner {
		t.Fatal("wrong approval")
	}
	select {
	case message := <-posted:
		if strings.Contains(message, "@everyone") || !strings.Contains(message, "접수했습니다.") {
			t.Fatal("wrong reply")
		}
	case <-time.After(time.Second):
		t.Fatal("missing thread reply")
	}
}

func TestThreadRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status, code int
	}{{"deleted", 404, 10003}, {"archived", 400, 50083}, {"locked", 403, 160005}} {
		t.Run(tc.name, func(t *testing.T) {
			var starters, creates, posts atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/threads"):
					if creates.Add(1) == 1 {
						w.WriteHeader(503)
						return
					}
					parts := strings.Split(r.URL.Path, "/")
					fmt.Fprintf(w, `{"id":%q}`, parts[len(parts)-2])
				case r.URL.Path == "/channels/"+testSettings[&contestApp].channel+"/messages":
					fmt.Fprintf(w, `{"id":"%d"}`, starters.Add(1))
				default:
					if posts.Add(1) == 2 {
						w.WriteHeader(tc.status)
						fmt.Fprintf(w, `{"code":%d}`, tc.code)
						return
					}
					fmt.Fprint(w, `{}`)
				}
			}))
			defer api.Close()
			b, _ := newBot(t, &contestApp, api.URL)
			db, err := store.Open(filepath.Join(t.TempDir(), "threads.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			b.KeepPanel(db, "", func(string, *Embed) {}, nil)
			alert := func(create bool) error { return b.ThreadAlert(context.Background(), "contest", "update", nil, create) }
			if err := alert(true); err == nil {
				t.Fatal("expected initial create failure")
			}
			if err := alert(true); err != nil || starters.Load() != 1 {
				t.Fatalf("starter retry: %v, starters %d", err, starters.Load())
			}
			if err := alert(false); err != nil {
				t.Fatal(err)
			}
			if err := alert(false); err != nil {
				t.Fatal(err)
			}
			if starters.Load() != 2 || creates.Load() != 3 || posts.Load() != 4 {
				t.Fatalf("starters %d creates %d posts %d", starters.Load(), creates.Load(), posts.Load())
			}
		})
	}
}

func TestGlobalStopControls(t *testing.T) {
	posted := make(chan struct{}, 2)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posted <- struct{}{} }))
	defer api.Close()
	b, _ := newBot(t, &contestApp, api.URL)
	commands := make(chan shared.Command, 2)
	b.EnableCommands(func(_ context.Context, c shared.Command) shared.CommandResult {
		commands <- c
		return shared.CommandResult{Code: "ok", Message: "완료"}
	})
	press := func(idx int, user string) string {
		in := interaction{ID: interactionID(), Type: 3, ChannelID: b.channelID}
		in.User = &discordUser{ID: user}
		in.Data.CustomID = fmt.Sprintf("act:all:%s:%d", b.gateNonce, idx)
		w := httptest.NewRecorder()
		b.commandPress(w, &in)
		return w.Body.String()
	}
	for _, idx := range []int{1, 2, 9} {
		if !strings.Contains(press(idx, testOther), buttonRefusal) {
			t.Fatal("nonowner accepted")
		}
	}
	if !strings.Contains(press(2, testOwner), "해제 확인") || len(commands) != 0 {
		t.Fatal("missing confirmation")
	}
	for idx, action := range map[int]string{1: "stop_all", 9: "resume_all"} {
		if !strings.Contains(press(idx, testOwner), `"type":6`) {
			t.Fatal("missing deferral")
		}
		c := <-commands
		if c.ID != "all" || c.Action != action || c.By != "discord:"+testOwner || c.RequestID == "" {
			t.Fatal(c)
		}
		<-posted
	}
}

// A session reply goes into the contest's thread as plain text: no buttons, no mentions, no link
// previews, and the thread's buttons stay valid. Without a usable thread it says so.
func TestThreadPost(t *testing.T) {
	var gone atomic.Bool
	posted := make(chan map[string]any, 4)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/threads"):
			fmt.Fprint(w, `{"id":"123"}`)
		case r.URL.Path == "/channels/123/messages":
			if gone.Load() {
				w.WriteHeader(404)
				fmt.Fprint(w, `{"code":10003}`)
				return
			}
			var msg map[string]any
			json.NewDecoder(r.Body).Decode(&msg)
			posted <- msg
			fmt.Fprint(w, `{}`)
		default:
			fmt.Fprint(w, `{"id":"123"}`)
		}
	}))
	defer api.Close()
	b, _ := newBot(t, &contestApp, api.URL)
	db, err := store.Open(filepath.Join(t.TempDir(), "post.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.KeepPanel(db, "", func(string, *Embed) {}, nil)
	ctx := context.Background()
	if err := b.ThreadPost(ctx, "sample", "x"); !errors.Is(err, shared.ErrNoContestThread) {
		t.Fatalf("no thread: %v", err)
	}
	if err := b.ThreadPost(ctx, "../x", "x"); err == nil || errors.Is(err, shared.ErrNoContestThread) {
		t.Fatalf("bad id: %v", err)
	}
	if err := b.ThreadAlert(ctx, "sample", "검수", []shared.ContestControl{{Action: "answer", Label: "답하기"}}, true); err != nil {
		t.Fatal(err)
	}
	<-posted
	var before string
	db.QueryRow("SELECT nonce FROM contest_threads WHERE contest_id='sample'").Scan(&before)
	if err := b.ThreadPost(ctx, "sample", "**세션 답변**\n\\@everyone"); err != nil {
		t.Fatal(err)
	}
	msg := <-posted
	mentions, _ := msg["allowed_mentions"].(map[string]any)
	if msg["content"] != "**세션 답변**\n\\@everyone" || msg["flags"] != float64(4) || msg["components"] != nil ||
		mentions == nil || len(mentions["parse"].([]any)) != 0 {
		t.Fatalf("message = %v", msg)
	}
	var after string
	db.QueryRow("SELECT nonce FROM contest_threads WHERE contest_id='sample'").Scan(&after)
	if after != before {
		t.Fatal("a reply changed the thread's buttons")
	}
	// A thread that is gone is forgotten, so the next alert opens a new one.
	gone.Store(true)
	if err := b.ThreadPost(ctx, "sample", "x"); !errors.Is(err, shared.ErrNoContestThread) {
		t.Fatalf("gone thread: %v", err)
	}
	var n int
	db.QueryRow("SELECT count(*) FROM contest_threads").Scan(&n)
	if n != 0 {
		t.Fatal("gone thread kept")
	}
	// A closing thread is neither posted in nor reopened.
	db.Exec("INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES('sample','123','closing','[]')")
	if err := b.ThreadPost(ctx, "sample", "x"); err == nil || errors.Is(err, shared.ErrNoContestThread) {
		t.Fatalf("closing thread: %v", err)
	}
}

// A final PDF goes into the contest's thread as one attachment under its own name, with plain text
// and no mentions; Discord refusing its size is told apart, and so is a contest without a thread.
func TestThreadFile(t *testing.T) {
	var tooLarge atomic.Bool
	type upload struct {
		payload map[string]any
		name    string
		data    []byte
		length  int64
	}
	got := make(chan upload, 2)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/channels/123/messages" || !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			fmt.Fprint(w, `{"id":"123"}`)
			return
		}
		if tooLarge.Load() {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			fmt.Fprint(w, `{"code":40005}`)
			return
		}
		var u upload
		u.length = r.ContentLength
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		json.Unmarshal([]byte(r.FormValue("payload_json")), &u.payload)
		file, header, err := r.FormFile("files[0]")
		if err != nil {
			t.Error(err)
		} else {
			u.name = header.Filename
			u.data, _ = io.ReadAll(file)
		}
		got <- u
		fmt.Fprint(w, `{}`)
	}))
	defer api.Close()
	b, _ := newBot(t, &contestApp, api.URL)
	db, err := store.Open(filepath.Join(t.TempDir(), "file.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.KeepPanel(db, "", func(string, *Embed) {}, nil)
	ctx := context.Background()
	pdf := []byte("%PDF-1.7\n" + strings.Repeat("x", 5000))
	if err := b.ThreadFile(ctx, "sample", "x", "a.pdf", pdf); !errors.Is(err, shared.ErrNoContestThread) {
		t.Fatalf("no thread: %v", err)
	}
	db.Exec("INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES('sample','123','n','[]')")
	if err := b.ThreadFile(ctx, "sample", "📎 신청서\\.pdf · 3쪽", "신청서 \"최종\".pdf", pdf); err != nil {
		t.Fatal(err)
	}
	u := <-got
	attachments, _ := u.payload["attachments"].([]any)
	mentions, _ := u.payload["allowed_mentions"].(map[string]any)
	if u.payload["content"] != "📎 신청서\\.pdf · 3쪽" || u.payload["flags"] != float64(4) || len(attachments) != 1 ||
		attachments[0].(map[string]any)["filename"] != "신청서 \"최종\".pdf" || mentions == nil || len(mentions["parse"].([]any)) != 0 {
		t.Fatalf("payload = %v", u.payload)
	}
	if string(u.data) != string(pdf) || u.name != "final.pdf" || u.length <= int64(len(pdf)) {
		t.Fatalf("file %q (%d bytes of %d)", u.name, len(u.data), u.length)
	}
	tooLarge.Store(true)
	if err := b.ThreadFile(ctx, "sample", "x", "a.pdf", pdf); !errors.Is(err, shared.ErrContestFileTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}
