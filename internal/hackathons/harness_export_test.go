package hackathons

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// harnessFixture is testdata/harness_export.json decoded, for tests to change one field of.
func harnessFixture(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/harness_export.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func encode(t *testing.T, doc any) []byte {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func firstEntry(doc map[string]any) map[string]any {
	return doc["entries"].([]any)[0].(map[string]any)
}

func TestHarnessExportValid(t *testing.T) {
	raw, err := os.ReadFile("testdata/harness_export.json")
	if err != nil {
		t.Fatal(err)
	}
	snap, fail := parseHarnessExport(raw)
	if fail != nil {
		t.Fatalf("fixture refused: %s", fail.code)
	}
	if len(snap.Entries) != 3 || len(snap.Attention) != 2 || snap.Counts["discovered"] != 12 {
		t.Fatalf("snapshot = %+v", snap)
	}
	// Markup is kept as the text it is; the page and Discord show it as text.
	first := snap.Entries[0]
	if !strings.Contains(first.Title, "<b>AI</b>") || *first.Level != 2 || *first.Priority != 5 || first.LatestScore != nil {
		t.Fatalf("first = %+v", first)
	}
	hold := snap.Entries[1]
	if hold.Deadline != nil || hold.Type != nil || hold.Level != nil || hold.URL != "" || len(hold.Questions) != 1 {
		t.Fatalf("hold = %+v", hold)
	}
	score := snap.Entries[2].LatestScore
	if score == nil || *score.Total != 88.5 || *score.Target != 85 || *score.Stage != "final" {
		t.Fatalf("score = %+v", score)
	}
	if snap.Attention[1].Next != nil || *snap.Attention[0].Next != "user_submit_approval" || snap.Attention[1].blockers() != nil {
		t.Fatalf("attention = %+v", snap.Attention)
	}
}

// Every rule refuses the whole snapshot and names the field; nothing is repaired.
func TestHarnessExportRefusesMalformed(t *testing.T) {
	huge := strings.Repeat("가", maxHarnessTitle+1)
	for _, tc := range []struct {
		name   string
		change func(doc map[string]any)
		want   string
	}{
		{"javascript url", func(d map[string]any) { firstEntry(d)["url"] = "javascript:alert(1)" }, "invalid:entries[0].url"},
		{"javascript url after http text", func(d map[string]any) { firstEntry(d)["url"] = "JAVASCRIPT://x/%0aalert(1)" }, "invalid:entries[0].url"},
		{"data url", func(d map[string]any) { firstEntry(d)["url"] = "data:text/html,<script>alert(1)</script>" }, "invalid:entries[0].url"},
		{"url with a tab", func(d map[string]any) { firstEntry(d)["url"] = "https://a.example/\tb" }, "invalid:entries[0].url"},
		{"url without a host", func(d map[string]any) { firstEntry(d)["url"] = "https:///path" }, "invalid:entries[0].url"},
		{"url with credentials", func(d map[string]any) { firstEntry(d)["url"] = "https://user:pw@a.example/" }, "invalid:entries[0].url"},
		{"url with a space", func(d map[string]any) { firstEntry(d)["url"] = "https://a.example/a b" }, "invalid:entries[0].url"},
		{"huge title", func(d map[string]any) { firstEntry(d)["title"] = huge }, "invalid:entries[0].title"},
		{"huge question", func(d map[string]any) { firstEntry(d)["questions"] = []string{strings.Repeat("x", maxHarnessItem+1)} }, "invalid:entries[0].questions"},
		{"too many questions", func(d map[string]any) {
			firstEntry(d)["questions"] = strings.Split(strings.Repeat("q,", maxHarnessItems)+"q", ",")
		}, "invalid:entries[0].questions"},
		{"null question", func(d map[string]any) { firstEntry(d)["questions"] = []any{nil} }, "invalid:entries[0].questions"},
		{"next as text", func(d map[string]any) { d["attention"].([]any)[0].(map[string]any)["next"] = "run ach approve" }, "invalid:attention[0].next"},
		{"codes without the space", func(d map[string]any) { d["attention"].([]any)[0].(map[string]any)["code"] = "a,b" }, "invalid:attention[0].code"},
		{"too many codes", func(d map[string]any) {
			d["attention"].([]any)[0].(map[string]any)["code"] = strings.Repeat("a, ", maxHarnessCodes) + "a"
		}, "invalid:attention[0].code"},
		{"priority too large", func(d map[string]any) { firstEntry(d)["priority"] = 2e9 }, "invalid:entries[0].priority"},
		{"newline in title", func(d map[string]any) { firstEntry(d)["title"] = "a\nb" }, "invalid:entries[0].title"},
		{"control character", func(d map[string]any) { firstEntry(d)["organizer"] = "a\x1bb" }, "invalid:entries[0].organizer"},
		{"bidi override", func(d map[string]any) { firstEntry(d)["title"] = "abc\u202Eexe.txt" }, "invalid:entries[0].title"},
		{"id with a slash", func(d map[string]any) { firstEntry(d)["id"] = "../etc" }, "invalid:entries[0].id"},
		{"id with capitals", func(d map[string]any) { firstEntry(d)["id"] = "Contest" }, "invalid:entries[0].id"},
		{"id with a space", func(d map[string]any) { firstEntry(d)["id"] = "a b" }, "invalid:entries[0].id"},
		{"id with shell", func(d map[string]any) { firstEntry(d)["id"] = "a;rm -rf" }, "invalid:entries[0].id"},
		{"empty id", func(d map[string]any) { firstEntry(d)["id"] = "" }, "invalid:entries[0].id"},
		{"long id", func(d map[string]any) { firstEntry(d)["id"] = strings.Repeat("a", maxHarnessID+1) }, "invalid:entries[0].id"},
		{"id as a number", func(d map[string]any) { firstEntry(d)["id"] = 7 }, "invalid:entries[0].shape"},
		{"duplicate id", func(d map[string]any) { d["entries"].([]any)[1].(map[string]any)["id"] = "2026-sample-hackathon" }, "invalid:entries[1].id"},
		{"missing field", func(d map[string]any) { delete(firstEntry(d), "deadline") }, "invalid:entries[0].deadline"},
		{"unknown field", func(d map[string]any) { firstEntry(d)["html"] = "<script>" }, "invalid:entries[0].shape"},
		{"deadline not a date", func(d map[string]any) { firstEntry(d)["deadline"] = "soon<script>" }, "invalid:entries[0].deadline"},
		{"state with markup", func(d map[string]any) { firstEntry(d)["state"] = "<b>" }, "invalid:entries[0].state"},
		{"fractional level", func(d map[string]any) { firstEntry(d)["level"] = 2.5 }, "invalid:entries[0].level"},
		{"level too high", func(d map[string]any) { firstEntry(d)["level"] = 10 }, "invalid:entries[0].level"},
		{"score with extra field", func(d map[string]any) {
			firstEntry(d)["latest_score"] = map[string]any{"stage": "final", "total": 1, "target": 2, "verdict": "ok", "x": 1}
		}, "invalid:entries[0].latest_score"},
		{"score as text", func(d map[string]any) { firstEntry(d)["latest_score"] = "88/90" }, "invalid:entries[0].latest_score"},
		{"attention code with markup", func(d map[string]any) {
			d["attention"].([]any)[0].(map[string]any)["code"] = "`@everyone`"
		}, "invalid:attention[0].code"},
		{"attention bad id", func(d map[string]any) { d["attention"].([]any)[0].(map[string]any)["id"] = "x/y" }, "invalid:attention[0].id"},
		{"counts with a bad state", func(d map[string]any) { d["counts"] = map[string]any{"<b>": 1} }, "invalid:counts"},
		{"negative count", func(d map[string]any) { d["counts"] = map[string]any{"hold": -1} }, "invalid:counts"},
		{"generated_at not RFC 3339", func(d map[string]any) { d["generated_at"] = "yesterday" }, "invalid:generated_at"},
		{"wrong version", func(d map[string]any) { d["version"] = 2 }, "bad_version"},
		{"version as text", func(d map[string]any) { d["version"] = "1" }, "bad_version"},
		{"no version", func(d map[string]any) { delete(d, "version") }, "bad_version"},
		{"unknown top-level field", func(d map[string]any) { d["extra"] = true }, "invalid:shape"},
		{"entries missing", func(d map[string]any) { delete(d, "entries") }, "invalid:entries"},
		{"error code with markup", func(d map[string]any) {
			for k := range d {
				delete(d, k)
			}
			d["version"], d["error"] = 1, "**down** <@1>"
		}, "remote:invalid"},
		{"error form", func(d map[string]any) {
			for k := range d {
				delete(d, k)
			}
			d["version"], d["error"] = 1, "registry_locked"
		}, "remote:registry_locked"},
		{"reply with a short run_id", func(d map[string]any) { setReply(d, map[string]any{"run_id": "abc"}) }, "invalid:entries[2].last_reply"},
		{"reply with an upper-case run_id", func(d map[string]any) {
			setReply(d, map[string]any{"run_id": strings.Repeat("A", 64)})
		}, "invalid:entries[2].last_reply"},
		{"reply too long", func(d map[string]any) {
			setReply(d, map[string]any{"text": strings.Repeat("가", maxHarnessReply+1)})
		}, "invalid:entries[2].last_reply"},
		{"empty reply", func(d map[string]any) { setReply(d, map[string]any{"text": " \n"}) }, "invalid:entries[2].last_reply"},
		{"reply with a control character", func(d map[string]any) { setReply(d, map[string]any{"text": "a\x1b[31mb"}) }, "invalid:entries[2].last_reply"},
		{"reply with a bidi override", func(d map[string]any) { setReply(d, map[string]any{"text": "a\u202Eb"}) }, "invalid:entries[2].last_reply"},
		{"reply time not RFC 3339", func(d map[string]any) { setReply(d, map[string]any{"at": "2026-12-11 15:12"}) }, "invalid:entries[2].last_reply"},
		{"reply answering no UUID", func(d map[string]any) {
			setReply(d, map[string]any{"answered_request_id": "x; rm -rf"})
		}, "invalid:entries[2].last_reply"},
		{"reply with an extra field", func(d map[string]any) { setReply(d, map[string]any{"html": "<b>"}) }, "invalid:entries[2].last_reply"},
		{"reply without text", func(d map[string]any) { setReply(d, map[string]any{"text": nil}) }, "invalid:entries[2].last_reply"},
		{"null reply", func(d map[string]any) { d["entries"].([]any)[2].(map[string]any)["last_reply"] = nil }, "invalid:entries[2].last_reply"},
		{"reply on a gate-passed contest", func(d map[string]any) { firstEntry(d)["last_reply"] = goodReply() }, "invalid:entries[0].last_reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := harnessFixture(t)
			tc.change(doc)
			snap, fail := parseHarnessExport(encode(t, doc))
			if fail == nil || fail.code != tc.want {
				t.Fatalf("got %+v, %v; want %s", snap, fail, tc.want)
			}
		})
	}

	for name, raw := range map[string]string{
		"not json":       "<html>",
		"trailing data":  `{"version":1,"error":"x"} {}`,
		"invalid utf-8":  "{\"version\":1,\"title\":\"\xff\"}",
		"array":          `[1]`,
		"empty":          ``,
		"version string": `{"version":"1","generated_at":"2026-12-04T00:00:00Z","counts":{},"entries":[],"attention":[]}`,
	} {
		if _, fail := parseHarnessExport([]byte(raw)); fail == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func goodReply() map[string]any {
	return map[string]any{"run_id": strings.Repeat("0f", 32), "at": "2026-12-11T15:12:14+09:00",
		"text": "답 @everyone\n[링크](https://x.example)\t**굵게**", "answered_request_id": "b1edc9f2-bf05-4461-8550-acadd12e89fc"}
}

// setReply gives the fixture's awaiting_approval entry a last reply with change applied (nil deletes).
func setReply(d map[string]any, change map[string]any) {
	reply := goodReply()
	for k, v := range change {
		if v == nil {
			delete(reply, k)
		} else {
			reply[k] = v
		}
	}
	d["entries"].([]any)[2].(map[string]any)["last_reply"] = reply
}

// A last reply is kept as the text it is, markup and all, for the page and Discord to show as text.
func TestHarnessExportLastReply(t *testing.T) {
	doc := harnessFixture(t)
	setReply(doc, map[string]any{})
	reply := goodReply()
	delete(reply, "answered_request_id")
	doc["entries"].([]any)[1].(map[string]any)["last_reply"] = reply // hold
	snap, fail := parseHarnessExport(encode(t, doc))
	if fail != nil {
		t.Fatalf("refused: %s", fail.code)
	}
	want := HarnessReply{RunID: strings.Repeat("0f", 32), At: "2026-12-11T15:12:14+09:00",
		Text: "답 @everyone\n[링크](https://x.example)\t**굵게**", AnsweredRequestID: "b1edc9f2-bf05-4461-8550-acadd12e89fc"}
	if snap.Entries[0].LastReply != nil || *snap.Entries[2].LastReply != want || snap.Entries[1].LastReply.AnsweredRequestID != "" {
		t.Fatalf("replies = %+v %+v %+v", snap.Entries[0].LastReply, snap.Entries[1].LastReply, snap.Entries[2].LastReply)
	}
	exact := strings.Repeat("가", maxHarnessReply)
	setReply(doc, map[string]any{"text": exact})
	if snap, fail = parseHarnessExport(encode(t, doc)); fail != nil || snap.Entries[2].LastReply.Text != exact {
		t.Fatalf("3500 characters refused: %v", fail)
	}
}
