package hackathons

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The contest harness export (docs/architecture.md '공모전 하네스'): the JSON the harness VM prints
// to `ssh contest-export@<host>`. An agent that reads pages strangers wrote fills it in, so every
// byte is untrusted: the whole snapshot is refused unless every field has its shape and fits its
// limit, nothing is repaired, and the stored copy is the validated one. No field ever reaches a
// shell command or SQL text; the page and Discord show each one as text.

const (
	harnessVersion = 1

	// The export holds 285 entries in 0.11 MB; 1 MB fits about 2500.
	maxHarnessEntries   = 5000
	maxHarnessAttention = 1000
	maxHarnessCounts    = 64
	maxHarnessCount     = 1_000_000
	maxHarnessID        = 128
	maxHarnessTitle     = 300
	maxHarnessOrganizer = 200
	maxHarnessURL       = 2000
	maxHarnessType      = 64
	maxHarnessLevel     = 9
	maxHarnessPriority  = 1e9
	maxHarnessItems     = 20
	maxHarnessItem      = 1000
	maxHarnessLabel     = 64
	maxHarnessScore     = 1_000_000
	maxHarnessCodes     = 16
	maxHarnessTime      = 40
	maxHarnessReply     = 3500
	// final_files: at most 20 PDFs with names of 5 to 200 characters, a size up to 10^12 bytes
	// (the export's own bound) and 1 to 100000 pages.
	maxHarnessFinals = 20
	maxFinalName     = 200
	maxFinalSize     = 1e12
	maxFinalPages    = 100_000
)

var (
	harnessIDRe    = regexp.MustCompile(`^[a-z0-9-]+$`)
	harnessStateRe = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)
	// harnessCodeRe is the code of an export error ("busy") or of an attention item's next step.
	harnessCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
	// harnessBlockerRe is one blocker code of an attention item ("readiness_missing", "runtime:missing").
	harnessBlockerRe = regexp.MustCompile(`^[a-z0-9_:]{1,64}$`)
	// A date with an optional time and offset, as the harness writes deadlines ("2026-12-20",
	// "2026-12-20T18:00+09:00", "2026-12-20 24:00").
	harnessTimeRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(?:[T ][0-9]{2}(?::[0-9]{2}(?::[0-9]{2}(?:\.[0-9]{1,9})?)?)?)?(?:Z|[+-][0-9]{2}:?[0-9]{2})?$`)
	// A link Discord can show inside <…>: http(s) and then printable ASCII except spaces, double
	// quotes, angle brackets, backslashes, carets, backticks, braces and pipes (single quotes are
	// allowed). Other valid links (non-ASCII paths, those characters) are kept for the page and
	// left out of Discord messages.
	discordURLRe = regexp.MustCompile("^https?://[!#-;=?-\\[\\]_a-z~]+$")
	// harnessRunIDRe is a last reply's run_id: the hex SHA-256 the VM names the run with.
	harnessRunIDRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// harnessSHA256Re is a final file's sha256: lowercase hex, as the readiness record has it.
	harnessSHA256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// harnessReplyStates are the states whose entries may carry the session's last reply.
var harnessReplyStates = map[string]bool{"routed": true, "running": true, "plan_review": true, "awaiting_approval": true, "hold": true}

// HarnessSnapshot is a validated export: when the harness wrote it, how many contests each state
// holds, the contests it lists and what needs the owner. host is the export's unchecked host value
// (parseHarnessHost); it is not stored with the snapshot.
type HarnessSnapshot struct {
	NewWorkFrozen *bool              `json:"newWorkFrozen,omitempty"`
	GeneratedAt   string             `json:"generatedAt"`
	Counts        map[string]int     `json:"counts"`
	Entries       []HarnessEntry     `json:"entries"`
	Attention     []HarnessAttention `json:"attention"`
	host          json.RawMessage
}

// HarnessEntry is one contest of the harness. URL is "" or an http(s) link; Deadline and
// UpdatedAt are the harness's own date text.
type HarnessEntry struct {
	RequestToken     string `json:"requestToken,omitempty"`
	ApprovalEligible bool   `json:"approvalEligible,omitempty"`
	// SubmitApproved (awaiting_approval only, the export's approved): a valid submit approval is
	// recorded for the current request. Named apart from HarnessEntryView.Approved (진행).
	SubmitApproved bool `json:"submitApproved,omitempty"`
	// FinalFiles (awaiting_approval only): the PDFs the owner approves and sends himself.
	FinalFiles  []HarnessFinalFile `json:"finalFiles,omitempty"`
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Organizer   string             `json:"organizer"`
	URL         string             `json:"url"`
	Deadline    *string            `json:"deadline"`
	State       string             `json:"state"`
	Type        *string            `json:"type"`
	Level       *int               `json:"level"`
	Priority    *float64           `json:"priority"`
	Questions   []string           `json:"questions"`
	Reasons     []string           `json:"reasons"`
	LatestScore *HarnessScore      `json:"latestScore"`
	UpdatedAt   *string            `json:"updatedAt"`
	LastReply   *HarnessReply      `json:"lastReply,omitempty"`
}

// HarnessFinalFile is one final PDF of a contest waiting for the submit approval, by name and
// hash only. Name is untrusted text ending in ".pdf" (two files may share it; SHA256 tells them
// apart). Size is null when the file is missing or no longer the recorded one; Pages is null when
// unknown. A file can be fetched (fetch_final) when Size is at most maxFetchSize.
type HarnessFinalFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   *int64 `json:"size"`
	Pages  *int   `json:"pages"`
}

// HarnessReply is the final message of the latest finished run of a contest's session, as the
// agent wrote it: untrusted text (it may try to mention, link or format), shown only as text and
// only to the owner. RunID changes when a new run finishes; AnsweredRequestID is the request_id
// of the owner's latest reply the VM recorded, "" when none.
type HarnessReply struct {
	RunID             string `json:"runId"`
	At                string `json:"at"`
	Text              string `json:"text"`
	AnsweredRequestID string `json:"answeredRequestId,omitempty"`
}

// HarnessScore is the latest judge score of a contest.
type HarnessScore struct {
	Stage   *string  `json:"stage"`
	Total   *float64 `json:"total"`
	Target  *float64 `json:"target"`
	Verdict *string  `json:"verdict"`
}

// HarnessAttention is one row of the harness board's attention table: the blocker codes on a
// contest ("readiness_missing, needs_user_input", or "none") and the code of the next step.
type HarnessAttention struct {
	ID   string  `json:"id"`
	Code string  `json:"code"`
	Next *string `json:"next"`
}

// blockers are the attention item's blocker codes, none for "none".
func (a HarnessAttention) blockers() []string {
	if a.Code == "none" {
		return nil
	}
	return strings.Split(a.Code, ", ")
}

// harnessFailure is a pull that gave no snapshot. Code is what the page and Discord show; it is
// built here from fixed words, field names and indexes, never from the export's own text. Host is
// the error form's unchecked host value (parseHarnessHost), nil otherwise.
type harnessFailure struct {
	code string
	host json.RawMessage
}

func (f *harnessFailure) Error() string { return f.code }

func failure(format string, args ...any) *harnessFailure {
	return &harnessFailure{code: fmt.Sprintf(format, args...)}
}

// parseHarnessError reads the export's error form {"version":1,"error":"<code>","host":{…}}, which
// comes with a non-zero exit; host may be left out. A code of the wrong shape is reported as
// "remote:invalid".
func parseHarnessError(out []byte) (*harnessFailure, bool) {
	var in struct {
		Version *int            `json:"version"`
		Error   *string         `json:"error"`
		Host    json.RawMessage `json:"host"`
	}
	if strictJSON(out, &in) != nil || in.Version == nil || *in.Version != harnessVersion || in.Error == nil {
		return nil, false
	}
	f := failure("remote:invalid")
	if harnessCodeRe.MatchString(*in.Error) {
		f = failure("remote:%s", *in.Error)
	}
	f.host = in.Host
	return f, true
}

// parseHarnessExport validates a whole export. The failure names the first field that broke its
// rule ("invalid:entries[3].url"), or the export's own error code. The host value is left for
// parseHarnessHost, on the snapshot or on the failure: a broken contest list does not hide the VM.
func parseHarnessExport(out []byte) (snap *HarnessSnapshot, fail *harnessFailure) {
	if !utf8.Valid(out) {
		return nil, failure("invalid_utf8")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		return nil, failure("not_json")
	}
	if !bytes.Equal(bytes.TrimSpace(top["version"]), []byte("1")) {
		return nil, failure("bad_version")
	}
	if _, ok := top["error"]; ok {
		if f, ok := parseHarnessError(out); ok {
			return nil, f
		}
		return nil, failure("invalid:error")
	}
	var in struct {
		Version       int                `json:"version"`
		NewWorkFrozen *bool              `json:"new_work_frozen"`
		GeneratedAt   *string            `json:"generated_at"`
		Counts        *map[string]int    `json:"counts"`
		Entries       *[]json.RawMessage `json:"entries"`
		Attention     *[]json.RawMessage `json:"attention"`
		Host          json.RawMessage    `json:"host"`
	}
	if err := strictJSON(out, &in); err != nil {
		return nil, failure("invalid:shape")
	}
	defer func() {
		if fail != nil {
			fail.host = in.Host
		}
	}()
	switch {
	case in.GeneratedAt == nil || len(*in.GeneratedAt) > maxHarnessTime || !isRFC3339(*in.GeneratedAt):
		return nil, failure("invalid:generated_at")
	case in.Counts == nil || len(*in.Counts) > maxHarnessCounts:
		return nil, failure("invalid:counts")
	case in.Entries == nil || len(*in.Entries) > maxHarnessEntries:
		return nil, failure("invalid:entries")
	case in.Attention == nil || len(*in.Attention) > maxHarnessAttention:
		return nil, failure("invalid:attention")
	}
	for state, n := range *in.Counts {
		if !harnessStateRe.MatchString(state) || n < 0 || n > maxHarnessCount {
			return nil, failure("invalid:counts")
		}
	}
	snap = &HarnessSnapshot{NewWorkFrozen: in.NewWorkFrozen, GeneratedAt: *in.GeneratedAt, Counts: *in.Counts, host: in.Host,
		Entries: make([]HarnessEntry, 0, len(*in.Entries)), Attention: make([]HarnessAttention, 0, len(*in.Attention))}
	seen := make(map[string]bool, len(*in.Entries))
	for i, raw := range *in.Entries {
		e, field := parseHarnessEntry(raw)
		if field == "" && seen[e.ID] {
			field = "id"
		}
		if field != "" {
			return nil, failure("invalid:entries[%d].%s", i, field)
		}
		seen[e.ID] = true
		snap.Entries = append(snap.Entries, e)
	}
	for i, raw := range *in.Attention {
		a, field := parseHarnessAttention(raw)
		if field != "" {
			return nil, failure("invalid:attention[%d].%s", i, field)
		}
		snap.Attention = append(snap.Attention, a)
	}
	return snap, nil
}

func parseHarnessEntry(raw json.RawMessage) (HarnessEntry, string) {
	var in struct {
		RequestToken     *string            `json:"request_token"`
		ApprovalEligible *bool              `json:"approval_eligible"`
		Approved         *bool              `json:"approved"`
		FinalFiles       *[]json.RawMessage `json:"final_files"`
		ID               *string            `json:"id"`
		Title            *string            `json:"title"`
		Organizer        *string            `json:"organizer"`
		URL              *string            `json:"url"`
		Deadline         json.RawMessage    `json:"deadline"`
		State            *string            `json:"state"`
		Type             json.RawMessage    `json:"type"`
		Level            json.RawMessage    `json:"level"`
		Priority         json.RawMessage    `json:"priority"`
		Questions        *[]string          `json:"questions"`
		Reasons          *[]string          `json:"reasons"`
		LatestScore      json.RawMessage    `json:"latest_score"`
		UpdatedAt        json.RawMessage    `json:"updated_at"`
		LastReply        json.RawMessage    `json:"last_reply"`
	}
	if strictJSON(raw, &in) != nil {
		return HarnessEntry{}, "shape"
	}
	var e HarnessEntry
	required := []struct {
		field string
		ok    bool
	}{
		{"id", in.ID != nil && isHarnessID(*in.ID)},
		{"title", in.Title != nil && harnessText(*in.Title, 0, maxHarnessTitle, false)},
		{"organizer", in.Organizer != nil && harnessText(*in.Organizer, 0, maxHarnessOrganizer, false)},
		{"url", in.URL != nil && (*in.URL == "" || isHarnessURL(*in.URL))},
		{"state", in.State != nil && harnessStateRe.MatchString(*in.State)},
		{"questions", in.Questions != nil && harnessItems(*in.Questions)},
		{"reasons", in.Reasons != nil && harnessItems(*in.Reasons)},
	}
	for _, c := range required {
		if !c.ok {
			return HarnessEntry{}, c.field
		}
	}
	e.ID, e.Title, e.Organizer, e.URL, e.State = *in.ID, *in.Title, *in.Organizer, *in.URL, *in.State
	// An entry ach said nothing usable about comes with an empty token (and not eligible).
	if in.RequestToken != nil {
		if e.State != "awaiting_approval" || !harnessText(*in.RequestToken, 0, 1024, false) {
			return HarnessEntry{}, "request_token"
		}
		e.RequestToken = *in.RequestToken
	}
	if in.ApprovalEligible != nil {
		if e.State != "awaiting_approval" || (*in.ApprovalEligible && e.RequestToken == "") {
			return HarnessEntry{}, "approval_eligible"
		}
		e.ApprovalEligible = *in.ApprovalEligible
	}
	if in.Approved != nil {
		if e.State != "awaiting_approval" {
			return HarnessEntry{}, "approved"
		}
		e.SubmitApproved = *in.Approved
	}
	if in.FinalFiles != nil {
		if e.State != "awaiting_approval" || len(*in.FinalFiles) > maxHarnessFinals {
			return HarnessEntry{}, "final_files"
		}
		for i, raw := range *in.FinalFiles {
			f, ok := parseFinalFile(raw)
			if !ok {
				return HarnessEntry{}, fmt.Sprintf("final_files[%d]", i)
			}
			e.FinalFiles = append(e.FinalFiles, f)
		}
	}
	e.Questions, e.Reasons = *in.Questions, *in.Reasons
	if in.LastReply != nil {
		reply, ok := parseHarnessReply(in.LastReply)
		if !ok || !harnessReplyStates[e.State] {
			return HarnessEntry{}, "last_reply"
		}
		e.LastReply = reply
	}

	var deadline, kind, updated string
	var level int
	var priority float64
	var score json.RawMessage
	nullable := []struct {
		field string
		raw   json.RawMessage
		v     any
		ok    func() bool
		set   func()
	}{
		{"deadline", in.Deadline, &deadline, func() bool { return isHarnessTime(deadline) }, func() { e.Deadline = &deadline }},
		{"type", in.Type, &kind, func() bool { return harnessText(kind, 1, maxHarnessType, false) }, func() { e.Type = &kind }},
		{"level", in.Level, &level, func() bool { return level >= 0 && level <= maxHarnessLevel }, func() { e.Level = &level }},
		{"priority", in.Priority, &priority, func() bool { return math.Abs(priority) <= maxHarnessPriority },
			func() { e.Priority = &priority }},
		{"latest_score", in.LatestScore, &score, func() bool { return true }, func() {}},
		{"updated_at", in.UpdatedAt, &updated, func() bool { return isHarnessTime(updated) }, func() { e.UpdatedAt = &updated }},
	}
	for _, f := range nullable {
		present, null, err := nullableJSON(f.raw, f.v)
		if !present || err != nil || (!null && !f.ok()) {
			return HarnessEntry{}, f.field
		}
		if !null {
			f.set()
		}
	}
	if score != nil {
		s, ok := parseHarnessScore(score)
		if !ok {
			return HarnessEntry{}, "latest_score"
		}
		e.LatestScore = s
	}
	return e, ""
}

// parseFinalFile reads one final_files item {name, sha256, size, pages}: every key present, a
// PDF's name (isFinalName), a lowercase hex sha256, size null or 1..maxFinalSize and pages null
// or 1..maxFinalPages, pages only with a fetchable size (the export measures no other file).
func parseFinalFile(raw json.RawMessage) (HarnessFinalFile, bool) {
	var in struct {
		Name   *string         `json:"name"`
		SHA256 *string         `json:"sha256"`
		Size   json.RawMessage `json:"size"`
		Pages  json.RawMessage `json:"pages"`
	}
	if strictJSON(raw, &in) != nil || in.Name == nil || !isFinalName(*in.Name) || in.SHA256 == nil || !harnessSHA256Re.MatchString(*in.SHA256) {
		return HarnessFinalFile{}, false
	}
	f := HarnessFinalFile{Name: *in.Name, SHA256: *in.SHA256}
	var size int64
	present, null, err := nullableJSON(in.Size, &size)
	if !present || err != nil || (!null && (size < 1 || size > maxFinalSize)) {
		return HarnessFinalFile{}, false
	}
	if !null {
		f.Size = &size
	}
	var pages int
	present, null, err = nullableJSON(in.Pages, &pages)
	if !present || err != nil || (!null && (pages < 1 || pages > maxFinalPages || !f.fetchable())) {
		return HarnessFinalFile{}, false
	}
	if !null {
		f.Pages = &pages
	}
	return f, true
}

// isFinalName reports whether s is a final file's name as the export cleans it: 5 to 200
// characters of one line ending in ".pdf" (any case), no path separators, no surrounding space.
func isFinalName(s string) bool {
	return harnessText(s, 5, maxFinalName, false) && strings.HasSuffix(strings.ToLower(s), ".pdf") &&
		!strings.ContainsAny(s, `/\`) && strings.TrimSpace(s) == s
}

// parseHarnessScore reads {stage, total, target, verdict}; each may be null or left out, as the
// harness's judge may not have written it.
func parseHarnessScore(raw json.RawMessage) (*HarnessScore, bool) {
	var s HarnessScore
	if strictJSON(raw, &s) != nil {
		return nil, false
	}
	for _, label := range []*string{s.Stage, s.Verdict} {
		if label != nil && !harnessText(*label, 0, maxHarnessLabel, false) {
			return nil, false
		}
	}
	for _, n := range []*float64{s.Total, s.Target} {
		if n != nil && (math.IsNaN(*n) || math.Abs(*n) > maxHarnessScore) {
			return nil, false
		}
	}
	return &s, true
}

// parseHarnessReply reads {run_id, at, text[, answered_request_id]}: a 64-digit hex run_id, an RFC
// 3339 time, 1 to 3500 characters of multiline text and, when present, a UUID v4.
func parseHarnessReply(raw json.RawMessage) (*HarnessReply, bool) {
	var in struct {
		RunID    *string `json:"run_id"`
		At       *string `json:"at"`
		Text     *string `json:"text"`
		Answered *string `json:"answered_request_id"`
	}
	if strictJSON(raw, &in) != nil || in.RunID == nil || in.At == nil || in.Text == nil {
		return nil, false
	}
	if !harnessRunIDRe.MatchString(*in.RunID) || len(*in.At) > maxHarnessTime || !isRFC3339(*in.At) ||
		!harnessText(*in.Text, 1, maxHarnessReply, true) || (in.Answered != nil && !requestUUID.MatchString(*in.Answered)) {
		return nil, false
	}
	r := &HarnessReply{RunID: *in.RunID, At: *in.At, Text: *in.Text}
	if in.Answered != nil {
		r.AnsweredRequestID = *in.Answered
	}
	return r, true
}

func parseHarnessAttention(raw json.RawMessage) (HarnessAttention, string) {
	var in struct {
		ID   *string         `json:"id"`
		Code *string         `json:"code"`
		Next json.RawMessage `json:"next"`
	}
	if strictJSON(raw, &in) != nil {
		return HarnessAttention{}, "shape"
	}
	if in.ID == nil || !isHarnessID(*in.ID) {
		return HarnessAttention{}, "id"
	}
	if in.Code == nil || !isHarnessBlockers(*in.Code) {
		return HarnessAttention{}, "code"
	}
	a := HarnessAttention{ID: *in.ID, Code: *in.Code}
	var next string
	present, null, err := nullableJSON(in.Next, &next)
	if !present || err != nil || (!null && !harnessCodeRe.MatchString(next)) {
		return HarnessAttention{}, "next"
	}
	if !null {
		a.Next = &next
	}
	return a, ""
}

// isHarnessBlockers reports whether code is "none" or 1 to 16 blocker codes joined by ", ".
func isHarnessBlockers(code string) bool {
	if code == "none" {
		return true
	}
	codes := strings.Split(code, ", ")
	if len(codes) > maxHarnessCodes {
		return false
	}
	for _, c := range codes {
		if !harnessBlockerRe.MatchString(c) {
			return false
		}
	}
	return true
}

// strictJSON decodes exactly one JSON value into v, refusing unknown fields and trailing data.
func strictJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data")
	}
	return nil
}

func isHarnessID(id string) bool {
	return len(id) <= maxHarnessID && harnessIDRe.MatchString(id)
}

// isHarnessURL reports whether s is an absolute http(s) URL with a host and no user part, of one
// line without spaces, control or bidirectional characters. The page links it only through its
// own check; Discord only when discordURLRe matches.
func isHarnessURL(s string) bool {
	if len(s) > maxHarnessURL || !(strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) ||
		strings.ContainsAny(s, " \u00a0\u3000") || !harnessText(s, 1, maxHarnessURL, false) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Host != "" && u.User == nil
}

func isHarnessTime(s string) bool {
	return len(s) <= maxHarnessTime && harnessTimeRe.MatchString(s)
}

func isRFC3339(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

// harnessItems is a list of questions or reasons: at most 20 non-empty texts that may span lines.
func harnessItems(items []string) bool {
	if len(items) > maxHarnessItems {
		return false
	}
	for _, s := range items {
		if !harnessText(s, 1, maxHarnessItem, true) {
			return false
		}
	}
	return true
}

// harnessText reports whether s is lo..hi characters of plain text: no control characters (newline
// and tab only where multiline), no line separators and no bidirectional embeddings, overrides or
// isolates, which could make a title read differently from what it is.
func harnessText(s string, lo, hi int, multiline bool) bool {
	n := 0
	for _, r := range s {
		n++
		switch {
		case r == '\n' || r == '\t':
			if !multiline {
				return false
			}
		case unicode.IsControl(r), r == '\u2028', r == '\u2029',
			r >= '\u202A' && r <= '\u202E', r >= '\u2066' && r <= '\u2069':
			return false
		}
		if n > hi {
			return false
		}
	}
	return lo == 0 || (n >= lo && strings.TrimSpace(s) != "")
}
