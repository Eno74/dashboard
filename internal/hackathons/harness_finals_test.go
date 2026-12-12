package hackathons

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func finalEntry(files ...map[string]any) map[string]any {
	e := entryWith("sample", "Sample", "awaiting_approval")
	e["request_token"], e["approval_eligible"], e["approved"] = "tok", true, false
	list := []any{}
	for _, f := range files {
		list = append(list, f)
	}
	e["final_files"] = list
	return e
}

func finalItem(name, sha string, size, pages any) map[string]any {
	return map[string]any{"name": name, "sha256": sha, "size": size, "pages": pages}
}

// final_files and approved are read only on an awaiting_approval entry and only in their exact
// shape; anything else refuses the whole snapshot and names the field.
func TestFinalFilesValidation(t *testing.T) {
	sha := strings.Repeat("a", 64)
	doc := harnessFixture(t)
	addEntry(doc, finalEntry(finalItem("신청서.pdf", sha, 120, 3), finalItem("Big.PDF", sha, 20<<20, nil), finalItem("gone.pdf", strings.Repeat("b", 64), nil, nil)))
	snap, fail := parseHarnessExport(encode(t, doc))
	if fail != nil {
		t.Fatalf("refused: %s", fail.code)
	}
	e := snap.Entries[3]
	if len(e.FinalFiles) != 3 || *e.FinalFiles[0].Size != 120 || *e.FinalFiles[0].Pages != 3 || e.FinalFiles[1].Pages != nil ||
		e.FinalFiles[1].fetchable() || e.FinalFiles[2].Size != nil || e.SubmitApproved {
		t.Fatalf("entry = %+v", e)
	}
	for _, tc := range []struct {
		name   string
		change func(e map[string]any)
		want   string
	}{
		{"files on a running contest", func(e map[string]any) {
			e["state"] = "running"
			delete(e, "request_token")
			delete(e, "approval_eligible")
			delete(e, "approved")
		}, "final_files"},
		{"approved on a running contest", func(e map[string]any) {
			e["state"] = "running"
			delete(e, "request_token")
			delete(e, "approval_eligible")
			delete(e, "final_files")
		}, "approved"},
		{"approved not a bool", func(e map[string]any) { e["approved"] = "yes" }, "shape"},
		{"files null", func(e map[string]any) { e["final_files"] = nil }, "final_files"},
		{"not a pdf", func(e map[string]any) { e["final_files"] = []any{finalItem("a.hwpx", sha, 1, 1)} }, "final_files"},
		{"name too long", func(e map[string]any) {
			e["final_files"] = []any{finalItem(strings.Repeat("가", 197)+".pdf", sha, 1, 1)}
		}, "final_files"},
		{"name with a newline", func(e map[string]any) { e["final_files"] = []any{finalItem("a\nb.pdf", sha, 1, 1)} }, "final_files"},
		{"uppercase hash", func(e map[string]any) { e["final_files"] = []any{finalItem("a.pdf", strings.ToUpper(sha), 1, 1)} }, "final_files"},
		{"short hash", func(e map[string]any) { e["final_files"] = []any{finalItem("a.pdf", sha[:63], 1, 1)} }, "final_files"},
		{"negative size", func(e map[string]any) { e["final_files"] = []any{finalItem("a.pdf", sha, -1, 1)} }, "final_files"},
		{"fractional size", func(e map[string]any) { e["final_files"] = []any{finalItem("a.pdf", sha, 1.5, 1)} }, "final_files"},
		{"zero pages", func(e map[string]any) { e["final_files"] = []any{finalItem("a.pdf", sha, 1, 0)} }, "final_files"},
		{"pages left out", func(e map[string]any) {
			e["final_files"] = []any{map[string]any{"name": "a.pdf", "sha256": sha, "size": 1}}
		}, "final_files"},
		{"unknown field", func(e map[string]any) {
			e["final_files"] = []any{map[string]any{"name": "a.pdf", "sha256": sha, "size": 1, "pages": 1, "path": "/x"}}
		}, "final_files"},
		{"21 files", func(e map[string]any) {
			list := []any{}
			for range 21 {
				list = append(list, finalItem("a.pdf", sha, 1, 1))
			}
			e["final_files"] = list
		}, "final_files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := harnessFixture(t)
			e := finalEntry(finalItem("a.pdf", sha, 1, 1))
			tc.change(e)
			addEntry(doc, e)
			if _, fail := parseHarnessExport(encode(t, doc)); fail == nil || fail.code != "invalid:entries[3]."+tc.want {
				t.Fatalf("fail = %v, want %s", fail, tc.want)
			}
		})
	}
}

// finalVM makes s's ssh a fake VM: the export prints dir/out.json (exit code in dir/exit), and the
// command channel answers fetch_final from dir/<sha256>.json with the request's request_id, each
// request appended to dir/calls.
func finalVM(t *testing.T, s *Server, dir string) {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
*contest-command@*)
	req=$(cat)
	printf '%%s\n' "$req" >> '%[1]s/calls'
	id=$(printf '%%s' "$req" | sed -n 's/.*"request_id":"\([0-9a-f-]*\)".*/\1/p')
	sha=$(printf '%%s' "$req" | sed -n 's/.*"sha256":"\([0-9a-f]*\)".*/\1/p')
	sed "s/REQUEST_ID/$id/" '%[1]s/'"$sha.json"
	exit 0
	;;
esac
cat '%[1]s/out.json'
exit $(cat '%[1]s/exit')
`, dir)
	path := filepath.Join(dir, "vm")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s.harness.command = path
	s.commands = &commandChannel{key: "/test/command", active: map[string]bool{}}
	s.owner = "a@example.com"
}

// serveFinal makes the fake VM hand out data when asked for sha (which data need not match).
func serveFinal(t *testing.T, dir, sha string, data []byte) {
	t.Helper()
	answer := map[string]any{"version": 1, "request_id": "REQUEST_ID", "ok": true, "code": "ok", "message": "파일을 보냅니다.",
		"state": "awaiting_approval", "file": map[string]any{"name": "신청서.pdf", "sha256": sha, "size": len(data), "pages": 3,
			"content_base64": base64.StdEncoding.EncodeToString(data)}}
	if err := os.WriteFile(filepath.Join(dir, sha+".json"), encode(t, answer), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fetchCalls are the fetch_final requests the fake VM received.
func fetchCalls(t *testing.T, dir string) []finalRequest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "calls"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []finalRequest
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var r finalRequest
		if err := strictJSON([]byte(line), &r); err != nil {
			t.Fatalf("request %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

type finalCall struct {
	kind, id, text, name string
	data                 []byte
	controls             []shared.ContestControl
}

// A contest waiting for the approval gets each final PDF fetched (one request per file, a fresh
// request_id, its hash checked) and attached in its thread, a note for a file too large for
// Discord, then one message listing the files with the approval button. The same hashes are not
// posted again; a new one is; a file whose bytes do not have its hash is not posted.
func TestFinalEvents(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "f.db"))
	dir := t.TempDir()
	threads := map[string]bool{}
	var calls []finalCall
	s.harness = &harnessPuller{
		finalsPage: "https://dash.test/#/hackathons/attention",
		thread: func(_ context.Context, id, text string, controls []shared.ContestControl, create bool) error {
			threads[id] = true
			calls = append(calls, finalCall{kind: "thread", id: id, text: text, controls: controls})
			return nil
		},
		post: func(_ context.Context, id, text string) error {
			if !threads[id] {
				return shared.ErrNoContestThread
			}
			calls = append(calls, finalCall{kind: "post", id: id, text: text})
			return nil
		},
		upload: func(_ context.Context, id, content, name string, data []byte) error {
			if !threads[id] {
				return shared.ErrNoContestThread
			}
			calls = append(calls, finalCall{kind: "upload", id: id, text: content, name: name, data: append([]byte(nil), data...)})
			return nil
		},
		attach:  true,
		timeout: 10 * time.Second,
	}
	finalVM(t, s, dir)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)

	signed := []byte("%PDF-1.7\nsigned form\n")
	big := strings.Repeat("c", 64)
	size, bigSize, pages := int64(len(signed)), int64(12_000_000), 3
	entry := HarnessEntry{ID: "sample", Title: "Sample", State: "awaiting_approval", RequestToken: "tok", ApprovalEligible: true,
		FinalFiles: []FinalFile{
			{Name: "신청서*.pdf", SHA256: hashOf(signed), Size: &size, Pages: &pages},
			{Name: "big.pdf", SHA256: big, Size: &bigSize},
			{Name: "gone.pdf", SHA256: strings.Repeat("d", 64)},
		}}
	snap := &HarnessSnapshot{Entries: []HarnessEntry{entry, {ID: "other", Title: "Other", State: "running"}}}
	serveFinal(t, dir, hashOf(signed), signed)

	s.finalEvents(ctx, snap, now)
	if len(calls) != 4 || calls[0].kind != "thread" || calls[1].kind != "upload" || calls[2].kind != "post" || calls[3].kind != "thread" {
		t.Fatalf("calls %+v", calls)
	}
	if up := calls[1]; up.name != "신청서*.pdf" || string(up.data) != string(signed) || up.text != "📎 신청서\\*\\.pdf · 3쪽 · 1KB" {
		t.Fatalf("upload %+v", up)
	}
	if note := calls[2].text; !strings.Contains(note, "big\\.pdf · 12.0MB") || !strings.Contains(note, "<https://dash.test/#/hackathons/attention>") {
		t.Fatalf("note %q", note)
	}
	// gone.pdf never reached the owner: neither the opener nor the list offers the approval, and
	// the command is not accepted.
	list := calls[3]
	if !strings.Contains(list.text, "최종 PDF 3개") || !strings.Contains(list.text, "gone\\.pdf · 지금 받을 수 없음") ||
		!strings.Contains(list.text, "제출 승인은 아직") || hasApprove(list.controls) || hasApprove(calls[0].controls) || s.finalsReady(ctx, entry) {
		t.Fatalf("list %+v", list)
	}
	// Once the export lists only posted files, the approval is offered, bound to the token.
	posted := entry
	posted.FinalFiles = entry.FinalFiles[:2]
	if got := controls(posted, nil, s.finalsReady(ctx, posted)); !hasApprove(got) || got[len(got)-1].Expected != "tok" {
		t.Fatalf("controls %+v", got)
	}
	requests := fetchCalls(t, dir)
	if len(requests) != 1 || requests[0].Action != "fetch_final" || requests[0].SHA256 != hashOf(signed) || requests[0].ID != "sample" ||
		requests[0].By != "dashboard:a@example.com" || !requestUUID.MatchString(requests[0].RequestID) || requests[0].Version != 1 {
		t.Fatalf("requests %+v", requests)
	}

	// The same files again: nothing is fetched or posted.
	calls = nil
	s.finalEvents(ctx, snap, now.Add(5*time.Minute))
	if len(calls) != 0 || len(fetchCalls(t, dir)) != 1 {
		t.Fatalf("posted again %+v", calls)
	}

	// A new file whose bytes do not have its hash is refused: nothing goes out, nothing is recorded.
	swapped := []byte("%PDF-1.7\nsomething else\n")
	wrong := hashOf([]byte("%PDF-1.7\nthe recorded file\n"))
	serveFinal(t, dir, wrong, swapped)
	n := int64(len(swapped))
	snap.Entries[0].FinalFiles = append(snap.Entries[0].FinalFiles, FinalFile{Name: "b.pdf", SHA256: wrong, Size: &n})
	s.finalEvents(ctx, snap, now.Add(10*time.Minute))
	if len(calls) != 0 || len(fetchCalls(t, dir)) != 2 {
		t.Fatalf("sha mismatch posted %+v", calls)
	}

	// The failed file waits before it is fetched again, even once the VM has the right bytes.
	right := []byte("%PDF-1.7\nthe recorded file\n")
	serveFinal(t, dir, wrong, right)
	s.finalEvents(ctx, snap, now.Add(25*time.Minute))
	if len(calls) != 0 || len(fetchCalls(t, dir)) != 2 {
		t.Fatalf("retried early %+v", calls)
	}

	// After the wait only that file and a new list go out; the approved contest's list has no
	// approval button.
	snap.Entries[0].SubmitApproved = true
	s.finalEvents(ctx, snap, now.Add(45*time.Minute))
	if len(calls) != 2 || calls[0].kind != "upload" || string(calls[0].data) != string(right) || calls[1].kind != "thread" ||
		!strings.Contains(calls[1].text, finalApprovedText) {
		t.Fatalf("new file %+v", calls)
	}
	if hasApprove(calls[1].controls) {
		t.Fatal("approval button after approval")
	}
	var stored int
	if err := s.db.QueryRow(`SELECT count(*) FROM harness_finals WHERE contest_id = 'sample' AND announced = 1`).Scan(&stored); err != nil || stored != 3 {
		t.Fatalf("stored %d %v", stored, err)
	}

	// With attaching off a new file is only announced with the dashboard's link, never fetched.
	s.harness.attach = false
	more := hashOf([]byte("%PDF-1.7\nanother\n"))
	snap.Entries[0].FinalFiles = append(snap.Entries[0].FinalFiles, FinalFile{Name: "c.pdf", SHA256: more, Size: &size})
	calls = nil
	s.finalEvents(ctx, snap, now.Add(50*time.Minute))
	if len(calls) != 2 || calls[0].kind != "post" || !strings.Contains(calls[0].text, "c\\.pdf") ||
		!strings.Contains(calls[0].text, "<https://dash.test/#/hackathons/attention>") || len(fetchCalls(t, dir)) != 3 {
		t.Fatalf("attach off %+v", calls)
	}
}

func hasApprove(controls []shared.ContestControl) bool {
	for _, c := range controls {
		if c.Action == "approve_submit" {
			return true
		}
	}
	return false
}

// A final file's name may not hide its real name behind format characters.
func TestFinalNameFormatChars(t *testing.T) {
	for _, name := range []string{"a\u202egpj.pdf", "ab\u200bc.pdf", "\ufeffabc.pdf"} {
		if isFinalName(name) {
			t.Errorf("%q accepted", name)
		}
	}
	if !isFinalName("신청서 최종.pdf") {
		t.Error("plain name refused")
	}
}

// fetch_final's answer is checked as strictly as the export: a refusal carries no file, a file comes
// only with ok and must be the asked-for PDF.
func TestParseFinalReply(t *testing.T) {
	data := []byte("%PDF-1.4\nx")
	req := finalRequest{RequestID: sampleRequest, SHA256: hashOf(data)}
	good := func() map[string]any {
		return map[string]any{"version": 1, "request_id": sampleRequest, "ok": true, "code": "ok", "message": "보냅니다.", "state": "awaiting_approval",
			"file": map[string]any{"name": "a.pdf", "sha256": req.SHA256, "size": len(data), "pages": nil, "content_base64": base64.StdEncoding.EncodeToString(data)}}
	}
	if got, err := parseFinalReply(encode(t, good()), req, true); err != nil || string(got) != string(data) {
		t.Fatalf("good: %v", err)
	}
	refusal := map[string]any{"version": 1, "request_id": sampleRequest, "ok": false, "code": "stale_request", "message": "다시 받아 주세요.", "state": "awaiting_approval"}
	var fe *finalError
	if _, err := parseFinalReply(encode(t, refusal), req, false); !errors.As(err, &fe) || fe.code != "stale_request" {
		t.Fatalf("refusal: %v", err)
	}
	for name, change := range map[string]func(m map[string]any){
		"file with a refusal": func(m map[string]any) { m["ok"], m["code"] = false, "duplicate" },
		"other request":       func(m map[string]any) { m["request_id"] = "abc45678-1234-4abc-8123-123456789abc" },
		"other hash":          func(m map[string]any) { m["file"].(map[string]any)["sha256"] = strings.Repeat("e", 64) },
		"wrong size":          func(m map[string]any) { m["file"].(map[string]any)["size"] = len(data) + 1 },
		"bad base64":          func(m map[string]any) { m["file"].(map[string]any)["content_base64"] = "!!!!" },
		"not a pdf name":      func(m map[string]any) { m["file"].(map[string]any)["name"] = "a.exe" },
		"no file":             func(m map[string]any) { delete(m, "file") },
		"no state":            func(m map[string]any) { delete(m, "state") },
		"extra field":         func(m map[string]any) { m["file"].(map[string]any)["path"] = "/x" },
	} {
		m := good()
		change(m)
		if _, err := parseFinalReply(encode(t, m), req, m["ok"] == true); !errors.As(err, &fe) || fe.code != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	notPDF := []byte("<html>")
	m := good()
	file := m["file"].(map[string]any)
	file["size"], file["content_base64"], file["sha256"] = len(notPDF), base64.StdEncoding.EncodeToString(notPDF), hashOf(notPDF)
	if _, err := parseFinalReply(encode(t, m), finalRequest{RequestID: sampleRequest, SHA256: hashOf(notPDF)}, true); !errors.As(err, &fe) || fe.code != "not_pdf" {
		t.Fatalf("not pdf: %v", err)
	}
	file["sha256"] = hashOf(data)
	if _, err := parseFinalReply(encode(t, m), req, true); !errors.As(err, &fe) || fe.code != "sha_mismatch" {
		t.Fatalf("sha mismatch: %v", err)
	}
}

// The owner downloads a listed, fetchable final file through the dashboard, fetched for that
// request; other accounts see no final files and cannot download.
func TestGetFinal(t *testing.T) {
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, owner := newFakeHarness(t, false)
	finalVM(t, f.s, f.dir)
	data := []byte("%PDF-1.7\nfinal\n")
	sha := hashOf(data)
	doc := harnessFixture(t)
	addEntry(doc, finalEntry(finalItem("신청서 \"최종\".pdf", sha, len(data), 1), finalItem("big.pdf", strings.Repeat("f", 64), 16<<20, nil)))
	f.export(doc, 0)
	f.pull(0)
	serveFinal(t, f.dir, sha, data)

	path := "/api/contest-harness/finals/sample/" + sha
	// A link opened from another site, or with no fetch metadata, does not make the VM hand it out; nor does HEAD.
	for _, site := range []string{"cross-site", "same-site", "none", ""} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		owner.ServeHTTP(rec, req)
		testutil.Expect(t, rec, http.StatusForbidden)
	}
	testutil.Expect(t, testutil.Do(owner, http.MethodHead, path, ""), http.StatusMethodNotAllowed)
	if calls := fetchCalls(t, f.dir); len(calls) != 0 {
		t.Fatalf("fetched for a refused request: %+v", calls)
	}
	rec := testutil.Do(owner, http.MethodGet, path, "")
	if rec.Code != http.StatusOK || rec.Body.String() != string(data) || rec.Header().Get("Content-Type") != "application/pdf" ||
		rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment; filename*=utf-8''") {
		t.Fatalf("download = %d %v", rec.Code, rec.Header())
	}
	if view := readView(t, owner); len(view.Snapshot.Entries[3].FinalFiles) != 2 {
		t.Fatal("owner does not see the final files")
	}
	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	testutil.Expect(t, testutil.Do(other, http.MethodGet, path, ""), http.StatusForbidden)
	if view := readView(t, other); view.Snapshot.Entries[3].FinalFiles != nil {
		t.Fatal("other account sees the final files")
	}
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/contest-harness/finals/sample/"+strings.ToUpper(sha), ""), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/contest-harness/finals/sample/"+strings.Repeat("0", 64), ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/contest-harness/finals/sample/"+strings.Repeat("f", 64), ""), http.StatusNotFound)
	// A file the VM no longer hands out is a 502, not an empty download.
	serveFinal(t, f.dir, sha, []byte("%PDF-1.7\nchanged\n"))
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, path, ""), http.StatusBadGateway)
	if calls := fetchCalls(t, f.dir); len(calls) != 2 || calls[0].RequestID == calls[1].RequestID {
		t.Fatalf("requests %+v", calls)
	}
}
