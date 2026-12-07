package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"dashboard/internal/ratelimit"
	"dashboard/internal/store"
)

const testLink = "https://dash.test/#/hackathons/progress"

// fakeAPI is Discord's REST API as the panel uses it: posting a message gives it a new id, editing
// a deleted one answers 404, and pinning answers pinStatus (403: no Pin Messages permission).
type fakeAPI struct {
	mu        sync.Mutex
	calls     []string // "METHOD path"
	bodies    []string
	live      map[string]bool
	last      int
	pinStatus int
}

func newFakeAPI(t *testing.T) (*fakeAPI, string) {
	f := &fakeAPI{live: map[string]bool{}, last: 900, pinStatus: http.StatusForbidden}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		f.last++
		id := strconv.Itoa(f.last)
		f.live[id] = true
		f.mu.Unlock()
		fmt.Fprintf(w, `{"id":%q,"channel_id":%q}`, id, r.PathValue("channel"))
	})
	mux.HandleFunc("PATCH /channels/{channel}/messages/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.live[r.PathValue("id")] {
			http.Error(w, `{"message":"Unknown Message","code":10008}`, http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("PUT /channels/{channel}/messages/pins/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		w.WriteHeader(f.pinStatus)
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	return f, api.URL
}

func (f *fakeAPI) record(r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.bodies = append(f.bodies, string(body))
}

// take returns the calls since the last take and their bodies.
func (f *fakeAPI) take() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls, bodies := f.calls, f.bodies
	f.calls, f.bodies = nil, nil
	return calls, bodies
}

// deleteMessage deletes a message, as the owner can in Discord, and sets what pinning answers.
func (f *fakeAPI) deleteMessage(id string, pinStatus int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.live, id)
	f.pinStatus = pinStatus
}

// fakeContent is what the panel shows: text it changes between updates, with mentions the
// panel must not ping.
type fakeContent struct {
	text    string
	renders int
}

func (c *fakeContent) render(view string, e *Embed) {
	c.renders++
	e.SetTitle("🏁 panel")
	e.SetColor(0x57F287)
	e.SetDescription(c.text + " @everyone <@123>")
	e.AddField("view", view)
}

// sentMessage is the part of a panel body the tests read.
type sentMessage struct {
	Embeds []struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Description string `json:"description"`
		Color       int    `json:"color"`
		Fields      []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"fields"`
	} `json:"embeds"`
	Components []struct {
		Type       int `json:"type"`
		Components []struct {
			Type     int    `json:"type"`
			Style    int    `json:"style"`
			Label    string `json:"label"`
			CustomID string `json:"custom_id"`
			URL      string `json:"url"`
		} `json:"components"`
	} `json:"components"`
	AllowedMentions map[string][]string `json:"allowed_mentions"`
}

func decodeMessage(t *testing.T, body string) sentMessage {
	t.Helper()
	var m sentMessage
	if err := json.Unmarshal([]byte(body), &m); err != nil || len(m.Embeds) != 1 {
		t.Fatalf("panel body %s: %v", body, err)
	}
	return m
}

// view is the view a body shows: its field's value and the highlighted button.
func (m sentMessage) view(t *testing.T) string {
	t.Helper()
	shown := ""
	for _, b := range m.Components[0].Components {
		if b.Style == buttonPrimary {
			if shown != "" {
				t.Fatalf("two views highlighted: %+v", m.Components)
			}
			shown = strings.TrimPrefix(b.CustomID, panelPrefix)
		}
	}
	if len(m.Embeds[0].Fields) != 1 || m.Embeds[0].Fields[0].Value != shown {
		t.Fatalf("rendered %+v, highlighted %q", m.Embeds[0].Fields, shown)
	}
	return shown
}

// storedPanel is the bot's discord_panels row: channel, message id and view.
func storedPanel(t *testing.T, p *Panel) [3]string {
	t.Helper()
	var row [3]string
	if err := p.db.QueryRow(`SELECT channel_id, message_id, view FROM discord_panels WHERE bot = ?`, p.bot.app.key).
		Scan(&row[0], &row[1], &row[2]); err != nil {
		t.Fatal(err)
	}
	return row
}

// The panel is one message: posted (and pinned when allowed) the first time, edited only when the
// text changed, posted again when it was deleted, and found again after a restart; a changed
// channel gets a panel of its own.
func TestPanelKeepsOneMessage(t *testing.T) {
	api, url := newFakeAPI(t)
	b, _ := newBot(t, &contestApp, url)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	content := &fakeContent{text: "first"}
	p := b.KeepPanel(db, testLink, content.render, nil)
	ctx := context.Background()
	messages := "/channels/" + testSettings[&contestApp].channel + "/messages"

	p.Update(ctx)
	calls, bodies := api.take()
	if len(calls) != 2 || calls[0] != "POST "+messages || calls[1] != "PUT "+messages+"/pins/901" {
		t.Fatalf("first update = %q", calls)
	}
	m := decodeMessage(t, bodies[0])
	e := m.Embeds[0]
	if e.Title != "🏁 panel" || e.URL != testLink || e.Color != 0x57F287 || e.Description != "first @everyone <@123>" ||
		m.view(t) != "progress" {
		t.Fatalf("panel = %+v", m)
	}
	if p, ok := m.AllowedMentions["parse"]; !ok || len(p) != 0 {
		t.Fatalf("mentions = %v", m.AllowedMentions)
	}
	var ids, labels []string
	for _, row := range m.Components {
		for _, b := range row.Components {
			ids, labels = append(ids, b.CustomID+b.URL), append(labels, b.Label)
		}
	}
	if strings.Join(ids, " ") != "panel:progress panel:attention panel:soon panel:passed panel:refresh "+testLink ||
		strings.Join(labels, " ") != "진행 확인 필요 마감 임박 통과 목록 새로고침 대시보드에서 보기" || m.Components[1].Components[1].Style != buttonLink {
		t.Fatalf("buttons = %q %q", ids, labels)
	}
	if row := storedPanel(t, p); row != [3]string{testSettings[&contestApp].channel, "901", "progress"} {
		t.Fatalf("stored = %q", row)
	}

	p.Update(ctx)
	if calls, _ := api.take(); len(calls) != 0 {
		t.Fatalf("unchanged update = %q", calls)
	}
	content.text = "second"
	p.Update(ctx)
	if calls, bodies := api.take(); len(calls) != 1 || calls[0] != "PATCH "+messages+"/901" ||
		decodeMessage(t, bodies[0]).Embeds[0].Description != "second @everyone <@123>" {
		t.Fatalf("changed update = %q %q", calls, bodies)
	}

	// Deleted in Discord: the edit gets 404 and a new panel is posted, pinned when allowed.
	api.deleteMessage("901", http.StatusNoContent)
	content.text = "third"
	p.Update(ctx)
	if calls, _ := api.take(); strings.Join(calls, ", ") != "PATCH "+messages+"/901, POST "+messages+", PUT "+messages+"/pins/902" {
		t.Fatalf("after delete = %q", calls)
	}
	if row := storedPanel(t, p); row[1] != "902" {
		t.Fatalf("stored = %q", row)
	}

	// Discord unreachable: the panel stays and the next update sends the edit.
	content.text = "fourth"
	b.baseURL = "http://127.0.0.1:1"
	p.Update(ctx)
	b.baseURL = url
	p.Update(ctx)
	if calls, _ := api.take(); len(calls) != 1 || calls[0] != "PATCH "+messages+"/902" {
		t.Fatalf("after a failed edit = %q", calls)
	}

	// A restart edits the same message.
	restarted := b.KeepPanel(db, testLink, content.render, nil)
	restarted.Update(ctx)
	if calls, _ := api.take(); len(calls) != 1 || calls[0] != "PATCH "+messages+"/902" {
		t.Fatalf("after restart = %q", calls)
	}

	// A new channel setting starts a panel there.
	b.channelID = "100000000000000099"
	moved := b.KeepPanel(db, testLink, content.render, nil)
	moved.Update(ctx)
	if calls, _ := api.take(); len(calls) != 2 || calls[0] != "POST /channels/100000000000000099/messages" {
		t.Fatalf("new channel = %q", calls)
	}
}

// buttonBody is a button press by user on the message.
func buttonBody(customID, user, message string) string {
	in := map[string]any{"id": interactionID(), "type": interactionComponent, "data": map[string]any{"custom_id": customID, "component_type": 2},
		"member": map[string]any{"user": map[string]string{"id": user}}}
	if message != "" {
		in["message"] = map[string]string{"id": message}
	}
	body, _ := json.Marshal(in)
	return string(body)
}

type updateResponse struct {
	Type int             `json:"type"`
	Data json.RawMessage `json:"data"`
}

// A view button redraws the panel in place (UPDATE_MESSAGE) and the view sticks for the next
// edit; 새로고침 asks for a pull and redraws. Only the owner may press, and only the panel's
// own custom_ids are accepted.
func TestPanelButtons(t *testing.T) {
	api, url := newFakeAPI(t)
	b, key := newBot(t, &contestApp, url)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	content := &fakeContent{text: "first"}
	refreshes := 0
	p := b.KeepPanel(db, testLink, content.render, func() { refreshes++ })
	p.Update(context.Background())
	api.take()
	press := func(customID, user, message string) *httptest.ResponseRecorder {
		return serve(Answers{}, signed(b, key, testNow, buttonBody(customID, user, message)), b)
	}
	update := func(name string, rec *httptest.ResponseRecorder) sentMessage {
		t.Helper()
		var got updateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Type != responseUpdate {
			t.Fatalf("%s = %d %s", name, rec.Code, rec.Body)
		}
		return decodeMessage(t, string(got.Data))
	}

	if m := update("attention", press("panel:attention", testOwner, "901")); m.view(t) != "attention" ||
		m.AllowedMentions["parse"] == nil || m.Embeds[0].URL != testLink {
		t.Fatalf("attention = %+v", m)
	}
	if row := storedPanel(t, p); row[2] != "attention" {
		t.Fatalf("stored view = %q", row)
	}
	// The press already redrew the panel: the next update has nothing to send, a change keeps the view.
	p.Update(context.Background())
	if calls, _ := api.take(); len(calls) != 0 {
		t.Fatalf("update after the press = %q", calls)
	}
	content.text = "second"
	p.Update(context.Background())
	if calls, bodies := api.take(); len(calls) != 1 || decodeMessage(t, bodies[0]).view(t) != "attention" {
		t.Fatalf("update after a change = %q %q", calls, bodies)
	}

	if m := update("refresh", press("panel:refresh", testOwner, "901")); m.view(t) != "attention" || refreshes != 1 {
		t.Fatalf("refresh = %s, %d refreshes", m.view(t), refreshes)
	}
	// An older panel message is redrawn without moving the panel's view.
	if m := update("old panel", press("panel:soon", testOwner, "123")); m.view(t) != "soon" || p.view != "attention" {
		t.Fatalf("old panel = %s, panel view %s", m.view(t), p.view)
	}

	renders := content.renders
	var refused response
	rec := press("panel:passed", testOther, "901")
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || refused.Type != responseMessage ||
		refused.Data.Content != buttonRefusal || refused.Data.Flags != flagEphemeral {
		t.Fatalf("another member = %d %s", rec.Code, rec.Body)
	}
	for _, customID := range []string{"panel:nope", "panel:", "panel:Progress", "refresh", "panel:progress ", "", strings.Repeat("x", 200)} {
		if rec := press(customID, testOwner, "901"); rec.Code != http.StatusBadRequest {
			t.Errorf("custom_id %q = %d %s", customID, rec.Code, rec.Body)
		}
	}
	if rec := press("panel:progress", testOwner, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("no message = %d", rec.Code)
	}
	if content.renders != renders || refreshes != 1 || p.view != "attention" {
		t.Fatalf("refused presses rendered %d times, refreshed %d, view %s", content.renders-renders, refreshes, p.view)
	}

	// The status bot keeps no panel and takes no presses.
	status, statusKey := newBot(t, &statusApp, url)
	if status.KeepPanel(db, testLink, content.render, nil) != nil {
		t.Fatal("status bot keeps a panel")
	}
	if rec := serve(Answers{}, signed(status, statusKey, testNow, buttonBody("panel:progress", testOwner, "901")), status); rec.Code != http.StatusBadRequest {
		t.Fatalf("status bot press = %d", rec.Code)
	}
}

// A signed request is answered once: its id is remembered until its signature expires.
// Discord's PING carries nothing to repeat and is not tracked.
func TestInteractionReplay(t *testing.T) {
	b, key := newBot(t, &contestApp, "")
	answers := Answers{Contest: func(string) string { return "list" }}
	body := commandBody("contest", testOwner, "")
	if rec := serve(answers, signed(b, key, testNow, body), b); rec.Code != http.StatusOK {
		t.Fatalf("first = %d", rec.Code)
	}
	for name, req := range map[string]*http.Request{
		"same request":          signed(b, key, testNow, body),
		"same id, signed later": signed(b, key, testNow.Add(time.Minute), body),
		"same id, other body":   signed(b, key, testNow, strings.Replace(body, `"contest"`, `"status"`, 1)),
	} {
		if rec := serve(answers, req, b); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, rec.Code)
		}
	}
	for range 2 {
		if rec := serve(answers, signed(b, key, testNow, ping), b); rec.Code != http.StatusOK {
			t.Fatalf("ping = %d", rec.Code)
		}
	}
	if rec := serve(answers, signed(b, key, testNow, `{"type":2,"data":{"name":"contest"}}`), b); rec.Code != http.StatusBadRequest {
		t.Fatalf("command without an id = %d", rec.Code)
	}
	// Once the signature has expired the id is forgotten.
	b.now = func() time.Time { return testNow.Add(signatureWindow + time.Second) }
	if rec := serve(answers, signed(b, key, b.now(), commandBody("contest", testOwner, "")), b); rec.Code != http.StatusOK {
		t.Fatalf("later = %d", rec.Code)
	}
	if n := len(b.seen.until); n != 1 {
		t.Fatalf("remembered %d ids", n)
	}
}

// Signed interactions have independent windows for each Discord user.
func TestInteractionRateLimit(t *testing.T) {
	b, key := newBot(t, &contestApp, "")
	mux := http.NewServeMux()
	b.Register(mux, ratelimit.New(1, time.Minute), noAnswers(t))
	for i, user := range []string{testOther, testOther, "987"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, signed(b, key, testNow, commandBody("contest", user, "")))
		if (rec.Code == http.StatusTooManyRequests) != (i == 1) {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
}

// The embed keeps within Discord's limits whatever the caller writes.
func TestEmbedLimits(t *testing.T) {
	var e Embed
	e.SetTitle(strings.Repeat("t", 300))
	e.SetDescription(strings.Repeat("d", 5000))
	e.AddField("", strings.Repeat("가", 2000))
	for range 30 {
		e.AddField("name", strings.Repeat("v", 1000))
	}
	w := e.wire(testLink)
	size := len([]rune(w.Title)) + len([]rune(w.Description))
	for _, f := range w.Fields {
		if len([]rune(f.Value)) > maxFieldValue || len([]rune(f.Name)) > maxFieldName {
			t.Fatalf("field %d/%d", len([]rune(f.Name)), len([]rune(f.Value)))
		}
		size += len([]rune(f.Name)) + len([]rune(f.Value))
	}
	if len([]rune(w.Title)) != maxEmbedTitle || len([]rune(w.Description)) != maxEmbedDescription || size > maxEmbedTotal ||
		len(w.Fields) == 0 || w.Fields[0].Name != "-" || !strings.HasSuffix(w.Fields[0].Value, "…") {
		t.Fatalf("embed: title %d, description %d, %d fields, %d in all", len([]rune(w.Title)), len([]rune(w.Description)), len(w.Fields), size)
	}
	if len(e.fields) != maxEmbedFields {
		t.Fatalf("%d fields kept", len(e.fields))
	}
}

// The auto-start switch sets the state its button names, for the owner only, and redraws the panel
// in its view with the other button.
func TestPanelAutoStartSwitch(t *testing.T) {
	api, url := newFakeAPI(t)
	b, key := newBot(t, &contestApp, url)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	content := &fakeContent{text: "first"}
	p := b.KeepPanel(db, testLink, content.render, func() { t.Fatal("the switch asked for a refresh") })
	on := false
	var set []bool
	b.EnableAutoStart(func() bool { return on }, func(_ context.Context, v bool) error { set = append(set, v); on = v; return nil })
	p.Update(context.Background())
	toggle := func(m sentMessage) string {
		t.Helper()
		if len(m.Components) != 3 || len(m.Components[2].Components) != 1 {
			t.Fatalf("components = %+v", m.Components)
		}
		return m.Components[2].Components[0].CustomID
	}
	if _, bodies := api.take(); len(bodies) == 0 || toggle(decodeMessage(t, bodies[0])) != "autostart:on" {
		t.Fatalf("panel = %q", bodies)
	}
	press := func(customID, user string) *httptest.ResponseRecorder {
		return serve(Answers{}, signed(b, key, testNow, buttonBody(customID, user, "901")), b)
	}
	if rec := press("autostart:on", testOther); !strings.Contains(rec.Body.String(), buttonRefusal) || len(set) != 0 {
		t.Fatalf("another member = %s, set %v", rec.Body, set)
	}
	for _, customID := range []string{"autostart:", "autostart:yes", "autostart:on "} {
		if rec := press(customID, testOwner); rec.Code != http.StatusBadRequest {
			t.Errorf("custom_id %q = %d", customID, rec.Code)
		}
	}
	for _, step := range []struct {
		press, next string
		on          bool
	}{{"autostart:on", "autostart:off", true}, {"autostart:on", "autostart:off", true}, {"autostart:off", "autostart:on", false}} {
		rec := press(step.press, testOwner)
		var got updateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Type != responseUpdate {
			t.Fatalf("%s = %d %s", step.press, rec.Code, rec.Body)
		}
		if m := decodeMessage(t, string(got.Data)); toggle(m) != step.next || m.view(t) != "progress" || on != step.on {
			t.Fatalf("%s: toggle %s, on %v", step.press, toggle(m), on)
		}
	}
	if len(set) != 3 {
		t.Fatalf("set = %v", set)
	}
}
