package hackathons

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The harness's weekly round (docs/architecture.md '주간 공모전 알림'): once a week the VM looks for
// contests worth entering and the export carries the last round. Each round becomes one message in
// the contest channel, once: harness_weekly keeps the ids of the rounds that went out, and a round
// is written there only after Discord took its message.

const (
	// weeklyShown is how many contests one message names, whatever the export lists.
	weeklyShown = 3
	// maxWeeklyListed and maxWeeklyChecks bound what is accepted.
	maxWeeklyListed = 20
	maxWeeklyChecks = 8
	maxWeeklyText   = 300
	// maxWeeklyMessage leaves room under Discord's 2000 characters.
	maxWeeklyMessage = 1900
	// maxWeeklyLink: a longer official link is left out, so three of them always fit.
	maxWeeklyLink = 300
)

var weeklyIDRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)

// weeklyRound is a validated round. Contests is empty unless Result is "found".
type weeklyRound struct {
	ID       string
	Result   string // found, none, skipped_usage, failed
	Contests []weeklyContest
}

// weeklyContest is one contest to tell the owner about; every text is untrusted.
type weeklyContest struct {
	Title, URL, Deadline, Build, Prize string
	Checks                             []string
}

// parseWeekly validates the export's weekly value; field names the first part that broke its rule.
func parseWeekly(raw json.RawMessage) (round *weeklyRound, field string) {
	var in struct {
		ID       string            `json:"id"`
		At       string            `json:"at"`
		Result   string            `json:"result"`
		Contests []json.RawMessage `json:"contests"`
	}
	if strictJSON(raw, &in) != nil {
		return nil, "shape"
	}
	switch {
	case !weeklyIDRe.MatchString(in.ID):
		return nil, "id"
	case len(in.At) > maxHarnessTime || !isRFC3339(in.At):
		return nil, "at"
	case in.Result != "found" && in.Result != "none" && in.Result != "skipped_usage" && in.Result != "failed":
		return nil, "result"
	case len(in.Contests) > maxWeeklyListed || (in.Result == "found") != (len(in.Contests) > 0):
		return nil, "contests"
	}
	round = &weeklyRound{ID: in.ID, Result: in.Result}
	for i, raw := range in.Contests {
		var c struct {
			ID       string   `json:"id"`
			Title    string   `json:"title"`
			URL      string   `json:"url"`
			Deadline string   `json:"deadline"`
			Build    string   `json:"build"`
			Prize    string   `json:"prize"`
			Checks   []string `json:"checks"`
		}
		ok := strictJSON(raw, &c) == nil && isHarnessID(c.ID) && harnessText(c.Title, 1, maxWeeklyText, false) &&
			(c.URL == "" || isHarnessURL(c.URL)) && isHarnessTime(c.Deadline) && harnessText(c.Build, 0, maxWeeklyText, false) &&
			harnessText(c.Prize, 0, maxWeeklyText, false) && len(c.Checks) <= maxWeeklyChecks
		for _, check := range c.Checks {
			ok = ok && harnessText(check, 1, maxWeeklyText, false)
		}
		if !ok {
			return nil, fmt.Sprintf("contests[%d]", i)
		}
		round.Contests = append(round.Contests, weeklyContest{c.Title, c.URL, c.Deadline, c.Build, c.Prize, c.Checks})
	}
	return round, ""
}

// SendWeeklyRounds makes every pull post the export's weekly round through post when it did not go
// out yet. post gets the round's id as the message's nonce. Call it before RunHarness.
func (s *Server) SendWeeklyRounds(post func(ctx context.Context, nonce, text string) error) {
	if s.harness != nil {
		s.harness.weekly = post
	}
}

// weeklyEvent posts round unless it went out before. A failed send is tried again with the next pull.
func (s *Server) weeklyEvent(ctx context.Context, round *weeklyRound, now time.Time) {
	if round == nil || s.harness.weekly == nil {
		return
	}
	var sent bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM harness_weekly WHERE round_id = ?)`, round.ID).Scan(&sent)
	if err == nil && !sent {
		if err = s.harness.weekly(ctx, round.ID, weeklyMessage(round, now)); err == nil {
			_, err = s.db.ExecContext(ctx, `INSERT INTO harness_weekly (round_id, sent_at) VALUES (?, ?)`, round.ID, now.UnixMilli())
		}
	}
	if err != nil {
		log.Printf("contest weekly round: %v", err)
	}
}

// weeklyMessage is round as one Discord message. Long texts are cut until it fits.
func weeklyMessage(round *weeklyRound, now time.Time) string {
	switch round.Result {
	case "none":
		return "🏁 이번 주는 없음"
	case "skipped_usage":
		return "🏁 이번 주 공모전 찾기는 건너뜀: 구독의 5시간 사용률이 70% 이상"
	case "failed":
		return "🏁 이번 주 공모전 찾기 실패: VM의 주간 실행 로그를 확인해 주세요"
	}
	contests := round.Contests[:min(len(round.Contests), weeklyShown)]
	var text string
	for _, percent := range []int{100, 70, 45, 20} {
		var b strings.Builder
		fmt.Fprintf(&b, "🏁 이번 주 공모전 %d개", len(contests))
		for i, c := range contests {
			writeWeekly(&b, i+1, c, percent, now)
		}
		if text = b.String(); utf8.RuneCountInString(text) <= maxWeeklyMessage {
			break
		}
	}
	return text
}

// writeWeekly writes the nth contest with its texts cut to percent of their full length.
func writeWeekly(b *strings.Builder, n int, c weeklyContest, percent int, now time.Time) {
	part := func(s, empty string, limit int) string {
		if strings.TrimSpace(s) == "" {
			return empty
		}
		return mdText(s, limit*percent/100)
	}
	deadline := c.Deadline
	if at, err := time.Parse(time.RFC3339, c.Deadline); err == nil {
		deadline = at.In(shared.Seoul).Format("2006-01-02 15:04")
	}
	fmt.Fprintf(b, "\n\n**%d\\. %s**", n, part(c.Title, "", 100))
	fmt.Fprintf(b, "\n마감: %s (%s)", mdText(deadline, maxHarnessTime), harnessDday(&deadline, now))
	fmt.Fprintf(b, "\n만드는 것: %s", part(c.Build, "공고에서 확인", 160))
	fmt.Fprintf(b, "\n상: %s", part(c.Prize, "공고에서 확인", 100))
	fmt.Fprintf(b, "\n자격에서 확인할 점: %s", part(strings.Join(c.Checks, " / "), "공고에 걸리는 조건 없음", 240))
	fmt.Fprintf(b, "\n공식 링크: %s", weeklyLink(c.URL))
}

// weeklyLink is raw inside <…>, percent-encoded where Discord needs it, or a word when there is none to show.
func weeklyLink(raw string) string {
	if u, err := url.Parse(raw); err == nil && raw != "" {
		if s := u.String(); len(s) <= maxWeeklyLink && discordURLRe.MatchString(s) {
			return "<" + s + ">"
		}
	}
	return "대시보드의 통과 목록에서 확인"
}
