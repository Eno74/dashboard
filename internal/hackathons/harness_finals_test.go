package hackathons

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

const testAttentionPage = "https://dash.test/#/hackathons/attention"

func finalFile(name, sha string, size, pages any) map[string]any {
	return map[string]any{"name": name, "sha256": sha, "size": size, "pages": pages}
}

func shaOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// awaitingEntry is the fixture's data-challenge (awaiting_approval) of doc.
func awaitingEntry(doc map[string]any) map[string]any {
	return doc["entries"].([]any)[2].(map[string]any)
}

func TestHarnessExportFinalFiles(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	doc := harnessFixture(t)
	e := awaitingEntry(doc)
	// ach said nothing usable: an empty token is the contract's, not a broken export.
	e["request_token"], e["approval_eligible"], e["approved"] = "", false, true
	e["final_files"] = []any{finalFile("신청서 (서명).PDF", a, 26303, 2), finalFile("big.pdf", b, 20<<20, nil), finalFile("gone.pdf", c, nil, nil)}
	snap, fail := parseHarnessExport(encode(t, doc))
	if fail != nil {
		t.Fatalf("refused: %s", fail.code)
	}
	got := snap.Entries[2]
	if !got.SubmitApproved || got.RequestToken != "" || len(got.FinalFiles) != 3 {
		t.Fatalf("entry = %+v", got)
	}
	if f := got.FinalFiles[0]; f.Name != "신청서 (서명).PDF" || f.SHA256 != a || *f.Size != 26303 || *f.Pages != 2 || !f.fetchable() {
		t.Fatalf("first file = %+v", f)
	}
	if got.FinalFiles[1].fetchable() || got.FinalFiles[2].fetchable() || got.FinalFiles[2].Size != nil {
		t.Fatalf("big or gone file fetchable: %+v", got.FinalFiles[1:])
	}

	for _, tc := range []struct {
		name   string
		change func(e map[string]any)
		want   string
	}{
		{"files on another state", func(e map[string]any) { e["state"] = "running"; delete(e, "approved") }, "invalid:entries[2].final_files"},
		{"21 files", func(e map[string]any) {
			files := make([]any, 21)
			for i := range files {
				files[i] = finalFile(fmt.Sprintf("f%d.pdf", i), a, 1, nil)
			}
			e["final_files"] = files
		}, "invalid:entries[2].final_files"},
		{"not a pdf name", func(e map[string]any) { e["final_files"] = []any{finalFile("form.hwpx", a, 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"path in the name", func(e map[string]any) { e["final_files"] = []any{finalFile("../x.pdf", a, 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"backslash in the name", func(e map[string]any) { e["final_files"] = []any{finalFile(`a\b.pdf`, a, 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"spaced name", func(e map[string]any) { e["final_files"] = []any{finalFile(" x.pdf", a, 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"bidi override", func(e map[string]any) { e["final_files"] = []any{finalFile("x\u202Efdp.pdf", a, 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"name too long", func(e map[string]any) {
			e["final_files"] = []any{finalFile(strings.Repeat("가", 197)+".pdf", a, 1, nil)}
		}, "invalid:entries[2].final_files[0]"},
		{"upper-case hash", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", strings.ToUpper(a), 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"short hash", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a[:63], 1, nil)} }, "invalid:entries[2].final_files[0]"},
		{"zero size", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, 0, nil)} }, "invalid:entries[2].final_files[0]"},
		{"fractional size", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, 1.5, nil)} }, "invalid:entries[2].final_files[0]"},
		{"size as text", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, "1", nil)} }, "invalid:entries[2].final_files[0]"},
		{"pages without size", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, nil, 3)} }, "invalid:entries[2].final_files[0]"},
		{"pages of an unfetchable file", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, 16<<20, 3)} }, "invalid:entries[2].final_files[0]"},
		{"zero pages", func(e map[string]any) { e["final_files"] = []any{finalFile("x.pdf", a, 10, 0)} }, "invalid:entries[2].final_files[0]"},
		{"pages left out", func(e map[string]any) {
			e["final_files"] = []any{map[string]any{"name": "x.pdf", "sha256": a, "size": 1}}
		}, "invalid:entries[2].final_files[0]"},
		{"unknown key", func(e map[string]any) {
			f := finalFile("x.pdf", a, 1, nil)
			f["path"] = ".private/approved/x.pdf"
			e["final_files"] = []any{f}
		}, "invalid:entries[2].final_files[0]"},
		{"approved on another state", func(e map[string]any) { delete(e, "final_files"); e["state"] = "running" }, "invalid:entries[2].approved"},
		{"approved as text", func(e map[string]any) { e["approved"] = "yes" }, "invalid:entries[2].shape"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := harnessFixture(t)
			e := awaitingEntry(doc)
			e["approved"], e["final_files"] = false, []any{finalFile("x.pdf", a, 1, nil)}
			tc.change(e)
			if _, fail := parseHarnessExport(encode(t, doc)); fail == nil || fail.code != tc.want {
				t.Fatalf("fail = %v, want %s", fail, tc.want)
			}
		})
	}
}

type finalsUpload struct {
	id, content, name string
	data              []byte
}

type finalsAlert struct {
	id, text string
	controls []shared.ContestControl
}

// finalsHarness is a fake harness whose ssh answers the export to contest-export and the
// contents of fetch.json (REQ replaced by the request's request_id) to contest-command, appending
// each command request to calls; its threads and uploads are recorded.
type finalsHarness struct {
	*fakeHarness
	owner   http.Handler
	alerts  []finalsAlert
	uploads []finalsUpload
}

func newFinalsHarness(t *testing.T) *finalsHarness {
	t.Helper()
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, owner := newFakeHarness(t, false)
	script := fmt.Sprintf(`#!/bin/sh
for a; do last=$a; done
case "$last" in
contest-command@*)
  req=$(cat)
  printf '%%s\n' "$req" >> '%[1]s/calls'
  id=$(printf '%%s' "$req" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
  sed "s/REQ/$id/" '%[1]s/fetch.json'
  exit $(cat '%[1]s/fetch_exit')
  ;;
esac
cat '%[1]s/out.json'
exit $(cat '%[1]s/exit')
`, f.dir)
	if err := os.WriteFile(f.s.harness.command, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fh := &finalsHarness{fakeHarness: f, owner: owner}
	f.s.SendThreadAlerts(func(_ context.Context, id, text string, controls []shared.ContestControl, _ bool) error {
		fh.alerts = append(fh.alerts, finalsAlert{id, text, controls})
		return nil
	}, func(context.Context, string, string, bool) error { return nil })
	f.s.SendFinalFiles(func(_ context.Context, id, content, name string, pdf []byte) error {
		fh.uploads = append(fh.uploads, finalsUpload{id, content, name, bytes.Clone(pdf)})
		return nil
	}, testAttentionPage)
	return fh
}

// answer makes fetch_final hand out data under sha (which need not be data's).
func (f *finalsHarness) answer(name, sha string, data []byte) {
	f.t.Helper()
	body := map[string]any{"version": 1, "request_id": "REQ", "ok": true, "code": "ok", "message": "파일을 보냈습니다.", "state": "awaiting_approval",
		"file": map[string]any{"name": name, "sha256": sha, "size": len(data), "pages": 2, "content_base64": base64.StdEncoding.EncodeToString(data)}}
	f.reply(body, 0)
}

func (f *finalsHarness) reply(body map[string]any, exit int) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "fetch.json"), encode(f.t, body), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "fetch_exit"), []byte(fmt.Sprint(exit)), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// calls are the command requests the fake VM received.
func (f *finalsHarness) calls() []Command {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	var out []Command
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c Command
		if err := strictJSON([]byte(line), &c); err != nil {
			f.t.Fatalf("request %q: %v", line, err)
		}
		out = append(out, c)
	}
	return out
}

// finalsAlerts are the thread alerts that listed final files.
func (f *finalsHarness) finalsAlerts() []finalsAlert {
	var out []finalsAlert
	for _, a := range f.alerts {
		if strings.Contains(a.text, "최종 파일") {
			out = append(out, a)
		}
	}
	return out
}

func (f *finalsHarness) postedRows() int {
	f.t.Helper()
	var n int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM harness_finals`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

var testPDF = []byte("%PDF-1.7\n서명본\n%%EOF\n")

// finalsDoc is the fixture with data-challenge waiting for approval with files: the signed form,
// one over Discord's limit and one the export could not measure.
func finalsDoc(t *testing.T, files ...any) map[string]any {
	doc := harnessFixture(t)
	e := awaitingEntry(doc)
	e["request_token"], e["approval_eligible"], e["approved"] = "tok", true, false
	e["final_files"] = files
	return doc
}

// A contest's final files go to its thread once: the PDF is fetched, checked and uploaded, the
// large and unmeasured ones are only named, and the line under the buttons lists all of them.
func TestFinalFilesPosted(t *testing.T) {
	f := newFinalsHarness(t)
	signed := shaOf(testPDF)
	big, gone := strings.Repeat("b", 64), strings.Repeat("c", 64)
	f.export(finalsDoc(t, finalFile("신청서.pdf", signed, len(testPDF), 2), finalFile("발표 자료.pdf", big, 12<<20, 30), finalFile("gone.pdf", gone, nil, nil)), 0)

	// The VM hands out other bytes under the requested hash: refused, nothing posted or recorded.
	f.answer("신청서.pdf", signed, []byte("%PDF-1.7\n바뀐 내용\n"))
	f.pull(0)
	if len(f.uploads) != 0 || len(f.finalsAlerts()) != 0 || f.postedRows() != 0 {
		t.Fatalf("mismatched file went out: %d uploads, %d alerts, %d rows", len(f.uploads), len(f.finalsAlerts()), f.postedRows())
	}

	// The right bytes: uploaded, then the files line with the 제출 승인 button.
	f.answer("신청서.pdf", signed, testPDF)
	f.pull(0)
	if len(f.uploads) != 1 {
		t.Fatalf("%d uploads", len(f.uploads))
	}
	up := f.uploads[0]
	if up.id != "data-challenge" || up.name != "신청서.pdf" || !bytes.Equal(up.data, testPDF) || !strings.Contains(up.content, "최종 파일 1/3 · 신청서\\.pdf · 2쪽") {
		t.Fatalf("upload = %+v", up)
	}
	alerts := f.finalsAlerts()
	if len(alerts) != 1 {
		t.Fatalf("%d files lines", len(alerts))
	}
	text := alerts[0].text
	for _, want := range []string{"최종 파일 3개", "1. 신청서\\.pdf · 2쪽", "발표 자료\\.pdf · 30쪽 · 12.0MB · 10MB가 넘어 대시보드에서 받기",
		"gone\\.pdf · 받을 수 없음", "<" + testAttentionPage + ">"} {
		if !strings.Contains(text, want) {
			t.Fatalf("files line lacks %q:\n%s", want, text)
		}
	}
	approve := false
	for _, c := range alerts[0].controls {
		approve = approve || (c.Action == "approve_submit" && c.Expected == "tok")
	}
	if !approve {
		t.Fatalf("no 제출 승인 button: %+v", alerts[0].controls)
	}
	calls := f.calls()
	if len(calls) != 2 || calls[0].RequestID == calls[1].RequestID {
		t.Fatalf("calls = %+v", calls)
	}
	for _, c := range calls {
		if c.Version != 1 || c.Action != "fetch_final" || c.ID != "data-challenge" || c.SHA256 != signed || c.By != finalFilesBy || !requestUUID.MatchString(c.RequestID) {
			t.Fatalf("request = %+v", c)
		}
	}
	if f.postedRows() != 3 {
		t.Fatalf("%d rows", f.postedRows())
	}

	// The same hashes again: no fetch, no upload, no line.
	f.pull(0)
	if len(f.uploads) != 1 || len(f.finalsAlerts()) != 1 || len(f.calls()) != 2 {
		t.Fatalf("posted again: %d uploads, %d lines, %d fetches", len(f.uploads), len(f.finalsAlerts()), len(f.calls()))
	}

	// The session records a new file: only it is fetched and uploaded.
	newer := append(bytes.Clone(testPDF), "2판\n"...)
	f.export(finalsDoc(t, finalFile("신청서.pdf", signed, len(testPDF), 2), finalFile("신청서.pdf", shaOf(newer), len(newer), 3)), 0)
	f.answer("신청서.pdf", shaOf(newer), newer)
	f.pull(0)
	if len(f.uploads) != 2 || !bytes.Equal(f.uploads[1].data, newer) || len(f.calls()) != 3 || len(f.finalsAlerts()) != 2 {
		t.Fatalf("new file: %d uploads, %d fetches, %d lines", len(f.uploads), len(f.calls()), len(f.finalsAlerts()))
	}

	// Once the contest leaves the snapshot its hashes are forgotten.
	doc := harnessFixture(t)
	doc["entries"] = doc["entries"].([]any)[:2]
	f.export(doc, 0)
	f.pull(0)
	if f.postedRows() != 0 {
		t.Fatalf("%d rows kept", f.postedRows())
	}
}

// The owner downloads a listed file, fetched for the request; nobody else can, and an unlisted
// or unchecked file is not served.
func TestFinalFileDownload(t *testing.T) {
	f := newFinalsHarness(t)
	signed, gone := shaOf(testPDF), strings.Repeat("c", 64)
	f.export(finalsDoc(t, finalFile("신청서 (서명).pdf", signed, len(testPDF), 2), finalFile("gone.pdf", gone, nil, nil)), 0)
	f.s.harness.upload = nil // only the page here
	f.pull(0)
	path := "/api/contest-harness/finals/data-challenge/" + signed

	f.answer("신청서 (서명).pdf", signed, testPDF)
	rec := testutil.Do(f.owner, http.MethodGet, path, "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), testPDF) {
		t.Fatalf("GET = %d", rec.Code)
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/pdf" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Disposition") != "attachment; filename*=utf-8''%EC%8B%A0%EC%B2%AD%EC%84%9C%20%28%EC%84%9C%EB%AA%85%29.pdf" {
		t.Fatalf("headers = %v", h)
	}

	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	testutil.Expect(t, testutil.Do(other, http.MethodGet, path, ""), http.StatusForbidden)
	if e := readView(t, other).Snapshot.Entries[2]; e.FinalFiles != nil {
		t.Fatalf("other account sees files %+v", e.FinalFiles)
	}
	if e := readView(t, f.owner).Snapshot.Entries[2]; len(e.FinalFiles) != 2 {
		t.Fatalf("owner sees files %+v", e.FinalFiles)
	}
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/contest-harness/finals/data-challenge/"+strings.Repeat("d", 64), ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/contest-harness/finals/data-challenge/"+gone, ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/contest-harness/finals/idea-contest/"+signed, ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/contest-harness/finals/data-challenge/"+strings.ToUpper(signed), ""), http.StatusBadRequest)

	// Bytes that are not the requested file, and a refusal, are not served.
	f.answer("신청서 (서명).pdf", signed, []byte("%PDF-1.7\n다른 파일\n"))
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, path, ""), http.StatusBadGateway)
	f.reply(map[string]any{"version": 1, "request_id": "REQ", "ok": false, "code": "stale_request", "message": "파일이 바뀌었습니다.", "state": "awaiting_approval"}, 1)
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, path, ""), http.StatusBadGateway)
}

// Only a well-formed ok answer with the requested, intact PDF gives a file.
func TestParseFetchFinal(t *testing.T) {
	const req = sampleRequest
	sha := shaOf(testPDF)
	answer := func(change func(m, file map[string]any)) []byte {
		file := map[string]any{"name": "a.pdf", "sha256": sha, "size": len(testPDF), "pages": nil, "content_base64": base64.StdEncoding.EncodeToString(testPDF)}
		m := map[string]any{"version": 1, "request_id": req, "ok": true, "code": "ok", "message": "보냈습니다.", "state": "awaiting_approval", "file": file}
		change(m, file)
		raw, _ := json.Marshal(m)
		return raw
	}
	pdf, err := parseFetchFinal(answer(func(map[string]any, map[string]any) {}), req, sha, true)
	if err != nil || pdf.name != "a.pdf" || !bytes.Equal(pdf.data, testPDF) {
		t.Fatalf("pdf = %+v, %v", pdf, err)
	}
	notPDF := []byte("<html>")
	for _, tc := range []struct {
		name   string
		change func(m, file map[string]any)
		ok     bool
		want   string
	}{
		{"other hash asked", func(_, f map[string]any) { f["sha256"] = strings.Repeat("e", 64) }, true, "sha_mismatch"},
		{"bytes of another file", func(_, f map[string]any) {
			other := []byte("%PDF-1.7\nother!!!\n")
			f["size"], f["content_base64"] = len(other), base64.StdEncoding.EncodeToString(other)
		}, true, "sha_mismatch"},
		{"size not the bytes'", func(_, f map[string]any) { f["size"] = len(testPDF) + 1 }, true, "invalid_response"},
		{"not a pdf", func(_, f map[string]any) {
			f["sha256"], f["size"], f["content_base64"] = shaOf(notPDF), len(notPDF), base64.StdEncoding.EncodeToString(notPDF)
		}, true, "not_pdf"},
		{"bad base64", func(_, f map[string]any) { f["content_base64"] = "!!!" }, true, "invalid_response"},
		{"bad name", func(_, f map[string]any) { f["name"] = "a.exe" }, true, "invalid_response"},
		{"too large", func(_, f map[string]any) { f["size"] = maxFetchSize + 1 }, true, "invalid_response"},
		{"ok without file", func(m, _ map[string]any) { delete(m, "file") }, true, "invalid_response"},
		{"refusal with file", func(m, _ map[string]any) { m["ok"], m["code"] = false, "stale_request" }, false, "invalid_response"},
		{"refusal", func(m, _ map[string]any) { m["ok"], m["code"] = false, "busy"; delete(m, "file") }, false, "busy"},
		{"duplicate", func(m, _ map[string]any) { m["ok"], m["code"] = false, "duplicate"; delete(m, "file") }, false, "duplicate"},
		{"ok with failing exit", func(map[string]any, map[string]any) {}, false, "invalid_response"},
		{"other request", func(m, _ map[string]any) { m["request_id"] = "abc45678-1234-4abc-8123-123456789abc" }, true, "invalid_response"},
		{"unknown key", func(m, _ map[string]any) { m["extra"] = 1 }, true, "invalid_response"},
		{"state left out", func(m, _ map[string]any) { delete(m, "state") }, true, "invalid_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ask := sha
			if tc.want == "not_pdf" {
				ask = shaOf(notPDF) // the VM's own check missed it: the dashboard's still holds
			}
			_, err := parseFetchFinal(answer(tc.change), req, ask, tc.ok)
			if fe, ok := err.(*fetchError); !ok || fe.code != tc.want {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
		})
	}
}

// The command endpoint does not take fetch_final or a hash: files come only through the download.
func TestCommandRefusesFetchFinal(t *testing.T) {
	sha := strings.Repeat("a", 64)
	for _, c := range []Command{
		{RequestID: sampleRequest, ID: "contest", Action: "fetch_final", SHA256: sha},
		{RequestID: sampleRequest, ID: "contest", Action: "answer", Text: "ok", SHA256: sha},
	} {
		if validCommand(c) {
			t.Fatalf("accepted %+v", c)
		}
	}
}
