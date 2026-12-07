package discord

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// A bot's panel: one message in its channel that the bot keeps up to date, an embed with view
// buttons under it like a music bot's control panel (docs/architecture.md '디스코드 봇'). The
// caller writes each view into an Embed; this file keeps the message. Update posts it when there
// is none (its id lives in discord_panels, so a restart edits the same message), edits it when the
// view's text changed and posts a new one when the old was deleted. A button press redraws the
// message in place (UPDATE_MESSAGE): no new message, nothing only one user sees.

const (
	// Discord's embed limits, in characters.
	maxEmbedTitle       = 256
	maxEmbedDescription = 4096
	maxEmbedFields      = 25
	maxFieldName        = 256
	maxFieldValue       = 1024
	maxEmbedTotal       = 6000

	// Button custom_ids are "panel:<view>" and the refresh button's; no other is accepted.
	panelPrefix = "panel:"
	refreshID   = panelPrefix + "refresh"
	// The auto-start switch's custom_id names the state it sets: "autostart:on" or "autostart:off".
	autoStartPrefix = "autostart:"

	refreshLabel = "새로고침"
	linkLabel    = "대시보드에서 보기"

	componentRow    = 1
	componentButton = 2
	buttonPrimary   = 1 // the view shown
	buttonSecondary = 2
	buttonSuccess   = 3
	buttonLink      = 5
)

// panelView is one view button: the id the caller's render gets and the button's label.
type panelView struct{ id, label string }

func (a *app) hasView(id string) bool {
	return slices.ContainsFunc(a.views, func(v panelView) bool { return v.id == id })
}

// panelAction reads a pressed button's custom_id: one of the application's views, or "" for
// 새로고침. Any other custom_id is refused.
func (a *app) panelAction(customID string) (view string, ok bool) {
	if customID == refreshID {
		return "", true
	}
	id, found := strings.CutPrefix(customID, panelPrefix)
	if found && a.hasView(id) {
		return id, true
	}
	return "", false
}

// Embed is one view of a panel, written by the caller. The setters keep each text within
// Discord's limits; fields past 25, or past 6000 characters for the whole embed, are left out.
type Embed struct {
	title, description string
	color              int
	fields             []embedField
}

type embedField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SetTitle sets the embed's title, which links to the dashboard page.
func (e *Embed) SetTitle(title string) { e.title = cut(title, maxEmbedTitle) }

// SetDescription sets the text under the title.
func (e *Embed) SetDescription(text string) { e.description = cut(text, maxEmbedDescription) }

// SetColor sets the embed's side bar to an 0xRRGGBB color.
func (e *Embed) SetColor(rgb int) { e.color = rgb & 0xFFFFFF }

// AddField adds a titled block of text. Discord refuses an empty name or value: those become "-".
func (e *Embed) AddField(name, value string) {
	if len(e.fields) < maxEmbedFields {
		e.fields = append(e.fields, embedField{cut(orDash(name), maxFieldName), cut(orDash(value), maxFieldValue)})
	}
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// embedJSON is an embed as Discord reads it.
type embedJSON struct {
	Title       string       `json:"title,omitempty"`
	URL         string       `json:"url,omitempty"`
	Description string       `json:"description,omitempty"`
	Color       int          `json:"color"`
	Fields      []embedField `json:"fields,omitempty"`
}

// wire is e with link on its title, leaving out the fields that would take it past 6000 characters.
func (e *Embed) wire(link string) embedJSON {
	out := embedJSON{Title: e.title, URL: link, Description: e.description, Color: e.color}
	total := utf8.RuneCountInString(e.title) + utf8.RuneCountInString(e.description)
	for _, f := range e.fields {
		n := utf8.RuneCountInString(f.Name) + utf8.RuneCountInString(f.Value)
		if total+n > maxEmbedTotal {
			break
		}
		total += n
		out.Fields = append(out.Fields, f)
	}
	return out
}

// panelMessage is the body of the panel's create and edit requests and of a button's answer.
type panelMessage struct {
	Embeds          []embedJSON         `json:"embeds"`
	Components      []component         `json:"components"`
	AllowedMentions map[string][]string `json:"allowed_mentions"`
}

// component is an action row or a button.
type component struct {
	Type       int         `json:"type"`
	Components []component `json:"components,omitempty"`
	Style      int         `json:"style,omitempty"`
	Label      string      `json:"label,omitempty"`
	CustomID   string      `json:"custom_id,omitempty"`
	URL        string      `json:"url,omitempty"`
}

// Panel is the message a bot keeps in its channel.
type Panel struct {
	viewWrite sync.Mutex
	bot       *Bot
	db        *sql.DB
	link      string
	render    func(view string, e *Embed)
	refresh   func()

	sending sync.Mutex // one Update at a time

	mu        sync.Mutex // guards the fields below; never held across a Discord request
	messageID string     // "" before the first message
	view      string
	sent      [sha256.Size]byte // the body the message shows as last sent; zero: unknown
	presses   int               // button presses on the panel, so an Update racing one sends again next time
}

// KeepPanel makes b keep one panel message in its channel and answer its buttons. render writes a
// view (an id of the application's views) into e; refresh runs when the owner presses 새로고침;
// link is the dashboard page that the title and the link button open ("" for none). The message
// id and the view are read back from db; a panel stored for another channel is left there and a
// new one is posted. Call it before Register. A bot whose application has no views gets nil.
func (b *Bot) KeepPanel(db *sql.DB, link string, render func(view string, e *Embed), refresh func()) *Panel {
	if len(b.app.views) == 0 {
		return nil
	}
	p := &Panel{bot: b, db: db, link: link, render: render, refresh: refresh, view: b.app.views[0].id}
	var channel, message, view string
	err := db.QueryRow(`SELECT channel_id, message_id, view FROM discord_panels WHERE bot = ?`, b.app.key).Scan(&channel, &message, &view)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		log.Printf("%s panel: %v", b.app.name, err)
	default:
		if channel == b.channelID && snowflakeRE.MatchString(message) {
			p.messageID = message
		}
		if b.app.hasView(view) {
			p.view = view
		}
	}
	b.panel = p
	return p
}

// Update shows the latest content in the panel's view: it edits the message when the text
// changed, and posts one when there is none yet or the old one is gone (404). A new message is
// pinned when the bot may pin in the channel. A failure is logged and the next Update tries again.
func (p *Panel) Update(ctx context.Context) {
	p.sending.Lock()
	defer p.sending.Unlock()
	if err := p.update(ctx); err != nil {
		log.Printf("%s panel: %v", p.bot.app.name, err)
	}
}

func (p *Panel) update(ctx context.Context) error {
	p.mu.Lock()
	id, presses := p.messageID, p.presses
	body, sum, err := p.message(p.view)
	same := id != "" && sum == p.sent
	p.mu.Unlock()
	if err != nil || same {
		return err
	}
	messages := "/channels/" + p.bot.channelID + "/messages"
	if id != "" {
		err := p.bot.call(ctx, http.MethodPatch, messages+"/"+id, body, nil)
		if err == nil {
			p.mu.Lock()
			p.remember(sum, presses)
			p.mu.Unlock()
			return nil
		}
		if !isStatus(err, http.StatusNotFound) {
			return err
		}
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := p.bot.call(ctx, http.MethodPost, messages, body, &created); err != nil {
		return err
	}
	if !snowflakeRE.MatchString(created.ID) {
		return fmt.Errorf("discord POST: no message id in the answer")
	}
	p.viewWrite.Lock()
	p.mu.Lock()
	p.messageID = created.ID
	p.remember(sum, presses)
	view := p.view
	p.mu.Unlock()
	_, storeErr := p.db.ExecContext(ctx,
		`INSERT INTO discord_panels (bot, channel_id, message_id, view) VALUES (?1, ?2, ?3, ?4)
		 ON CONFLICT (bot) DO UPDATE SET channel_id = ?2, message_id = ?3, view = ?4`,
		p.bot.app.key, p.bot.channelID, created.ID, view)
	p.viewWrite.Unlock()
	// Pinning needs the Pin Messages permission, which the invite does not ask for: without it
	// (403) the panel stays unpinned.
	if err := p.bot.call(ctx, http.MethodPut, messages+"/pins/"+created.ID, nil, nil); err != nil && !isStatus(err, http.StatusForbidden) {
		log.Printf("%s panel pin: %v", p.bot.app.name, err)
	}
	return storeErr
}

// remember records sum as what the message shows, unless a button press redrew it since the
// request was built: then which one Discord applied last is unknown and the next Update sends
// again. Call it with p.mu held.
func (p *Panel) remember(sum [sha256.Size]byte, presses int) {
	if p.presses == presses {
		p.sent = sum
	} else {
		p.sent = [sha256.Size]byte{}
	}
}

// message renders view into the panel's body and its digest. Call it with p.mu held.
func (p *Panel) message(view string) ([]byte, [sha256.Size]byte, error) {
	var e Embed
	p.render(view, &e)
	body, err := json.Marshal(panelMessage{Embeds: []embedJSON{e.wire(p.link)}, Components: p.buttons(view), AllowedMentions: noMentions})
	return body, sha256.Sum256(body), err
}

// buttons are the view buttons with the shown one highlighted, then 새로고침 and the link.
func (p *Panel) buttons(view string) []component {
	views := make([]component, len(p.bot.app.views))
	for i, v := range p.bot.app.views {
		style := buttonSecondary
		if v.id == view {
			style = buttonPrimary
		}
		views[i] = component{Type: componentButton, Style: style, Label: v.label, CustomID: panelPrefix + v.id}
	}
	tools := []component{{Type: componentButton, Style: buttonSecondary, Label: refreshLabel, CustomID: refreshID}}
	if p.bot.execute != nil {
		for idx, c := range globalControls {
			tools = append(tools, component{Type: componentButton, Style: buttonSecondary, Label: c.Label, CustomID: fmt.Sprintf("act:all:%s:%d", p.bot.gateNonce, idx)})
		}
	}
	if p.link != "" {
		tools = append(tools, component{Type: componentButton, Style: buttonLink, Label: linkLabel, URL: p.link})
	}
	rows := []component{{Type: componentRow, Components: views}, {Type: componentRow, Components: tools}}
	if p.bot.setAutoStart != nil {
		toggle := component{Type: componentButton, Style: buttonSuccess, Label: "자동 시작 켜기", CustomID: autoStartPrefix + "on"}
		if p.bot.autoStart() {
			toggle = component{Type: componentButton, Style: buttonSecondary, Label: "자동 시작 끄기", CustomID: autoStartPrefix + "off"}
		}
		rows = append(rows, component{Type: componentRow, Components: []component{toggle}})
	}
	return rows
}

// press answers the owner's button on the message messageID and returns its new body. A view
// button shows its view; 새로고침 (view "") asks for a pull and shows the latest stored content
// again.
func (p *Panel) press(view, messageID string) ([]byte, error) {
	if view == "" && p.refresh != nil {
		p.refresh()
	}
	return p.show(view, messageID)
}

// show redraws the message messageID in view ("" keeps the panel's). On the panel the view is
// kept for the next Update; an older panel message is only redrawn ("" there shows the first view).
func (p *Panel) show(view, messageID string) ([]byte, error) {
	p.mu.Lock()
	panel := messageID != "" && messageID == p.messageID
	switch {
	case view != "":
	case panel:
		view = p.view
	default:
		view = p.bot.app.views[0].id
	}
	body, sum, err := p.message(view)
	if err != nil || !panel {
		p.mu.Unlock()
		return body, err
	}
	changed := view != p.view
	p.view, p.sent = view, sum
	p.presses++
	p.mu.Unlock()
	if changed {
		p.viewWrite.Lock()
		defer p.viewWrite.Unlock()
		// A newer press may have arrived while waiting to persist the view.
		p.mu.Lock()
		view, key, id := p.view, p.bot.app.key, p.messageID
		p.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := p.db.ExecContext(ctx, `UPDATE discord_panels SET view = ? WHERE bot = ? AND message_id = ?`, view, key, id); err != nil {
			log.Printf("%s panel: %v", p.bot.app.name, err)
		}
	}
	return body, nil
}
