package serverstatus

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

func (m *machine) load(one float64) {
	m.write(m.proc, "loadavg", fmt.Sprintf("%.2f 0.40 0.30 2/400 1234\n", one))
}

// rss writes a process of alice with kb of resident memory.
func (m *machine) rss(pid, name string, kb int) {
	m.process(pid, name, "1000", fmt.Sprintf("%d kB", kb))
}

func reasonTexts(st *Status) []string {
	texts := []string{}
	for _, r := range st.Reasons {
		texts = append(texts, reasonText(r))
	}
	return texts
}

// expectTick collects once and compares the verdict's reasons and the alerts sent by it.
func (f *fixture) expectTick(t *testing.T, step string, sent *[]string, reasons, alerts []string) {
	t.Helper()
	before := len(*sent)
	st := f.tick()
	if got := reasonTexts(st); !slices.Equal(got, reasons) {
		t.Fatalf("%s: reasons = %q, want %q", step, got, reasons)
	}
	if want := map[bool]Level{true: LevelProblem, false: LevelOK}[len(reasons) > 0]; st.Level != want {
		t.Fatalf("%s: level = %s, want %s", step, st.Level, want)
	}
	got := (*sent)[before:]
	at := " · " + f.now.Add(9*time.Hour).Format("15:04")
	want := slices.Clone(alerts)
	for i := range want {
		want[i] += at
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s: alerts = %q, want %q", step, got, want)
	}
}

// A load over 32 is a problem once it lasted 10 minutes; 32 itself, a shorter stretch and one that
// was interrupted are not. The end is told once.
func TestLoadHeld(t *testing.T) {
	f := newFixture(t, "")
	sent := f.withAlerts()
	f.m.load(32)
	for i := range 15 {
		f.expectTick(t, fmt.Sprintf("at the limit %d", i), sent, []string{}, nil)
	}
	f.m.load(32.01)
	for i := range 10 { // 0 to 9 minutes
		f.expectTick(t, fmt.Sprintf("short stretch %d", i), sent, []string{}, nil)
	}
	f.m.load(31.9)
	f.expectTick(t, "interrupted", sent, []string{}, nil)
	f.m.load(96.5)
	for i := range 10 {
		f.expectTick(t, fmt.Sprintf("second stretch %d", i), sent, []string{}, nil)
	}
	high := []string{"부하 96.5 (기준 32, 10분 이상)"}
	f.expectTick(t, "10 minutes", sent, high, []string{"🔴 서버 문제: " + high[0]})
	f.expectTick(t, "still high", sent, high, nil)

	// An unreadable load is neither high nor over.
	_ = os.Remove(filepath.Join(f.m.proc, "loadavg"))
	f.expectTick(t, "unreadable", sent, []string{}, nil)
	f.m.load(96.5)
	f.expectTick(t, "readable again", sent, high, nil)

	f.m.load(3)
	f.expectTick(t, "over", sent, []string{}, []string{"🟢 서버 부하 내려감"})
	f.expectTick(t, "quiet", sent, []string{}, nil)
}

// One process above the limit is a problem that names it, its PID, account and size, never its
// arguments; each process is told about once, and so is its end.
func TestBigProcess(t *testing.T) {
	const limit = 8 * 1024 * 1024 // kB
	f := newFixture(t, "")
	sent := f.withAlerts()
	f.m.rss("400", "omp", limit)
	f.expectTick(t, "at the limit", sent, []string{}, nil)
	f.expectTick(t, "at the limit again", sent, []string{}, nil)

	f.m.rss("400", "omp", limit+4)
	omp := "프로세스 메모리 omp (PID 400, alice) 8.0 GB (기준 8.0 GB)"
	f.expectTick(t, "over once", sent, []string{omp}, nil)
	f.expectTick(t, "over twice", sent, []string{omp}, []string{"🔴 서버 문제: " + omp})
	body := testutil.Body(t, f.owner, http.MethodGet, "/api/server-status", "", http.StatusOK)
	if !strings.Contains(body, `"metric":"process","name":"omp (PID 400, alice)","value":8589938688,"limit":8589934592`) || strings.Contains(body, "hunter2") {
		t.Fatalf("body = %s", body)
	}

	// The first being told does not hide a second one.
	f.m.rss("401", "python", 2*limit)
	python := "프로세스 메모리 python (PID 401, alice) 16.0 GB (기준 8.0 GB)"
	f.expectTick(t, "second once", sent, []string{python, omp}, nil)
	f.expectTick(t, "second twice", sent, []string{python, omp}, []string{"🔴 서버 문제: " + python})

	f.m.rss("400", "omp", limit)
	_ = os.RemoveAll(filepath.Join(f.m.proc, "401"))
	f.expectTick(t, "gone once", sent, []string{}, nil)
	f.expectTick(t, "gone twice", sent, []string{}, []string{
		"🟢 프로세스 메모리 문제 풀림: omp (PID 400, alice)", "🟢 프로세스 메모리 문제 풀림: python (PID 401, alice)"})
	for range 30 {
		f.expectTick(t, "quiet", sent, []string{}, nil)
	}
	for key := range f.s.alerts.items {
		if strings.HasPrefix(key, "process:") {
			t.Fatalf("%s is still remembered", key)
		}
	}
}

func TestProcessLimitSetting(t *testing.T) {
	for raw, want := range map[string]float64{"": 8, " 6 ": 6, "6.5": 6.5, "0": 8, "-1": 8, "6GB": 8, "NaN": 8, "Inf": 8} {
		t.Setenv(processLimitEnv, raw)
		if got := loadProcessLimit(); got != want*gib {
			t.Errorf("%q = %v GB, want %v", raw, got/gib, want)
		}
	}
	t.Setenv(processLimitEnv, "6")
	f := newFixture(t, "")
	f.m.rss("400", "omp", 6*1024*1024+4)
	if got := reasonTexts(f.tick()); !slices.Equal(got, []string{"프로세스 메모리 omp (PID 400, alice) 6.0 GB (기준 6.0 GB)"}) {
		t.Fatalf("reasons = %q", got)
	}
}

// frozen listens but never accepts: the kernel completes the connections, as for a stopped process.
func frozen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	conn, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatalf("the frozen server must take connections: %v", err)
	}
	_ = conn.Close()
	return "http://" + l.Addr().String()
}

// refused is an address nothing listens on.
func refused(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	return "http://" + l.Addr().String()
}

func answering(t *testing.T, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/")
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Orca is a problem after three readings without an HTTP answer from any address; an open
// connection is no answer, and one or two misses (a restart) stay quiet.
func TestOrca(t *testing.T) {
	f := newFixture(t, "")
	f.s.orcaClient.Timeout = 100 * time.Millisecond
	sent := f.withAlerts()
	up := []string{refused(t), answering(t, http.StatusNotFound)}
	down := []string{refused(t), frozen(t)}

	f.s.orcaURLs = up
	f.expectTick(t, "one of two answers", sent, []string{}, nil)
	f.s.orcaURLs = down
	f.expectTick(t, "restart 1", sent, []string{}, nil)
	f.expectTick(t, "restart 2", sent, []string{}, nil)
	f.s.orcaURLs = up
	f.expectTick(t, "restarted", sent, []string{}, nil)

	f.s.orcaURLs = down
	f.expectTick(t, "miss 1", sent, []string{}, nil)
	f.expectTick(t, "miss 2", sent, []string{}, nil)
	gone := []string{"Orca 응답 없음"}
	f.expectTick(t, "miss 3", sent, gone, []string{"🔴 서버 문제: Orca 응답 없음"})
	f.expectTick(t, "miss 4", sent, gone, nil)
	f.s.orcaURLs = []string{answering(t, http.StatusInternalServerError), frozen(t)}
	f.expectTick(t, "back", sent, []string{}, []string{"🟢 Orca 다시 응답함"})
	f.expectTick(t, "quiet", sent, []string{}, nil)

	// A redirect is an answer, wherever it leads.
	f.s.orcaURLs = []string{answering(t, http.StatusFound)}
	for range 3 {
		f.expectTick(t, "redirect", sent, []string{}, nil)
	}
}

func TestParseOrcaURLs(t *testing.T) {
	got := parseOrcaURLs(" http://127.0.0.1:6768, http://127.0.0.1:6800/ ,,127.0.0.1:6800,ftp://a,http://,https://orca.example.com")
	if want := []string{"http://127.0.0.1:6768", "http://127.0.0.1:6800/", "https://orca.example.com"}; !slices.Equal(got, want) {
		t.Fatalf("urls = %q", got)
	}
	if got := parseOrcaURLs(""); got != nil {
		t.Fatalf("empty = %q", got)
	}
}

// A sign is told even while the verdict is already a problem for another reason, and stays out of
// that verdict's own alerts.
func TestSignBesideOtherProblem(t *testing.T) {
	f := newFixture(t, "")
	sent := f.withAlerts()
	f.m.write(f.m.proc, "meminfo", "MemTotal: 100 kB\nMemAvailable: 3 kB\n")
	memory := "메모리 97% (기준 95%)"
	f.tick()
	f.tick()
	f.expectTick(t, "memory", sent, []string{memory}, []string{"🔴 서버 문제: " + memory})
	f.m.load(80)
	for range 10 {
		f.expectTick(t, "load rising", sent, []string{memory}, nil)
	}
	high := "부하 80.0 (기준 32, 10분 이상)"
	f.expectTick(t, "load held", sent, []string{high, memory}, []string{"🔴 서버 문제: " + high})
	if got := f.s.Summary(); !strings.Contains(got, "\n이유: "+high+", "+memory) {
		t.Fatalf("summary = %q", got)
	}
	f.m.write(f.m.proc, "meminfo", "MemTotal: 100 kB\nMemAvailable: 50 kB\n")
	f.tick()
	f.tick()
	f.expectTick(t, "memory over", sent, []string{high}, []string{"🟢 다른 수치는 정상으로 돌아옴, 남은 문제: " + high})
}
