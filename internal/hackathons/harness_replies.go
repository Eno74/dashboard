package hackathons

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The session's last reply in the contest's Discord thread (docs/architecture.md '공모전 스레드').
// The export carries the final message of each contest's latest finished session run
// (last_reply). When its run_id differs from the one harness_replies holds, the reply goes to the
// contest's thread as plain, escaped text in messages of at most replyMessageSize characters;
// harness_replies.sent counts the messages that went out, so a failed send resumes where it
// stopped with the next pull instead of repeating what was posted.

const (
	replyHeading = "**세션 답변**"
	// replyMessageSize is the most characters of one reply message, under Discord's 2000.
	replyMessageSize = 1900
	// replyFreshFor: a reply of a contest harness_replies has no row for goes out only when it is
	// at most this old. Older ones (the first pull after the dashboard learned of replies, a
	// contest seen for the first time) are recorded as sent, so a deploy does not flood threads.
	replyFreshFor = 30 * time.Minute
)

// threadPost posts one plain message in a contest's thread; shared.ErrNoContestThread when the
// contest has no open thread.
type threadPost func(ctx context.Context, id, content string) error

// SendThreadReplies makes every pull post new session replies through post, opening a contest's
// thread through the thread alert when it has none. Only with commands and thread alerts on.
func (s *Server) SendThreadReplies(post threadPost) {
	if s.CommandsEnabled() {
		s.harness.post = post
	}
}

// replyEvents posts the replies of snap that harness_replies has not seen go out, and forgets
// the rows of contests snap no longer lists.
func (s *Server) replyEvents(ctx context.Context, snap *HarnessSnapshot, now time.Time) {
	ids := make([]string, len(snap.Entries))
	for i, e := range snap.Entries {
		ids[i] = e.ID
	}
	list, err := json.Marshal(ids)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM harness_replies WHERE contest_id NOT IN (SELECT value FROM json_each(?))`, string(list))
	}
	if err != nil {
		log.Printf("contest session reply: %v", err)
		return
	}
	attention := groupedAttention(snap)
	for _, e := range snap.Entries {
		if e.LastReply != nil {
			if err := s.postReply(ctx, e, attention[e.ID], now); err != nil {
				log.Printf("contest session reply: %v", err)
			}
		}
	}
}

// postReply sends what is left of e's last reply, recording each message that went out.
func (s *Server) postReply(ctx context.Context, e HarnessEntry, attention []HarnessAttention, now time.Time) error {
	r := e.LastReply
	messages := replyMessages(r)
	var runID string
	var sent int
	err := s.db.QueryRowContext(ctx, `SELECT run_id, sent FROM harness_replies WHERE contest_id = ?`, e.ID).Scan(&runID, &sent)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if known && runID == r.RunID && sent >= len(messages) {
		return nil
	}
	if !known || runID != r.RunID {
		sent = 0
		if !known && !replyFresh(r, now) {
			sent = len(messages)
		}
		if err := s.recordReply(ctx, e.ID, r.RunID, sent, now); err != nil {
			return err
		}
	}
	h := s.harness
	for ; sent < len(messages); sent++ {
		err := h.post(ctx, e.ID, messages[sent])
		if errors.Is(err, shared.ErrNoContestThread) {
			if err = h.thread(ctx, e.ID, threadLine(e, attention), controls(e, attention, s.finalsReady(ctx, e)), true); err == nil {
				err = h.post(ctx, e.ID, messages[sent])
			}
		}
		if err != nil {
			return err
		}
		if err := s.recordReply(ctx, e.ID, r.RunID, sent+1, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) recordReply(ctx context.Context, id, runID string, sent int, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO harness_replies (contest_id, run_id, sent, updated_at) VALUES (?1, ?2, ?3, ?4)
		 ON CONFLICT (contest_id) DO UPDATE SET run_id = ?2, sent = ?3, updated_at = ?4`, id, runID, sent, now.UnixMilli())
	return err
}

// replyFresh reports whether r was written at most replyFreshFor before now.
func replyFresh(r *HarnessReply, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, r.At)
	return err == nil && now.Sub(at) <= replyFreshFor
}

// replyMessages is r as Discord messages: the heading with the reply's time, then the text with
// every markdown mark escaped (mdLine), broken at line ends where a line fits and inside a line
// only where it does not, each message at most replyMessageSize characters. An escape is never
// split from the character it escapes.
func replyMessages(r *HarnessReply) []string {
	head := replyHeading
	if at, err := time.Parse(time.RFC3339, r.At); err == nil {
		head += " · " + at.In(shared.Seoul).Format("01/02 15:04")
	}
	var out []string
	var cur strings.Builder
	size := 0
	flush := func() {
		if strings.TrimSpace(cur.String()) != "" {
			out = append(out, cur.String())
		}
		cur.Reset()
		size = 0
	}
	add := func(unit string) {
		if n := utf8.RuneCountInString(unit); size+n > replyMessageSize {
			flush()
		}
		if size == 0 && unit == "\n" {
			return // a message does not start with a line end
		}
		cur.WriteString(unit)
		size += utf8.RuneCountInString(unit)
	}
	add(head)
	for _, line := range strings.Split(r.Text, "\n") {
		units := mdLine(line)
		n := 1
		for _, u := range units {
			n += utf8.RuneCountInString(u)
		}
		if size+n > replyMessageSize && n <= replyMessageSize {
			flush() // the line fits a message of its own: do not break it
		}
		add("\n")
		for _, u := range units {
			add(u)
		}
	}
	flush()
	return out
}

// mdLine is one line of export text as units that are inert in a Discord message: each character,
// with a backslash before every ASCII punctuation mark Discord's markdown reads (as mdText), so it
// cannot bold, quote, hide, link (masked or bare), mention or open a code block. Whitespace stays.
func mdLine(line string) []string {
	units := make([]string, 0, len(line))
	for _, r := range line {
		if strings.ContainsRune(mdMarks, r) {
			units = append(units, "\\"+string(r))
		} else {
			units = append(units, string(r))
		}
	}
	return units
}
