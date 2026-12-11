package discord

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

var globalControls = []shared.ContestControl{
	{Action: "gate", Label: "게이트 돌리기"},
	{Action: "stop_all", Label: "전부 정지"},
	{Action: "resume_all", Label: "동결 해제"},
}

var contestButton = regexp.MustCompile(`^(act|note):([a-z0-9-]{1,65}):([0-9a-f]{16}):([0-9])$`)
var contestKey = regexp.MustCompile(`^[a-z0-9-]{1,128}$`)

func contestAlias(id string) string {
	if len(id) <= 65 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func nonce() string { var b [8]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func pressUUID(seed string) string {
	hash := sha256.Sum256([]byte(seed))
	hash[6] = hash[6]&15 | 64
	hash[8] = hash[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", hash[:4], hash[4:6], hash[6:8], hash[8:10], hash[10:16])
}

func (b *Bot) EnableCommands(run func(context.Context, shared.Command) shared.CommandResult) {
	b.execute = run
	b.gateNonce = nonce()
}

// EnableAutoStart gives the panel a switch for contest auto-start: get reads whether it is on, set
// turns it on or off. Only the owner can press it.
func (b *Bot) EnableAutoStart(get func() bool, set func(context.Context, bool) error) {
	b.autoStart, b.setAutoStart = get, set
}

func (b *Bot) ThreadAlert(ctx context.Context, id, content string, controls []shared.ContestControl, create bool) error {
	if !contestKey.MatchString(id) {
		return errors.New("invalid contest id")
	}
	// A message-started thread has its starter's snowflake. An empty nonce
	// records a posted starter whose thread creation still needs confirmation.
	for attempt := 0; attempt < 2; attempt++ {
		err := b.sendThreadAlert(ctx, id, content, controls, create)
		var status *statusError
		if !errors.As(err, &status) || (status.code != http.StatusNotFound && status.discordCode != 50083 && status.discordCode != 160005) {
			return err
		}
		if _, dbErr := b.panel.db.ExecContext(ctx, "DELETE FROM contest_threads WHERE contest_id=?", id); dbErr != nil {
			return dbErr
		}
		if attempt == 1 {
			return err
		}
		create = true
	}
	return nil
}

// ThreadPost posts content in contest id's thread as one plain message: no buttons, mentions or
// link previews, and nothing else of the thread changes (its buttons stay valid). content must
// already be escaped and at most 2000 characters. shared.ErrNoContestThread when the contest has
// no thread, its thread is not confirmed yet, or it is gone (404) or archived (50083); the row of a
// gone or archived thread is forgotten so the next alert opens a new one. A closing thread is an
// error: the caller tries again after it closed.
func (b *Bot) ThreadPost(ctx context.Context, id, content string) error {
	body, _ := json.Marshal(map[string]any{"content": cut(content, maxContent), "allowed_mentions": noMentions, "flags": flagSuppressEmbeds})
	return b.inThread(ctx, id, func(thread string) error {
		return b.call(ctx, http.MethodPost, "/channels/"+thread+"/messages", body, nil)
	})
}

const (
	// maxUpload is the largest attachment the bot sends (Discord's 10 MB without boosts).
	maxUpload = 10 << 20
	// uploadTimeout bounds one upload; call's client stops at requestTimeout.
	uploadTimeout = 2 * time.Minute
)

// ThreadFile posts content with one PDF attached as name in contest id's thread, as ThreadPost
// posts a message (the same errors). The PDF is untrusted: it is only passed on, as
// application/pdf. name is shown by Discord as the file's name; the multipart part itself
// carries a fixed ASCII name.
func (b *Bot) ThreadFile(ctx context.Context, id, content, name string, pdf []byte) error {
	if len(pdf) > maxUpload {
		return errors.New("attachment too large")
	}
	payload, err := json.Marshal(map[string]any{"content": cut(content, maxContent), "allowed_mentions": noMentions,
		"flags": flagSuppressEmbeds, "attachments": []map[string]any{{"id": 0, "filename": name}}})
	if err != nil {
		return err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormField("payload_json")
	if err == nil {
		_, err = part.Write(payload)
	}
	if err == nil {
		head := textproto.MIMEHeader{}
		head.Set("Content-Disposition", `form-data; name="files[0]"; filename="final.pdf"`)
		head.Set("Content-Type", "application/pdf")
		if part, err = form.CreatePart(head); err == nil {
			_, err = part.Write(pdf)
		}
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	client := *b.client
	client.Timeout = uploadTimeout
	return b.inThread(ctx, id, func(thread string) error {
		return b.send(ctx, &client, http.MethodPost, "/channels/"+thread+"/messages", form.FormDataContentType(), body.Bytes(), nil)
	})
}

// inThread runs post with contest id's confirmed thread. shared.ErrNoContestThread when the
// contest has no thread, its thread is not confirmed yet, or post finds it gone (404) or archived
// (50083); the row of a gone or archived thread is forgotten so the next alert opens a new one. A
// closing thread is an error: the caller tries again after it closed.
func (b *Bot) inThread(ctx context.Context, id string, post func(thread string) error) error {
	if !contestKey.MatchString(id) {
		return errors.New("invalid contest id")
	}
	var thread, n string
	err := b.panel.db.QueryRowContext(ctx, "SELECT thread_id,nonce FROM contest_threads WHERE contest_id=?", id).Scan(&thread, &n)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return shared.ErrNoContestThread
	case err != nil:
		return err
	case n == threadClosing:
		return errors.New("contest thread is closing")
	case n == "" || !snowflakeRE.MatchString(thread):
		return shared.ErrNoContestThread
	}
	err = post(thread)
	var status *statusError
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.discordCode == 50083) {
		if _, dbErr := b.panel.db.ExecContext(ctx, "DELETE FROM contest_threads WHERE contest_id=? AND thread_id=?", id, thread); dbErr != nil {
			return dbErr
		}
		return shared.ErrNoContestThread
	}
	return err
}

// threadClosing is the nonce of a thread whose last line is posted but whose archive has not
// gone through yet: its buttons and the owner's messages there are no longer taken.
const threadClosing = "closing"

// CloseThread ends contest id's thread: it posts text there and marks the thread closing, then
// archives it, locked when lock is set, and forgets it so a later alert opens a new one. A
// contest without a thread is left alone. When posting or archiving fails the thread stays
// stored (closing after the post) and the caller tries again with the next pull. Without Manage
// Threads (403) the thread is forgotten unarchived and the log says so once.
func (b *Bot) CloseThread(ctx context.Context, id, text string, lock bool) error {
	if !contestKey.MatchString(id) {
		return errors.New("invalid contest id")
	}
	var thread, n string
	err := b.panel.db.QueryRowContext(ctx, "SELECT thread_id,nonce FROM contest_threads WHERE contest_id=?", id).Scan(&thread, &n)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	forget := func() error {
		_, err := b.panel.db.ExecContext(ctx, "DELETE FROM contest_threads WHERE contest_id=? AND thread_id=?", id, thread)
		return err
	}
	if !snowflakeRE.MatchString(thread) {
		return forget()
	}
	if n != threadClosing {
		body, _ := json.Marshal(map[string]any{"content": cut(text, maxContent), "allowed_mentions": noMentions})
		err = b.call(ctx, http.MethodPost, "/channels/"+thread+"/messages", body, nil)
		var status *statusError
		if err != nil && !(errors.As(err, &status) && (status.code == http.StatusNotFound || status.discordCode == 50083)) {
			return err // the thread is gone (404) or archived (50083): close it anyway
		}
		if _, err := b.panel.db.ExecContext(ctx, "UPDATE contest_threads SET nonce=?, controls='[]' WHERE contest_id=? AND thread_id=?", threadClosing, id, thread); err != nil {
			return err
		}
	}
	body, _ := json.Marshal(map[string]bool{"archived": true, "locked": lock})
	switch err := b.call(ctx, http.MethodPatch, "/channels/"+thread, body, nil); {
	case err == nil, isStatus(err, http.StatusNotFound):
	case isStatus(err, http.StatusForbidden):
		if b.closeDenied.CompareAndSwap(false, true) {
			log.Printf("contest thread close: no Manage Threads permission; threads stay open")
		}
	default:
		return err
	}
	return forget()
}

func (b *Bot) sendThreadAlert(ctx context.Context, id, content string, controls []shared.ContestControl, create bool) error {
	var thread, priorNonce string
	err := b.panel.db.QueryRowContext(ctx, "SELECT thread_id,nonce FROM contest_threads WHERE contest_id=?", id).Scan(&thread, &priorNonce)
	if errors.Is(err, sql.ErrNoRows) {
		if !create {
			return nil
		}
		var starter struct{ ID string }
		body, _ := json.Marshal(map[string]any{"content": cut(content, 1900), "allowed_mentions": noMentions})
		if err = b.call(ctx, "POST", "/channels/"+b.channelID+"/messages", body, &starter); err != nil {
			return err
		}
		if !snowflakeRE.MatchString(starter.ID) {
			return errors.New("invalid alert message id")
		}
		thread = starter.ID
		if _, err = b.panel.db.ExecContext(ctx, "INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES(?,?,'','[]')", id, thread); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if !snowflakeRE.MatchString(thread) {
		return errors.New("invalid thread id")
	}
	if priorNonce == "" {
		body, _ := json.Marshal(map[string]any{"name": cut(id, 100), "auto_archive_duration": 1440})
		var started struct{ ID string }
		err = b.call(ctx, "POST", "/channels/"+b.channelID+"/messages/"+thread+"/threads", body, &started)
		if err != nil {
			var status *statusError
			if !errors.As(err, &status) || status.discordCode != 160004 {
				return err
			}
		} else if started.ID != thread {
			return errors.New("unexpected thread id")
		}
	}
	n := nonce()
	if priorNonce == "" && b.threadInput {
		content = cut(content, 1900) + "\n" + threadIntro
	}
	saved, _ := json.Marshal(controls)
	if _, err = b.panel.db.ExecContext(ctx, "INSERT INTO contest_threads(contest_id,thread_id,nonce,controls) VALUES(?,?,?,?) ON CONFLICT(contest_id) DO UPDATE SET nonce=excluded.nonce,controls=excluded.controls", id, thread, n, string(saved)); err != nil {
		return err
	}
	var rows []component
	for i, a := range controls {
		if i%5 == 0 {
			rows = append(rows, component{Type: componentRow})
		}
		row := &rows[len(rows)-1]
		row.Components = append(row.Components, component{Type: componentButton, Style: buttonSecondary, Label: a.Label, CustomID: fmt.Sprintf("act:%s:%s:%d", contestAlias(id), n, i)})
	}
	body, _ := json.Marshal(map[string]any{"content": cut(content, 1950), "components": rows, "allowed_mentions": noMentions})
	return b.call(ctx, "POST", "/channels/"+thread+"/messages", body, nil)
}

func (b *Bot) commandPress(w http.ResponseWriter, in *interaction) {
	if in.userID() != b.ownerID {
		reply(w, buttonRefusal, true)
		return
	}
	m := contestButton.FindStringSubmatch(in.Data.CustomID)
	if m == nil || !snowflakeRE.MatchString(in.ChannelID) || (m[1] == "note") != (in.Type == 5) {
		http.Error(w, "invalid control", 400)
		return
	}
	id := m[2]
	var control shared.ContestControl
	if id == "all" && in.ChannelID == b.channelID && m[3] == b.gateNonce && in.Type == 3 {
		idx, _ := strconv.Atoi(m[4])
		if idx == 9 { // Reserved for the private resume confirmation.
			control = globalControls[2]
		} else if idx < len(globalControls) {
			control = globalControls[idx]
			if control.Action == "resume_all" {
				confirm := component{Type: componentButton, Style: buttonPrimary, Label: "해제 확인", CustomID: "act:all:" + b.gateNonce + ":9"}
				shared.WriteJSON(w, 200, map[string]any{"type": 4, "data": map[string]any{"flags": 64, "content": "새 작업 동결을 해제할까요?", "components": []component{{Type: componentRow, Components: []component{confirm}}}}})
				return
			}
		} else {
			http.Error(w, "invalid control", 400)
			return
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var stored, raw string
		var actions []shared.ContestControl
		idx, _ := strconv.Atoi(m[4])
		err := b.panel.db.QueryRowContext(ctx, "SELECT contest_id,controls FROM contest_threads WHERE thread_id=? AND nonce=?", in.ChannelID, m[3]).Scan(&stored, &raw)
		if err != nil || !contestKey.MatchString(stored) || contestAlias(stored) != id || json.Unmarshal([]byte(raw), &actions) != nil || idx >= len(actions) {
			reply(w, "최신 알림의 버튼을 사용해 주세요.", true)
			return
		}
		id, control = stored, actions[idx]
	}
	needsText := control.Action == "answer" || control.Action == "approve_plan" || control.Action == "approve_submit" || control.Action == "skip"
	if needsText && in.Type == 3 {
		input := map[string]any{"type": 4, "custom_id": "text", "style": 2, "label": "소유자 메시지", "required": true, "max_length": 4000}
		shared.WriteJSON(w, 200, map[string]any{"type": 9, "data": map[string]any{"custom_id": "note:" + strings.TrimPrefix(in.Data.CustomID, "act:"), "title": control.Label, "components": []any{map[string]any{"type": 1, "components": []any{input}}}}})
		return
	}
	c := shared.Command{ID: id, Action: control.Action, Concept: control.Concept, Expected: control.Expected, By: "discord:" + in.userID()}
	if in.Type == 5 {
		rows := in.Data.Components
		if !needsText || len(rows) != 1 || len(rows[0].Components) != 1 || rows[0].Components[0].CustomID != "text" {
			http.Error(w, "invalid modal", 400)
			return
		}
		c.Text = rows[0].Components[0].Value
	}
	c.RequestID = pressUUID(in.ID + ":" + in.Data.CustomID)
	shared.WriteJSON(w, 200, map[string]int{"type": 6})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		result := b.execute(context.Background(), c)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		text := c.Text
		if text != "" {
			text += "\n"
		}
		text += result.Message + " (" + result.Code + ")"
		// Escape markup and suppress mentions, including in owner-supplied text.
		runes := []rune(text)
		for len(runes) > 0 {
			n := min(len(runes), 950)
			body, _ := json.Marshal(map[string]any{"content": escapeMarkup.Replace(string(runes[:n])), "allowed_mentions": noMentions, "flags": 4})
			if err := b.call(ctx, "POST", "/channels/"+in.ChannelID+"/messages", body, nil); err != nil {
				log.Printf("contest command reply: %v", err)
				return
			}
			runes = runes[n:]
		}
	}()
}

// escapeMarkup keeps owner and VM text from rendering as Discord markup or mentions.
var escapeMarkup = strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "~", "\\~", "`", "\\`", "|", "\\|", ">", "\\>", "[", "\\[", "<", "\\<", "#", "\\#", "@", "@\u200b")
