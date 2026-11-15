package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func body(t *testing.T, h http.Handler, method, target, in string, status int) string {
	t.Helper()
	rec := do(h, method, target, in)
	expect(t, rec, status)
	return strings.TrimSpace(rec.Body.String())
}

func memoNames(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := do(h, "GET", "/api/memo/sections", "")
	expect(t, rec, http.StatusOK)
	var out []MemoSection
	if err := jsonDecode(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, m := range out {
		if m.Position != i {
			t.Fatalf("position %d at index %d", m.Position, i)
		}
		names = append(names, m.Name)
	}
	return strings.Join(names, ",")
}

func TestMemoOrderAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	if got := body(t, h, "GET", "/api/memo/sections", "", 200); got != "[]" {
		t.Fatalf("empty list = %s", got)
	}
	expect(t, do(h, "POST", "/api/memo/sections", `{"name":" "}`), 400)
	for _, n := range []string{"a", "b", "c"} {
		expect(t, do(h, "POST", "/api/memo/sections", `{"name":"`+n+`"}`), 201)
	}
	if got := memoNames(t, h); got != "a,b,c" {
		t.Fatalf("order = %s", got)
	}

	expect(t, do(h, "PATCH", "/api/memo/sections/3", `{"position":0}`), 200)
	if got := memoNames(t, h); got != "c,a,b" {
		t.Fatalf("after move to front = %s", got)
	}
	// Out-of-range move is rejected and leaves the order untouched.
	expect(t, do(h, "PATCH", "/api/memo/sections/3", `{"name":"zzz","position":3}`), 400)
	expect(t, do(h, "PATCH", "/api/memo/sections/3", `{"position":-1}`), 400)
	if got := memoNames(t, h); got != "c,a,b" {
		t.Fatalf("after rejected move = %s", got)
	}
	expect(t, do(h, "PATCH", "/api/memo/sections/3", `{"position":2}`), 200)
	if got := memoNames(t, h); got != "a,b,c" {
		t.Fatalf("after move to end = %s", got)
	}

	rec := do(h, "PATCH", "/api/memo/sections/2", `{"name":"B","body":"hello"}`)
	expect(t, rec, 200)
	if !strings.Contains(rec.Body.String(), `"name":"B","body":"hello","position":1`) {
		t.Fatalf("patch body = %s", rec.Body.String())
	}
	expect(t, do(h, "PATCH", "/api/memo/sections/2", `{"name":""}`), 400)
	expect(t, do(h, "PATCH", "/api/memo/sections/99", `{"name":"x"}`), 404)
	expect(t, do(h, "PATCH", "/api/memo/sections/x", `{}`), 400)

	expect(t, do(h, "DELETE", "/api/memo/sections/1", ""), 204)
	expect(t, do(h, "DELETE", "/api/memo/sections/1", ""), 404)
	if got := memoNames(t, h); got != "B,c" {
		t.Fatalf("after delete = %s", got)
	}
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	if got := memoNames(t, h); got != "B,c" {
		t.Fatalf("after reopen = %s", got)
	}
	// New sections go to the end; deleted IDs are not reused.
	rec = do(h, "POST", "/api/memo/sections", `{"name":"d"}`)
	expect(t, rec, 201)
	if !strings.Contains(rec.Body.String(), `"id":4`) || !strings.Contains(rec.Body.String(), `"position":2`) {
		t.Fatalf("create = %s", rec.Body.String())
	}
}

const goodLayout = `{"version":1,"widgets":[{"id":"w1","type":"clock","config":{"x":1}},{"id":"w2","type":"memo","config":{}}],` +
	`"layouts":{"lg":[{"i":"w1","x":0,"y":0,"w":2,"h":1},{"i":"w2","x":2,"y":0,"w":1,"h":3}],"sm":[]}}`

func TestLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	expect(t, do(h, "GET", "/api/layout", ""), 404)
	expect(t, do(h, "PUT", "/api/layout", goodLayout), 204)
	got := body(t, h, "GET", "/api/layout", "", 200)
	if !strings.Contains(got, `"id":"w2"`) || !strings.Contains(got, `"version":1`) {
		t.Fatalf("layout = %s", got)
	}

	bad := map[string]string{
		"version":    strings.Replace(goodLayout, `"version":1`, `"version":2`, 1),
		"no widgets": `{"version":1,"layouts":{}}`,
		"dup widget": strings.Replace(goodLayout, `"id":"w2"`, `"id":"w1"`, 1),
		"unknown i":  strings.Replace(goodLayout, `"i":"w2"`, `"i":"nope"`, 1),
		"dup i":      strings.Replace(goodLayout, `"i":"w2"`, `"i":"w1"`, 1),
		"neg x":      strings.Replace(goodLayout, `"x":0`, `"x":-1`, 1),
		"zero w":     strings.Replace(goodLayout, `"w":2`, `"w":0`, 1),
		"frac h":     strings.Replace(goodLayout, `"h":3`, `"h":1.5`, 1),
		"no config":  strings.Replace(goodLayout, `,"config":{"x":1}`, ``, 1),
		"not json":   `nope`,
	}
	for name, in := range bad {
		if rec := do(h, "PUT", "/api/layout", in); rec.Code != 400 {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	// Rejected documents leave the saved one untouched.
	if after := body(t, h, "GET", "/api/layout", "", 200); after != got {
		t.Fatalf("layout changed by rejected PUT: %s", after)
	}

	expect(t, do(h, "PUT", "/api/layout", `{"version":1,"widgets":[],"layouts":{}}`), 204)
	_ = s.db.Close()
	_, h = newTestServer(t, path)
	if got := body(t, h, "GET", "/api/layout", "", 200); got != `{"version":1,"widgets":[],"layouts":{}}` {
		t.Fatalf("after reopen = %s", got)
	}
}

func TestTimetableSemesterIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	if got := body(t, h, "GET", "/api/timetable/2026-2", "", 200); got != "[]" {
		t.Fatalf("unsaved semester = %s", got)
	}
	const a = `[{"course":"Math","day":1,"start":"09:00","end":"10:15","room":"R1","professor":"P"},` +
		`{"course":"Math","day":3,"start":"09:00","end":"10:15","room":"R1","professor":"P"}]`
	const b = `[{"course":"Art","day":5,"start":"13:00","end":"14:00","room":"","professor":""}]`
	expect(t, do(h, "PUT", "/api/timetable/2026-1", a), 204)
	expect(t, do(h, "PUT", "/api/timetable/2026-2", b), 204)

	if got := body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 = %s", got)
	}
	// Replacing one semester leaves the other alone, and an empty array is valid.
	expect(t, do(h, "PUT", "/api/timetable/2026-2", `[]`), 204)
	if got := body(t, h, "GET", "/api/timetable/2026-2", "", 200); got != "[]" {
		t.Fatalf("2026-2 = %s", got)
	}
	if got := body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 changed = %s", got)
	}

	// Invalid input is rejected without touching existing rows.
	expect(t, do(h, "PUT", "/api/timetable/2026-1",
		`[{"course":"X","day":1,"start":"09:00","end":"10:00","room":"","professor":""},`+
			`{"course":"Y","day":8,"start":"09:00","end":"10:00","room":"","professor":""}]`), 400)
	expect(t, do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"10:00","end":"09:00"}]`), 400)
	expect(t, do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"9:00","end":"10:00"}]`), 400)
	expect(t, do(h, "PUT", "/api/timetable/2026-1", `null`), 400)
	expect(t, do(h, "PUT", "/api/timetable/2026-1", `{}`), 400)
	expect(t, do(h, "PUT", "/api/timetable/bad", `[]`), 400)
	expect(t, do(h, "GET", "/api/timetable/2026-3", ""), 400)
	if got := body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 after rejects = %s", got)
	}
	_ = s.db.Close()
	_, h = newTestServer(t, path)
	if got := body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("after reopen = %s", got)
	}
}

func TestUnknownAPIIs404(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	expect(t, do(h, "GET", "/api/nothing", ""), 404)
	expect(t, do(h, "POST", "/api/unknown/x", "{}"), 404)
	// no web dir configured: the homepage is absent, not a greeting
	expect(t, do(h, "GET", "/", ""), 404)
}

func jsonDecode(b []byte, v any) error { return json.Unmarshal(b, v) }
