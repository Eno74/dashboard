package serverstatus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const testPage = "https://dash.example.com/#/server"

// alertBench feeds made-up readings a minute apart to an alerter and keeps what it sent.
type alertBench struct {
	t    *testing.T
	a    *alerter
	now  time.Time
	sent []string
	fail bool
}

func newAlertBench(t *testing.T) *alertBench {
	b := &alertBench{t: t, now: time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)} // 12:00 in Seoul
	s := &Server{}
	s.SendAlerts(testPage, func(_ context.Context, text string) error {
		if b.fail {
			return errors.New("discord POST: status 503")
		}
		b.sent = append(b.sent, text)
		return nil
	})
	b.a = s.alerts
	return b
}

// reading is one collect: web up or down, and the memory percentage judged against 85,95.
func (b *alertBench) reading(webUp bool, memory float64) []string {
	b.t.Helper()
	st := &Status{Units: []Unit{{Name: "web", Up: &webUp, State: map[bool]string{true: "active (running)", false: "failed"}[webUp]}},
		Memory: &Memory{Percent: memory}}
	st.Level, st.Reasons = Judge(st, defaultThresholds)
	before := len(b.sent)
	b.a.observe(context.Background(), st, b.now)
	b.now = b.now.Add(time.Minute)
	return b.sent[before:]
}

// readings runs n identical readings and returns what they sent.
func (b *alertBench) readings(n int, webUp bool, memory float64) []string {
	b.t.Helper()
	var out []string
	for range n {
		out = append(out, b.reading(webUp, memory)...)
	}
	return out
}

func expectSent(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s sent %q, want %d messages", what, got, len(want))
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) || !strings.HasSuffix(got[i], "\n자세히: <"+testPage+">") {
			t.Fatalf("%s sent %q, want %q…", what, got[i], w)
		}
	}
}

// A start with everything fine sends nothing, and neither does a service that restarts within a
// minute or a figure that touches its threshold once.
func TestAlertsQuietStartAndBlips(t *testing.T) {
	b := newAlertBench(t)
	expectSent(t, "fine start", b.readings(5, true, 40))
	expectSent(t, "one reading down", b.reading(false, 40))
	expectSent(t, "back up", b.readings(3, true, 40))
	for range 10 { // memory flaps across 85 every reading
		expectSent(t, "flapping memory", append(b.reading(true, 86), b.reading(true, 84)...))
	}
	expectSent(t, "two readings over", b.readings(2, true, 88))
	expectSent(t, "back under", b.readings(5, true, 40))
}

// A service that stays down is announced once, its recovery once; going down again within the
// cooldown stays quiet until the cooldown is over.
func TestAlertsServiceDown(t *testing.T) {
	b := newAlertBench(t)
	b.reading(true, 40)
	expectSent(t, "first down reading", b.reading(false, 40))
	// A service down is a problem verdict, but only the service alert goes out.
	expectSent(t, "second down reading", b.reading(false, 40), "🔴 서비스 꺼짐: web (failed) · 12:02")
	expectSent(t, "still down", b.readings(10, false, 40))
	expectSent(t, "first up reading", b.reading(true, 40))
	expectSent(t, "second up reading", b.reading(true, 40), "🟢 서비스 다시 켜짐: web (active (running)) · 12:14")

	expectSent(t, "down again in cooldown", b.readings(10, false, 40))
	// 30 minutes after the first alert (12:02) the cooldown ends with web still down.
	expectSent(t, "cooldown over", b.readings(10, false, 40), "🔴 서비스 꺼짐: web (failed) · 12:32")
	// An unreadable service neither breaks nor counts toward a streak.
	unknown := &Status{Units: []Unit{{Name: "web", State: stateUnknown}}}
	b.a.observe(context.Background(), unknown, b.now)
	expectSent(t, "up after unknown", b.readings(2, true, 40), "🟢 서비스 다시 켜짐")
}

// The verdict is announced after three readings, again when it gets worse (cooldown or not),
// silently when it eases, and once more when it is back to ok.
func TestAlertsVerdict(t *testing.T) {
	b := newAlertBench(t)
	expectSent(t, "warn", b.readings(3, true, 88), "🟠 서버 주의: 메모리 88% (기준 85%) · 12:02")
	expectSent(t, "still warn", b.readings(5, true, 89))
	expectSent(t, "problem", b.readings(3, true, 97), "🔴 서버 문제: 메모리 97% (기준 95%) · 12:10")
	expectSent(t, "eases to warn", b.readings(3, true, 90))
	expectSent(t, "problem again in cooldown", b.readings(3, true, 97))
	expectSent(t, "ok", b.readings(3, true, 40), "🟢 서버 상태 정상으로 돌아옴 · 12:19")
}

// A message that could not be sent goes out at the next reading instead.
func TestAlertsRetryFailedSend(t *testing.T) {
	b := newAlertBench(t)
	b.fail = true
	expectSent(t, "while failing", b.readings(3, false, 40))
	b.fail = false
	expectSent(t, "after", b.reading(false, 40), "🔴 서비스 꺼짐: web (failed) · 12:03")
	expectSent(t, "then quiet", b.readings(3, false, 40))
}

func TestReasonList(t *testing.T) {
	v := func(f float64) *float64 { return &f }
	reasons := []Reason{
		{Level: LevelWarn, Metric: "unit-run", Name: "backup.timer"},
		{Level: LevelProblem, Metric: "unit", Name: "web"},
		{Level: LevelWarn, Metric: "disk", Name: "/data", Value: v(88.4), Limit: v(85)},
		{Level: LevelProblem, Metric: "temperature", Name: "Tctl", Value: v(91), Limit: v(90.5)},
		{Level: LevelWarn, Metric: "cpu", Value: v(86), Limit: v(85)},
	}
	level, rest := figureVerdict(reasons)
	if level != LevelProblem || len(rest) != 4 {
		t.Fatalf("verdict = %s %+v", level, rest)
	}
	want := "온도 Tctl 91°C (기준 90.5°C), backup.timer 마지막 실행 실패, 디스크 /data 88% (기준 85%), 외 1개"
	if got := reasonList(rest, 3); got != want {
		t.Fatalf("reasons = %q, want %q", got, want)
	}
}

// /status sums up the latest reading; the collector feeds the alerter.
func TestSummaryAndCollectAlerts(t *testing.T) {
	f := newFixture(t, "web=web.service")
	f.m.units["web.service"] = running("web.service", f.now.Unix())
	var sent []string
	f.s.SendAlerts(testPage, func(_ context.Context, text string) error { sent = append(sent, text); return nil })
	if got := f.s.Summary(); !strings.Contains(got, "아직") {
		t.Fatalf("summary before reading = %q", got)
	}

	f.tick() // baseline: no CPU figure yet
	if got := f.s.Summary(); !strings.Contains(got, "CPU 측정 중") {
		t.Fatalf("baseline summary = %q", got)
	}
	f.m.units["web.service"]["ActiveState"], f.m.units["web.service"]["SubState"] = "failed", "failed"
	f.tick()
	f.tick()
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "🔴 서비스 꺼짐: web (failed (failed)) · 21:03") {
		t.Fatalf("sent = %q", sent)
	}
	// The fixture's disk / is 70% used and memory 75%: below the thresholds.
	want := "🔴 서버 문제 · 21:03 기준\nCPU 0% · 메모리 75% · 디스크 / 74%, /boot 10%\n꺼진 서비스: web\n자세히: <" + testPage + ">"
	if got := f.s.Summary(); got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}
