package discord

import (
	"context"
	"encoding/json"
	"fmt"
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
