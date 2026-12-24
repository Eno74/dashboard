package serverstatus

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const (
	// unitConfirm and levelConfirm are how many readings in a row (a minute apart) a service or
	// the verdict must keep a new state before an alert: a restart or a spike across a threshold
	// stays quiet.
	unitConfirm  = 2
	levelConfirm = 3
	// alertCooldown is how long the same item stays quiet after bad news, unless it gets worse.
	// Recoveries always go out, so a flapping item costs at most one pair per cooldown.
	alertCooldown = 30 * time.Minute
	// alertReasons is how many reasons a verdict alert names.
	alertReasons = 3
)

// alertItem is what the channel was told about one service or the verdict. Ranks: 0 up or ok,
// higher is worse (a service: 1 down; the verdict: 1 warn, 2 problem).
type alertItem struct {
	told       int       // rank last announced; every item starts as told up/ok, so a start sends nothing good
	seen       int       // rank of the latest readings
	streak     int       // readings in a row at seen
	warnedAt   time.Time // when the last bad news went out
	warnedRank int
}

// alerter turns readings into alert messages. Only collect touches it (one goroutine).
type alerter struct {
	send  func(ctx context.Context, text string) error
	page  string // the #/server address the messages link to
	items map[string]*alertItem
}

type alert struct {
	item  *alertItem
	rank  int
	worse bool
	text  string
}

// SendAlerts makes every reading after this call check for alerts and pass them to send, with
// page (the dashboard's #/server address) as the link; /status (Summary) links there too. Call it
// before Run.
func (s *Server) SendAlerts(page string, send func(ctx context.Context, text string) error) {
	s.page = page
	s.alerts = &alerter{send: send, page: page, items: map[string]*alertItem{}}
}

// observe sends the alerts st calls for. A message that fails to send is tried again at the next
// reading: the item keeps what the channel was last told.
func (a *alerter) observe(ctx context.Context, st *Status, now time.Time) {
	for _, al := range a.decide(st, now) {
		if err := a.send(ctx, al.text); err != nil {
			log.Printf("server status alert: %v", err)
			continue
		}
		al.item.told = al.rank
		if al.worse {
			al.item.warnedAt, al.item.warnedRank = now, al.rank
		}
	}
}

// decide lists the alerts of one reading: a watched service going down or up again, and the
// verdict of the figures getting worse or back to ok. A service down is left out of the verdict
// here because it has its own alert, an old backup because the contest VM alerts about it.
func (a *alerter) decide(st *Status, now time.Time) []alert {
	var out []alert
	at := now.In(shared.Seoul).Format("15:04")
	for _, u := range st.Units {
		if u.Up == nil {
			continue // unreadable: neither up nor down
		}
		rank := 0
		if !*u.Up {
			rank = 1
		}
		item, worse, ok := a.step("unit:"+u.Name, rank, unitConfirm, now)
		if !ok {
			continue
		}
		text := fmt.Sprintf("🟢 서비스 다시 켜짐: %s (%s) · %s", u.Name, u.State, at)
		if worse {
			text = fmt.Sprintf("🔴 서비스 꺼짐: %s (%s) · %s", u.Name, u.State, at)
		}
		out = append(out, alert{item: item, rank: rank, worse: worse, text: a.withLink(text)})
	}

	level, reasons := figureVerdict(slices.DeleteFunc(slices.Clone(st.Reasons), func(r Reason) bool { return r.Metric == "backup" }))
	rank := levelRank[level]
	item, worse, ok := a.step("level", rank, levelConfirm, now)
	if ok {
		text := "🟢 서버 상태 정상으로 돌아옴 · " + at
		if worse {
			text = fmt.Sprintf("%s 서버 %s: %s · %s", levelIcon[level], levelWord[level], reasonList(reasons, alertReasons), at)
		}
		out = append(out, alert{item: item, rank: rank, worse: worse, text: a.withLink(text)})
	}
	return out
}

// step counts one reading of an item at rank and says whether to send: worse news once the new
// rank has held for confirm readings and the item is out of its cooldown (or worse than its last
// bad news), and a recovery once it is back at 0. Getting better without reaching 0 sends nothing.
func (a *alerter) step(key string, rank, confirm int, now time.Time) (item *alertItem, worse, send bool) {
	item = a.items[key]
	if item == nil {
		item = &alertItem{}
		a.items[key] = item
	}
	if rank == item.seen {
		item.streak++
	} else {
		item.seen, item.streak = rank, 1
	}
	if item.streak < confirm || rank == item.told {
		return item, false, false
	}
	switch {
	case rank > item.told:
		quiet := !item.warnedAt.IsZero() && now.Sub(item.warnedAt) < alertCooldown && rank <= item.warnedRank
		return item, true, !quiet
	case rank == 0:
		return item, false, true
	default:
		item.told = rank
		return item, false, false
	}
}

func (a *alerter) withLink(text string) string {
	if a.page == "" {
		return text
	}
	return text + "\n자세히: <" + a.page + ">"
}

var (
	levelRank = map[Level]int{LevelOK: 0, LevelWarn: 1, LevelProblem: 2}
	levelIcon = map[Level]string{LevelOK: "🟢", LevelWarn: "🟠", LevelProblem: "🔴"}
	levelWord = map[Level]string{LevelOK: "정상", LevelWarn: "주의", LevelProblem: "문제"}
)

// figureVerdict is the verdict of the reasons other than a service down, worst reasons first.
func figureVerdict(all []Reason) (Level, []Reason) {
	level := LevelOK
	var problems, warnings []Reason
	for _, r := range all {
		switch {
		case r.Metric == "unit":
		case r.Level == LevelProblem:
			problems = append(problems, r)
			level = LevelProblem
		default:
			warnings = append(warnings, r)
			if level == LevelOK {
				level = LevelWarn
			}
		}
	}
	return level, append(problems, warnings...)
}

// reasonList names up to limit reasons, then how many more there are.
func reasonList(reasons []Reason, limit int) string {
	parts := make([]string, 0, min(len(reasons), limit)+1)
	for i, r := range reasons {
		if i == limit {
			parts = append(parts, fmt.Sprintf("외 %d개", len(reasons)-limit))
			break
		}
		parts = append(parts, reasonText(r))
	}
	return strings.Join(parts, ", ")
}

var metricWord = map[string]string{"cpu": "CPU", "memory": "메모리", "disk": "디스크", "temperature": "온도"}

// reasonText is one reason with its figure and threshold: "메모리 88% (기준 85%)".
func reasonText(r Reason) string {
	switch r.Metric {
	case "unit":
		return r.Name + " 꺼짐"
	case "unit-run":
		return r.Name + " 마지막 실행 실패"
	case "unit-unknown":
		return r.Name + " 상태를 읽지 못함"
	case "report":
		return r.Name + " 계정 상태 보고 없음"
	case "backup":
		return fmt.Sprintf("마지막 백업 성공 %.0f시간 전 (기준 %.0f시간)", *r.Value, *r.Limit)
	}
	label := metricWord[r.Metric]
	if r.Name != "" {
		label += " " + r.Name
	}
	if r.Value == nil || r.Limit == nil {
		return label
	}
	unit := "%"
	if r.Metric == "temperature" {
		unit = "°C"
	}
	return fmt.Sprintf("%s %.0f%s (기준 %s%s)", label, *r.Value, unit, strconv.FormatFloat(*r.Limit, 'f', -1, 64), unit)
}

// Summary is the /status answer: the verdict, CPU, memory, graphics card and disks, the services that are down
// and the other reasons, from the latest reading.
func (s *Server) Summary() string {
	s.mu.Lock()
	st := s.latest
	s.mu.Unlock()
	if st == nil {
		return "서버 상태를 아직 읽지 않았습니다. 잠시 뒤 다시 확인해 주세요."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s 서버 %s · %s 기준\n", levelIcon[st.Level], levelWord[st.Level],
		time.UnixMilli(st.At).In(shared.Seoul).Format("15:04"))

	figures := make([]string, 0, 4)
	if st.CPU.Percent != nil {
		figures = append(figures, fmt.Sprintf("CPU %.0f%%", *st.CPU.Percent))
	} else {
		figures = append(figures, "CPU 측정 중")
	}
	if st.Memory != nil {
		figures = append(figures, fmt.Sprintf("메모리 %.0f%%", st.Memory.Percent))
	}
	if st.GPU != nil && st.GPU.Percent != nil {
		figures = append(figures, fmt.Sprintf("그래픽카드 %.0f%%", *st.GPU.Percent))
	}
	if len(st.Disks) > 0 {
		disks := make([]string, len(st.Disks))
		for i, d := range st.Disks {
			disks[i] = fmt.Sprintf("%s %.0f%%", d.Mount, d.Percent)
		}
		figures = append(figures, "디스크 "+strings.Join(disks, ", "))
	}
	b.WriteString(strings.Join(figures, " · "))

	var down []string
	for _, u := range st.Units {
		if u.Up != nil && !*u.Up {
			down = append(down, u.Name)
		}
	}
	switch {
	case len(st.Units) == 0:
	case len(down) == 0:
		b.WriteString("\n꺼진 서비스: 없음")
	default:
		b.WriteString("\n꺼진 서비스: " + strings.Join(down, ", "))
	}
	if _, reasons := figureVerdict(st.Reasons); len(reasons) > 0 {
		b.WriteString("\n이유: " + reasonList(reasons, len(reasons)))
	}
	if s.page != "" {
		b.WriteString("\n자세히: <" + s.page + ">")
	}
	return b.String()
}
