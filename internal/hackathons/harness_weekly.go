package hackathons

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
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
	// The most characters of a contest's title, of its lines, and of one point to check.
	weeklyTitle     = 100
	weeklyBuild     = 45
	weeklyPrize     = 35
	weeklyCheckLine = 45
	weeklyCheck     = 25
	// weeklyElsewhere stands for a text that has no short form.
	weeklyElsewhere = "공식 링크에서 확인"
	// maxWeeklyLink: a longer official link is left out, so three of them always fit.
	maxWeeklyLink = 250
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

// weeklyMessage is round as one Discord message: a few short lines per contest, the rest is behind
// the official link. Texts are shortened to whole phrases (weeklyPhrase), never cut inside one.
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
	text := weeklyList(contests, now)
	if utf8.RuneCountInString(text) > maxWeeklyMessage {
		// Long links next to texts full of marks to escape: the links stay, the texts go.
		bare := slices.Clone(contests)
		for i := range bare {
			bare[i].Build, bare[i].Prize, bare[i].Checks = weeklyElsewhere, weeklyElsewhere, []string{weeklyElsewhere}
		}
		text = weeklyList(bare, now)
	}
	return text
}

// weeklyList writes the contests of a round under one heading.
func weeklyList(contests []weeklyContest, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🏁 이번 주 공모전 %d개", len(contests))
	for i, c := range contests {
		deadline := c.Deadline
		if at, err := time.Parse(time.RFC3339, c.Deadline); err == nil {
			deadline = at.In(shared.Seoul).Format("2006-01-02 15:04")
		}
		title := weeklyPhrase(c.Title, weeklyTitle)
		if title == "" {
			title = lastWord(c.Title, weeklyTitle)
		}
		fmt.Fprintf(&b, "\n\n**%d\\. %s**", i+1, mdText(title, weeklyTitle))
		fmt.Fprintf(&b, "\n마감: %s (%s)", mdText(deadline, maxHarnessTime), harnessDday(&deadline, now))
		fmt.Fprintf(&b, "\n만드는 것: %s", mdText(cmp.Or(weeklyPhrase(c.Build, weeklyBuild), weeklyElsewhere), weeklyBuild))
		fmt.Fprintf(&b, "\n상: %s", mdText(cmp.Or(weeklyPhrase(c.Prize, weeklyPrize), weeklyElsewhere), weeklyPrize))
		fmt.Fprintf(&b, "\n확인할 점: %s", mdText(weeklyChecks(c.Checks), maxWeeklyMessage))
		fmt.Fprintf(&b, "\n공식 링크: %s", weeklyLink(c.URL))
	}
	return b.String()
}

// weeklyPhrase is s in at most limit characters without breaking a phrase: s itself when it fits,
// else without what stands in parentheses, else its first phrases up to a comma, semicolon, slash
// or full stop. "" when not even the first phrase fits.
func weeklyPhrase(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '(' || r == '[':
			depth++
		case (r == ')' || r == ']') && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	s = strings.Join(strings.Fields(b.String()), " ")
	for utf8.RuneCountInString(s) > limit || weeklyDangling.MatchString(s) {
		i := max(strings.LastIndex(s, ", "), strings.LastIndex(s, "; "), strings.LastIndex(s, " / "), strings.LastIndex(s, ". "))
		if i < 0 {
			return ""
		}
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// weeklyDangling matches a phrase that ends in a connective and so needs what followed it.
var weeklyDangling = regexp.MustCompile(`(?:[하되이들내쓰]고|며|지만|는데|거나|하면|되면|이면|해서| 및| 또는)$`)

// lastWord is s up to the last space that keeps it within limit characters.
func lastWord(s string, limit int) string {
	runes := []rune(s)
	head := string(runes[:min(len(runes), limit)])
	if i := strings.LastIndex(head, " "); i > 0 && len(runes) > limit {
		return head[:i]
	}
	return head
}

// weeklyChecks is what to check in one line: the points that are short enough, whole, and how many
// more there are. A point is never shortened: half a condition says something else.
func weeklyChecks(checks []string) string {
	if len(checks) == 0 {
		return "공고에 걸리는 조건 없음"
	}
	var shown []string
	size := 0
	for _, c := range checks {
		c = strings.Join(strings.Fields(c), " ")
		if n := utf8.RuneCountInString(c); n <= weeklyCheck && size+n <= weeklyCheckLine {
			shown = append(shown, c)
			size += n + 2
		}
	}
	line := strings.Join(shown, ", ")
	switch rest := len(checks) - len(shown); {
	case rest == 0:
		return line
	case len(shown) == 0:
		return fmt.Sprintf("%d가지, 공식 링크에서 확인", rest)
	default:
		return fmt.Sprintf("%s, 그 밖에 %d가지는 공식 링크에서 확인", line, rest)
	}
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
