package hackathons

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The final, signed PDFs of a contest waiting for the submit approval (docs/architecture.md '최종
// 파일'). The export lists them by name and sha256 (final_files); fetch_final hands out one at a
// time over the command channel. When a contest in awaiting_approval lists a sha256 the
// dashboard has not posted (harness_finals), the PDF is fetched, checked against that sha256 and
// uploaded into the contest's Discord thread, then a line names the files under the thread's
// buttons (제출 승인). The bytes are only held in memory between the fetch and the upload or
// the owner's download: never stored or logged. Each PDF is untrusted (an agent that may be
// steered made it): it is passed on as an attachment and never opened here.

const (
	// maxFetchSize is the largest file fetch_final hands out (15 MB).
	maxFetchSize = 15 << 20
	// maxFetchBase64 bounds content_base64; maxFetchOutput the whole answer.
	maxFetchBase64 = 20_971_520
	maxFetchOutput = maxFetchBase64 + 64<<10
	// fetchTimeout is the command channel's limit for one request.
	fetchTimeout = 90 * time.Second
	// discordFileLimit is the largest attachment the bot uploads (Discord's 10 MB); a larger
	// file is named with a link to the dashboard instead.
	discordFileLimit = 10 << 20
	// finalFilesBy is the Command.By of the fetches that post the files into Discord.
	finalFilesBy = "dashboard:final-files"
	// finalsLineBudget keeps the files line under the thread alert's 1950 characters, with room
	// for the thread's intro line.
	finalsLineBudget = 1800
)

// fetchable reports whether fetch_final can hand out f: the export measured it (the recorded file
// is still there) and it is at most 15 MB.
func (f HarnessFinalFile) fetchable() bool { return f.Size != nil && *f.Size <= maxFetchSize }

// finalUpload posts content with one PDF attachment named name in contest id's thread;
// shared.ErrNoContestThread when the contest has no open thread.
type finalUpload func(ctx context.Context, id, content, name string, pdf []byte) error

// SendFinalFiles makes every pull post new final PDFs into their contests' threads through
// upload, linking page (the dashboard's 확인 필요 tab) for a file that is not attached. Only with
// commands and thread alerts on: call it after SendThreadAlerts.
func (s *Server) SendFinalFiles(upload finalUpload, page string) {
	if s.CommandsEnabled() && s.harness.thread != nil {
		s.harness.upload, s.harness.finalsPage = upload, page
	}
}

// finalPDF is a fetched final file whose bytes have the requested sha256 and start with %PDF-.
type finalPDF struct {
	name string
	data []byte
}

// fetchError is a fetch_final that gave no checked file: the VM's code (stale_request, busy, …)
// or the dashboard's (timeout, invalid_response, sha_mismatch, not_pdf, harness_error).
type fetchError struct{ code string }

func (e *fetchError) Error() string { return "fetch_final: " + e.code }

// fetchFinal asks the VM for contest id's final file sha with a new request_id. One fetch runs at
// a time; the others wait for it while ctx allows.
func (s *Server) fetchFinal(ctx context.Context, id, sha, by string) (*finalPDF, error) {
	if !s.CommandsEnabled() {
		return nil, &fetchError{"harness_error"}
	}
	ch := s.commands
	select {
	case ch.fetch <- struct{}{}:
		defer func() { <-ch.fetch }()
	case <-ctx.Done():
		return nil, &fetchError{"timeout"}
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	c := Command{Version: 1, RequestID: newRequestID(), ID: id, Action: "fetch_final", SHA256: sha, By: by}
	raw, err := json.Marshal(c)
	if err != nil || !isHarnessID(id) || !harnessSHA256Re.MatchString(sha) {
		return nil, &fetchError{"bad_request"}
	}
	out, waitErr, read := s.runCommand(ctx, raw, maxFetchOutput)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, &fetchError{"timeout"}
	case !read || !commandExit(waitErr):
		return nil, &fetchError{"harness_error"}
	}
	return parseFetchFinal(out, c.RequestID, sha, waitErr == nil)
}

// parseFetchFinal checks a fetch_final answer as strictly as the other commands' and, when it
// is ok, its file: the requested sha256, a final file's name, a size up to 15 MB that the decoded
// bytes have, and bytes whose SHA-256 is sha and that start with %PDF-.
func parseFetchFinal(out []byte, requestID, sha string, exitedOK bool) (*finalPDF, error) {
	invalid := &fetchError{"invalid_response"}
	var wire struct {
		Version   int             `json:"version"`
		RequestID string          `json:"request_id"`
		OK        *bool           `json:"ok"`
		Code      string          `json:"code"`
		Message   string          `json:"message"`
		State     json.RawMessage `json:"state"`
		File      *struct {
			Name    string          `json:"name"`
			SHA256  string          `json:"sha256"`
			Size    int64           `json:"size"`
			Pages   json.RawMessage `json:"pages"`
			Content string          `json:"content_base64"`
		} `json:"file"`
	}
	if !utf8.Valid(out) || strictJSON(out, &wire) != nil || wire.Version != 1 || wire.RequestID != requestID ||
		wire.OK == nil || *wire.OK != exitedOK || wire.State == nil {
		return nil, invalid
	}
	var state *string
	if json.Unmarshal(wire.State, &state) != nil ||
		!validResult(CommandResult{Version: 1, RequestID: requestID, OK: *wire.OK, Code: wire.Code, Message: wire.Message, State: state}) ||
		(wire.Code == "ok") != (wire.File != nil) {
		return nil, invalid
	}
	if wire.Code != "ok" {
		return nil, &fetchError{wire.Code}
	}
	f := wire.File
	var pages int
	present, null, err := nullableJSON(f.Pages, &pages)
	if !isFinalName(f.Name) || f.Size < 1 || f.Size > maxFetchSize || len(f.Content) > maxFetchBase64 ||
		!present || err != nil || (!null && (pages < 1 || pages > maxFinalPages)) {
		return nil, invalid
	}
	if f.SHA256 != sha {
		return nil, &fetchError{"sha_mismatch"}
	}
	data, err := base64.StdEncoding.DecodeString(f.Content)
	if err != nil || int64(len(data)) != f.Size {
		return nil, invalid
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != sha {
		return nil, &fetchError{"sha_mismatch"}
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, &fetchError{"not_pdf"}
	}
	return &finalPDF{name: f.Name, data: data}, nil
}

// finalEvents posts the final files of snap's contests in awaiting_approval that harness_finals
// has not seen go out, and forgets the rows of contests snap no longer lists.
func (s *Server) finalEvents(ctx context.Context, snap *HarnessSnapshot, now time.Time) {
	ids := make([]string, len(snap.Entries))
	for i, e := range snap.Entries {
		ids[i] = e.ID
	}
	list, err := json.Marshal(ids)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM harness_finals WHERE contest_id NOT IN (SELECT value FROM json_each(?))`, string(list))
	}
	if err != nil {
		log.Printf("contest final files: %v", err)
		return
	}
	attention := groupedAttention(snap)
	for _, e := range snap.Entries {
		if e.State == "awaiting_approval" && len(e.FinalFiles) > 0 {
			if err := s.postFinals(ctx, e, attention[e.ID], now); err != nil {
				log.Printf("contest final files: %s: %v", e.ID, err)
			}
		}
	}
}

// postFinals uploads each file of e not posted yet, one at a time, recording each that went out
// (or that is only named: too large for Discord or not fetchable). A failed fetch or upload stops
// at that file; the next pull goes on from there. Once every file is recorded and this call
// recorded one, the thread gets the files line with e's buttons.
func (s *Server) postFinals(ctx context.Context, e HarnessEntry, attention []HarnessAttention, now time.Time) error {
	posted := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT sha256 FROM harness_finals WHERE contest_id = ?`, e.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return err
		}
		posted[sha] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	fresh := false
	for i, f := range e.FinalFiles {
		if posted[f.SHA256] {
			continue // posted before, or listed twice
		}
		if attachable(f) {
			if err := s.uploadFinal(ctx, e, attention, f, i); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO harness_finals (contest_id, sha256, posted_at) VALUES (?, ?, ?)
			ON CONFLICT DO NOTHING`, e.ID, f.SHA256, now.UnixMilli()); err != nil {
			return err
		}
		posted[f.SHA256], fresh = true, true
	}
	if !fresh {
		return nil
	}
	h := s.harness
	text, buttons := finalsText(e, h.finalsPage), controls(e, attention)
	if err := h.thread(ctx, e.ID, text, buttons, true); err != nil {
		if h.pendingThreads == nil {
			h.pendingThreads = map[string]pendingThread{}
		}
		h.pendingThreads[e.ID] = pendingThread{text: text, controls: buttons, create: true}
		return err
	}
	return nil
}

// attachable reports whether f goes into Discord as an attachment: fetchable and within Discord's limit.
func attachable(f HarnessFinalFile) bool { return f.fetchable() && *f.Size <= discordFileLimit }

// uploadFinal fetches f and uploads it into e's thread, opening the thread when it has none.
func (s *Server) uploadFinal(ctx context.Context, e HarnessEntry, attention []HarnessAttention, f HarnessFinalFile, i int) error {
	pdf, err := s.fetchFinal(ctx, e.ID, f.SHA256, finalFilesBy)
	if err != nil {
		return err
	}
	if len(pdf.data) > discordFileLimit {
		// The export's size was not the file's: it stays on the dashboard only.
		log.Printf("contest final files: %s: a file over Discord's limit was not attached", e.ID)
		return nil
	}
	content := fmt.Sprintf("📎 최종 파일 %d/%d · %s%s", i+1, len(e.FinalFiles), mdText(f.Name, maxFinalName), finalFacts(f))
	h := s.harness
	err = h.upload(ctx, e.ID, content, pdf.name, pdf.data)
	if errors.Is(err, shared.ErrNoContestThread) {
		if err = h.thread(ctx, e.ID, threadLine(e, attention), controls(e, attention), true); err == nil {
			err = h.upload(ctx, e.ID, content, pdf.name, pdf.data)
		}
	}
	return err
}

// finalFacts is " · 3쪽 · 1.2MB" for what the export knows of f.
func finalFacts(f HarnessFinalFile) string {
	out := ""
	if f.Pages != nil {
		out += " · " + strconv.Itoa(*f.Pages) + "쪽"
	}
	if f.Size != nil {
		out += " · " + sizeText(*f.Size)
	}
	return out
}

// sizeText is a byte count in MB with one decimal ("0.1MB" at least) or in KB below 100 KB.
func sizeText(n int64) string {
	if n < 100<<10 {
		return strconv.FormatInt(max(1, (n+512)>>10), 10) + "KB"
	}
	return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + "MB"
}

// finalsText is the line under which the thread's buttons go after the files: the contest, how
// many files there are and, per file, its name and facts, or why it is not attached.
func finalsText(e HarnessEntry, page string) string {
	head := entryName(e) + fmt.Sprintf(" · 최종 파일 %d개", len(e.FinalFiles))
	if e.SubmitApproved {
		head += " · 제출 승인됨, 직접 접수해 주세요"
	} else {
		head += " · 읽어 보고 제출 승인해 주세요"
	}
	lines := make([]string, len(e.FinalFiles))
	linked := false
	for i, f := range e.FinalFiles {
		line := fmt.Sprintf("%d. %s%s", i+1, mdText(f.Name, maxFinalName), finalFacts(f))
		switch {
		case !f.fetchable():
			line += " · 받을 수 없음"
		case !attachable(f):
			line += " · 10MB가 넘어 대시보드에서 받기"
			linked = true
		}
		lines[i] = line
	}
	var tail []string
	if linked && page != "" {
		tail = append(tail, "대시보드: <"+page+">")
	}
	body := harnessLines{left: finalsLineBudget - linesSize([]string{head}) - linesSize(tail)}
	body.list(lines, len(lines), "외 %d개")
	out := head
	for _, line := range append(body.lines, tail...) {
		out += "\n" + line
	}
	return out
}

// getFinalFile is GET /api/contest-harness/finals/{id}/{sha256}: the owner downloads one final PDF
// of a contest the stored snapshot shows in awaiting_approval with that file fetchable. It is
// fetched for this request and sent as an attachment, never stored or cached.
func (s *Server) getFinalFile(w http.ResponseWriter, r *http.Request, uid int64) {
	email := s.commandOwner(r.Context(), uid)
	if email == "" {
		http.Error(w, "owner required", http.StatusForbidden)
		return
	}
	id, sha := r.PathValue("id"), r.PathValue("sha256")
	if !isHarnessID(id) || !harnessSHA256Re.MatchString(sha) {
		http.Error(w, "invalid file", http.StatusBadRequest)
		return
	}
	view, err := s.readHarness(r.Context())
	if err != nil {
		shared.InternalError(w, "read contest harness", err)
		return
	}
	if !listsFinal(view.Snapshot, id, sha) {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2*fetchTimeout + 30*time.Second))
	pdf, err := s.fetchFinal(r.Context(), id, sha, "dashboard:"+email)
	if err != nil {
		log.Printf("contest final file: %s: %v", id, err)
		http.Error(w, "fetch failed", http.StatusBadGateway)
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": pdf.name})
	if disposition == "" {
		disposition = "attachment; filename=final.pdf"
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/pdf")
	hd.Set("Content-Disposition", disposition)
	hd.Set("Content-Length", strconv.Itoa(len(pdf.data)))
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox")
	_, _ = w.Write(pdf.data)
}

// listsFinal reports whether snap has contest id in awaiting_approval with a fetchable file sha.
func listsFinal(snap *HarnessSnapshotView, id, sha string) bool {
	if snap == nil {
		return false
	}
	for _, e := range snap.Entries {
		if e.ID != id || e.State != "awaiting_approval" {
			continue
		}
		for _, f := range e.FinalFiles {
			if f.SHA256 == sha && f.fetchable() {
				return true
			}
		}
	}
	return false
}
