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
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The final, signed PDFs of a contest waiting for the owner's submit approval (docs/architecture.md
// '최종 파일'). The export lists them (final_files: name, sha256, size, pages); the command
// channel's fetch_final hands one out, which the VM hashed again. The dashboard checks it once more
// and then only passes it on: as an attachment in the contest's Discord thread, or to the owner's
// browser on the attention tab. The bytes stay in memory for that one hand-over and are never
// written to the database, a file or a log; harness_finals remembers only which hashes went out.
// The PDF is an agent's work and untrusted: nothing here opens or renders it.

const (
	// maxFinalFile is the most bytes of a file fetch_final hands out (15 MiB).
	maxFinalFile = 15 << 20
	// maxFinalBase64 is that file in standard base64.
	maxFinalBase64 = (maxFinalFile + 2) / 3 * 4
	// maxFinalReply bounds fetch_final's whole answer: the file and the usual fields.
	maxFinalReply = maxFinalBase64 + 64<<10
	// maxFinalSize bounds an export size, which may be a file too large to fetch.
	maxFinalSize = 1 << 40
	maxFinalName = 200
	// maxFinalPages bounds a page count, as the VM does.
	maxFinalPages = 100_000
	// maxDiscordFile is the largest file attached in Discord; a larger one gets a note with the
	// dashboard's link instead (Discord takes 10 MiB from a bot).
	maxDiscordFile = 10_000_000
	// finalsPerPull is how many files one pull posts, so a long list does not hold up the pulls.
	finalsPerPull = 4
	// finalsBudget bounds the whole of a pull's final-file work (fetches and uploads).
	finalsBudget = 3 * time.Minute
	// finalRetryAfter is how long a file whose fetch or post failed waits before it is tried again.
	finalRetryAfter = 30 * time.Minute
	// finalLock serialises fetches in the command channel: one at a time, whoever asks.
	finalLock = ":fetch_final"

	finalApprovedText = "✅ 제출 승인됨"
)

// FinalFile is one final PDF of an awaiting_approval contest, as the export lists it: its name
// (untrusted text ending in .pdf), its recorded SHA-256, its size when the file still matches the
// record (nil otherwise; over maxFinalFile it cannot be fetched) and its page count when known.
type FinalFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   *int64 `json:"size"`
	Pages  *int   `json:"pages"`
}

// fetchable reports whether fetch_final hands f out.
func (f FinalFile) fetchable() bool { return f.Size != nil && *f.Size <= maxFinalFile }

// threadFile posts content with one PDF attached in a contest's thread; shared.ErrNoContestThread
// without a thread, shared.ErrContestFileTooLarge when Discord refuses the file's size.
type threadFile func(ctx context.Context, id, content, name string, data []byte) error

// SendThreadFiles makes every pull tell each contest's thread about the final PDFs of contests
// waiting for the submit approval. With attach (DISCORD_CONTEST_FINAL_ATTACH=1, for an owner-only
// channel) a file up to 10 MB is fetched and attached through upload; otherwise, and for a larger
// file, a note links page (the dashboard's attention tab) where the owner downloads it. Only with
// commands, thread alerts and replies on and the owner known (fetch_final is the owner's request).
func (s *Server) SendThreadFiles(upload threadFile, page string, attach bool) {
	if s.CommandsEnabled() && s.owner != "" {
		s.harness.upload, s.harness.finalsPage, s.harness.attach = upload, page, attach
	}
}

// parseFinalFiles reads the export's final_files: at most 20 of {name, sha256, size, pages}, every
// field present, name 5 to 200 characters of one line ending in .pdf, sha256 64 lowercase hex
// digits, size null or 0 to 1 TiB, pages null or 1 to 100000. The same hash may be listed twice.
func parseFinalFiles(raw json.RawMessage) ([]FinalFile, bool) {
	var items []json.RawMessage
	if strictJSON(raw, &items) != nil || items == nil || len(items) > maxHarnessItems {
		return nil, false
	}
	files := make([]FinalFile, 0, len(items))
	for _, item := range items {
		var in struct {
			Name   *string         `json:"name"`
			SHA256 *string         `json:"sha256"`
			Size   json.RawMessage `json:"size"`
			Pages  json.RawMessage `json:"pages"`
		}
		if strictJSON(item, &in) != nil || in.Name == nil || !isFinalName(*in.Name) || in.SHA256 == nil || !harnessHashRe.MatchString(*in.SHA256) {
			return nil, false
		}
		f := FinalFile{Name: *in.Name, SHA256: *in.SHA256}
		var size int64
		var pages int
		present, null, err := nullableJSON(in.Size, &size)
		if !present || err != nil || (!null && (size < 0 || size > maxFinalSize)) {
			return nil, false
		}
		if !null {
			f.Size = &size
		}
		present, null, err = nullableJSON(in.Pages, &pages)
		if !present || err != nil || (!null && !validPages(pages)) {
			return nil, false
		}
		if !null {
			f.Pages = &pages
		}
		files = append(files, f)
	}
	return files, true
}

// isFinalName reports whether name is 5 to 200 characters of one line ending in .pdf, with no
// control or format (Cf: bidirectional marks, zero-width characters) characters that could make it
// read as another file's name.
func isFinalName(name string) bool {
	if !harnessText(name, 5, maxFinalName, false) || !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		return false
	}
	for _, r := range name {
		if unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func validPages(n int) bool { return n >= 1 && n <= maxFinalPages }

// finalRequest is fetch_final on the command channel.
type finalRequest struct {
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Action    string `json:"action"`
	SHA256    string `json:"sha256"`
	By        string `json:"by"`
}

// finalError is a fetch that gave no file. code is the VM's refusal code (validResult's set) or
// one of the dashboard's: busy, timeout, unavailable, invalid, sha_mismatch, not_pdf.
type finalError struct{ code string }

func (e *finalError) Error() string { return "fetch_final: " + e.code }

// fetchFinal asks the VM for contest id's final file with hash sha on by's behalf (a fresh
// request_id each time: a repeated one never hands the file out again) and returns its bytes
// once they have that hash, start with %PDF- and fit maxFinalFile.
func (s *Server) fetchFinal(ctx context.Context, id, sha, by string) ([]byte, error) {
	ch := s.commands
	ch.mu.Lock()
	if ch.active[finalLock] {
		ch.mu.Unlock()
		return nil, &finalError{"busy"}
	}
	ch.active[finalLock] = true
	ch.mu.Unlock()
	defer func() { ch.mu.Lock(); delete(ch.active, finalLock); ch.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req := finalRequest{Version: 1, RequestID: newRequestID(), ID: id, Action: "fetch_final", SHA256: sha, By: by}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, exitOK, ok := s.runCommand(ctx, raw, maxFinalReply)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, &finalError{"timeout"}
	case !ok:
		return nil, &finalError{"unavailable"}
	}
	return parseFinalReply(out, req, exitOK)
}

// parseFinalReply checks fetch_final's answer to req: the command result's fields as for every
// command, a file exactly when the code is ok, and that file's name, hash, size and pages.
func parseFinalReply(out []byte, req finalRequest, exitOK bool) ([]byte, error) {
	invalid := &finalError{"invalid"}
	var in struct {
		Version   *int            `json:"version"`
		RequestID *string         `json:"request_id"`
		OK        *bool           `json:"ok"`
		Code      *string         `json:"code"`
		Message   *string         `json:"message"`
		State     json.RawMessage `json:"state"`
		File      *struct {
			Name    *string         `json:"name"`
			SHA256  *string         `json:"sha256"`
			Size    *int64          `json:"size"`
			Pages   json.RawMessage `json:"pages"`
			Content *string         `json:"content_base64"`
		} `json:"file"`
	}
	if !utf8.Valid(out) || strictJSON(out, &in) != nil || in.Version == nil || *in.Version != 1 || in.RequestID == nil ||
		*in.RequestID != req.RequestID || in.OK == nil || *in.OK != exitOK || in.Code == nil || in.Message == nil {
		return nil, invalid
	}
	var state *string
	if present, _, err := nullableJSON(in.State, &state); !present || err != nil ||
		!validResult(CommandResult{OK: *in.OK, Code: *in.Code, Message: *in.Message, State: state}) {
		return nil, invalid
	}
	if *in.Code != "ok" {
		if in.File != nil {
			return nil, invalid
		}
		return nil, &finalError{*in.Code}
	}
	f := in.File
	if f == nil || f.Name == nil || !isFinalName(*f.Name) || f.SHA256 == nil || *f.SHA256 != req.SHA256 || f.Size == nil ||
		*f.Size < 0 || *f.Size > maxFinalFile || f.Content == nil || len(*f.Content) > maxFinalBase64 {
		return nil, invalid
	}
	var pages int
	if present, null, err := nullableJSON(f.Pages, &pages); !present || err != nil || (!null && !validPages(pages)) {
		return nil, invalid
	}
	data, err := base64.StdEncoding.Strict().DecodeString(*f.Content)
	if err != nil || int64(len(data)) != *f.Size {
		return nil, invalid
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != req.SHA256 {
		return nil, &finalError{"sha_mismatch"}
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, &finalError{"not_pdf"}
	}
	return data, nil
}

// finalEvents posts, for every contest waiting for the submit approval, the final files whose hash
// harness_finals has not seen go out, each in its own message (attached, or a note with the
// dashboard's link), and then one message listing all of them with the contest's buttons. At most
// finalsPerPull files and finalsBudget per pull; a file whose fetch or post failed waits
// finalRetryAfter, and its contest with it. Rows of contests snap no longer lists are forgotten.
func (s *Server) finalEvents(ctx context.Context, snap *HarnessSnapshot, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, finalsBudget)
	defer cancel()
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
	h := s.harness
	if h.finalRetry == nil {
		h.finalRetry = map[string]time.Time{}
	}
	for key, at := range h.finalRetry {
		if !now.Before(at) {
			delete(h.finalRetry, key)
		}
	}
	attention := groupedAttention(snap)
	budget := finalsPerPull
	for _, e := range snap.Entries {
		if e.State == "awaiting_approval" && len(e.FinalFiles) > 0 && ctx.Err() == nil {
			if err := s.postFinals(ctx, e, attention[e.ID], &budget, now); err != nil {
				log.Printf("contest final files: %v", err)
			}
		}
	}
}

// postedFinals are the hashes of e's contest in harness_finals, each with whether its list went out.
func (s *Server) postedFinals(ctx context.Context, id string) (map[string]bool, error) {
	posted := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT sha256, announced FROM harness_finals WHERE contest_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		var announced bool
		if err := rows.Scan(&sha, &announced); err != nil {
			return nil, err
		}
		posted[sha] = announced
	}
	return posted, rows.Err()
}

// finalsReady reports whether every final file e lists went to the owner in its thread (attached,
// or as a note linking the dashboard's download, which checks the hash). A file the export cannot
// hand out (size null), one that failed the hash or PDF check and one not posted yet have no row
// in harness_finals, so until then the approval button is not offered (controls) nor accepted.
// Without thread files (no contest bot) only the dashboard shows them: every file must then be
// one the export hands out.
func (s *Server) finalsReady(ctx context.Context, e HarnessEntry) bool {
	if len(e.FinalFiles) == 0 {
		return true
	}
	if s.harness == nil || s.harness.upload == nil || s.harness.post == nil || s.harness.thread == nil {
		for _, f := range e.FinalFiles {
			if f.Size == nil {
				return false
			}
		}
		return true
	}
	posted, err := s.postedFinals(ctx, e.ID)
	if err != nil {
		log.Printf("contest final files: %v", err)
		return false
	}
	for _, f := range e.FinalFiles {
		if _, ok := posted[f.SHA256]; !ok {
			return false
		}
	}
	return true
}

// postFinals posts what is left of e's final files and then their list.
func (s *Server) postFinals(ctx context.Context, e HarnessEntry, attention []HarnessAttention, budget *int, now time.Time) error {
	posted, err := s.postedFinals(ctx, e.ID)
	if err != nil {
		return err
	}
	var todo []FinalFile
	unannounced := false
	seen := map[string]bool{}
	for _, f := range e.FinalFiles {
		announced, sent := posted[f.SHA256]
		switch {
		case seen[f.SHA256] || f.Size == nil: // listed twice, or not the recorded file now: nothing to post
		case !sent:
			todo = append(todo, f)
		case !announced:
			unannounced = true
		}
		seen[f.SHA256] = true
	}
	if len(todo) == 0 && !unannounced {
		return nil
	}
	h := s.harness
	for _, f := range todo {
		key := e.ID + "/" + f.SHA256
		if *budget == 0 || now.Before(h.finalRetry[key]) {
			return nil
		}
		*budget--
		if err := s.postFinal(ctx, e, attention, f); err != nil {
			if ctx.Err() == nil {
				h.finalRetry[key] = now.Add(finalRetryAfter)
			}
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO harness_finals (contest_id, sha256, announced, posted_at) VALUES (?, ?, 0, ?)
			ON CONFLICT DO NOTHING`, e.ID, f.SHA256, now.UnixMilli()); err != nil {
			return err
		}
	}
	ready := s.finalsReady(ctx, e)
	if err := h.thread(ctx, e.ID, finalsText(e, h.finalsPage, ready), controls(e, attention, ready), true); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE harness_finals SET announced = 1 WHERE contest_id = ?`, e.ID)
	return err
}

// postFinal posts one file in e's thread: attached when attaching is on and it fits Discord, else
// a note with the dashboard's link. The bytes are dropped when the upload returns.
func (s *Server) postFinal(ctx context.Context, e HarnessEntry, attention []HarnessAttention, f FinalFile) error {
	h := s.harness
	note := func(tooLarge bool) error {
		return h.inThread(ctx, e, attention, func() error { return h.post(ctx, e.ID, finalNote(f, h.finalsPage, tooLarge)) })
	}
	if !h.attach {
		return note(false)
	}
	if *f.Size > maxDiscordFile {
		return note(true)
	}
	data, err := s.fetchFinal(ctx, e.ID, f.SHA256, "dashboard:"+s.owner)
	if err != nil {
		return err
	}
	if len(data) > maxDiscordFile {
		return note(true)
	}
	err = h.inThread(ctx, e, attention, func() error { return h.upload(ctx, e.ID, "📎 "+finalFileText(f), f.Name, data) })
	if errors.Is(err, shared.ErrContestFileTooLarge) {
		return note(true)
	}
	return err
}

// inThread runs send, and when the contest has no thread opens one as an alert does (without the
// approval button: the files are not all posted yet) and runs it again.
func (h *harnessPuller) inThread(ctx context.Context, e HarnessEntry, attention []HarnessAttention, send func() error) error {
	err := send()
	if errors.Is(err, shared.ErrNoContestThread) {
		if err = h.thread(ctx, e.ID, threadLine(e, attention), controls(e, attention, false), true); err == nil {
			err = send()
		}
	}
	return err
}

// finalFileText is a file's name (escaped, cut) with its page count and size, as known.
func finalFileText(f FinalFile) string {
	text := mdText(f.Name, 100)
	if f.Pages != nil {
		text += fmt.Sprintf(" · %d쪽", *f.Pages)
	}
	if f.Size != nil {
		text += " · " + finalSizeText(*f.Size)
	}
	return text
}

func finalSizeText(size int64) string {
	if size < 1_000_000 {
		return strconv.FormatInt((size+999)/1000, 10) + "KB"
	}
	return strconv.FormatFloat(float64(size)/1e6, 'f', 1, 64) + "MB"
}

// finalNote stands in for a file not attached: attaching is off, or it is too large for Discord.
func finalNote(f FinalFile, page string, tooLarge bool) string {
	text := "📎 " + finalFileText(f) + "\n대시보드 확인 필요 탭에서 받아 열어 보세요."
	if tooLarge {
		text = "📎 " + finalFileText(f) + "\n디스코드 첨부 한도(10MB)보다 커서 대시보드 확인 필요 탭에서 받아 주세요."
	}
	if page != "" {
		text += "\n<" + page + ">"
	}
	return text
}

// finalsText lists e's final files, within the alert's budget, for the message that carries the
// contest's buttons; ready says whether they include the approval (finalsReady).
func finalsText(e HarnessEntry, page string, ready bool) string {
	head := []string{fmt.Sprintf("📄 **최종 PDF %d개** · %s", len(e.FinalFiles), entryName(e))}
	var tail []string
	switch {
	case e.SubmitApproved:
		tail = append(tail, finalApprovedText+": 이 파일을 직접 접수하세요.")
	case ready:
		tail = append(tail, "위 파일을 열어 확인한 뒤 제출 승인을 눌러 주세요. 승인한 파일을 직접 접수합니다.")
	default:
		tail = append(tail, "받을 수 없는 파일이 있어 제출 승인은 아직 할 수 없어요.")
	}
	if page != "" {
		tail = append(tail, "대시보드: <"+page+">")
	}
	body := harnessLines{left: maxHarnessMessage - linesSize(head) - linesSize(tail)}
	lines := make([]string, len(e.FinalFiles))
	for i, f := range e.FinalFiles {
		lines[i] = "• " + finalFileText(f)
		if f.Size == nil {
			lines[i] += " · 지금 받을 수 없음"
		}
	}
	body.list(lines, len(lines), "… 외 %d개")
	return strings.Join(append(append(head, body.lines...), tail...), "\n")
}

// getFinal hands the owner one final file of an awaiting_approval contest of the stored snapshot,
// fetched from the VM for this request and not kept: 405 for HEAD (each request opens ssh), 403
// unless the browser marks it Sec-Fetch-Site: same-origin (a link clicked on the dashboard, not
// a cross-site navigation that would make the VM hand the file out), for anyone but the owner or
// with commands off, 400 for a malformed id or hash, 404 when the stored snapshot does not list
// it as fetchable, 502 when the VM does not hand it out.
func (s *Server) getFinal(w http.ResponseWriter, r *http.Request, uid int64) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	email := s.commandOwner(r.Context(), uid)
	if email == "" {
		http.Error(w, "owner required", http.StatusForbidden)
		return
	}
	id, sha := r.PathValue("id"), r.PathValue("sha256")
	if !isHarnessID(id) || !harnessHashRe.MatchString(sha) {
		http.Error(w, "invalid file", http.StatusBadRequest)
		return
	}
	view, err := s.readHarness(r.Context())
	if err != nil {
		shared.InternalError(w, "read contest harness", err)
		return
	}
	var file *FinalFile
	if view.Snapshot != nil {
		for _, e := range view.Snapshot.Entries {
			if e.ID != id || e.State != "awaiting_approval" {
				continue
			}
			for i, f := range e.FinalFiles {
				if f.SHA256 == sha && f.fetchable() {
					file = &e.FinalFiles[i]
					break
				}
			}
		}
	}
	if file == nil {
		http.NotFound(w, r)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Second))
	data, err := s.fetchFinal(r.Context(), id, sha, "dashboard:"+email)
	if err != nil {
		log.Printf("contest final file: %v", err)
		var refused *finalError
		code := "unavailable"
		if errors.As(err, &refused) {
			code = refused.code
		}
		http.Error(w, "contest harness: "+code, http.StatusBadGateway)
		return
	}
	// An attachment, never shown in the page's origin: the PDF is an agent's.
	w.Header().Set("Content-Type", "application/pdf")
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": file.Name})
	if disposition == "" {
		disposition = `attachment; filename="final.pdf"`
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; frame-ancestors 'none'")
	_, _ = w.Write(data)
}
