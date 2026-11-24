package hackathons

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	contestkoreaDefaultBase = "https://www.contestkorea.com"
	// contestkoreaMaxItems is the cap and the 접수중 page size: that list runs earliest 접수
	// end first, so its rows past the cap could never be kept. 500 holds every open contest
	// (about 300) in one request.
	contestkoreaMaxItems     = 500
	contestkoreaUpcomingRows = 100
)

var (
	// Links in the list are relative to the list page; they always point at the public site,
	// whichever base the list was fetched from.
	contestkoreaListURL, _ = url.Parse(contestkoreaDefaultBase + "/sub/list.php")

	contestkoreaLink     = regexp.MustCompile(`<a href="([^"]*view\.php\?[^"]*)"`)
	contestkoreaStrNo    = regexp.MustCompile(`^\d+$`)
	contestkoreaCategory = regexp.MustCompile(`<span class="category">([^<]*)</span>`)
	contestkoreaTitle    = regexp.MustCompile(`<span class="txt">([^<]*)</span>`)
	contestkoreaHost     = regexp.MustCompile(`<strong>주최</strong>\s*\.([^<]*)</li>`)
	contestkoreaTarget   = regexp.MustCompile(`<strong>대상</strong>\s*\.([^<]*)</li>`)
	contestkoreaApply    = regexp.MustCompile(`<em>접수</em>([^<]*)</span>`)
	contestkoreaStatus   = regexp.MustCompile(`<span class="condition"[^>]*>([^<]*)</span>`)
	contestkoreaPeriod   = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})\s*~\s*(\d{1,2})\.(\d{1,2})$`)

	// contestkoreaHackathon matches titles naming a hackathon. Not 해커스: it is also an education brand.
	contestkoreaHackathon = regexp.MustCompile(`(?i)해커톤|hackathon`)
)

// contestkoreaFieldRules maps a category name to a contest field by the first keyword it
// contains; a category matching none is "etc". Keywords rather than whole names, since the
// site has renamed categories (IT•소프트웨어•게임 is gone; 학문•과학•IT, 아이디어•건축•창업,
// 미술•디자인•웹툰, 사진•영상•영화제, 네이밍•슬로건 and 문학•문예, 스포츠, ... remain).
var contestkoreaFieldRules = []struct{ keyword, field string }{
	{"소프트웨어", "it"},
	{"게임", "it"},
	{"과학", "science"},
	{"기획", "idea"},
	{"아이디어", "idea"},
	{"창업", "idea"},
	{"마케팅", "idea"},
	{"네이밍", "idea"},
	{"슬로건", "idea"},
	{"디자인", "design"},
	{"사진", "design"},
	{"영상", "design"},
	{"미술", "design"},
	{"캐릭터", "design"},
	{"웹툰", "design"},
}

// contestkoreaFields maps the row's category names and title to contest fields.
func contestkoreaFields(categories []string, title string) []string {
	fields := []string{}
	for _, name := range categories {
		field := "etc"
		for _, r := range contestkoreaFieldRules {
			if strings.Contains(name, r.keyword) {
				field = r.field
				break
			}
		}
		fields = append(fields, field)
	}
	return contestFields(fields, contestkoreaHackathon.MatchString(title))
}

// fetchContestKorea reads the 접수중 list of every contest category (earliest 접수 end first)
// and the 접수예정 list, concurrently, and keeps the contestkoreaMaxItems earliest ends. Only
// the 접수중 request failing fails the source.
func fetchContestKorea(ctx context.Context, base string) ([]Hackathon, error) {
	list := base + "/sub/list.php?int_gbn=1&page=1"
	openURL := list + "&Txt_sortkey=a.str_aedate&Txt_sortword=asc&displayrow=" + strconv.Itoa(contestkoreaMaxItems)
	upcomingURL := list + "&Txt_sortkey=a.str_asdate&Txt_sortword=desc&displayrow=" + strconv.Itoa(contestkoreaUpcomingRows)
	now := hackathonNow()
	var upcoming []Hackathon
	var wg sync.WaitGroup
	wg.Go(func() {
		if items, err := fetchContestKoreaPage(ctx, upcomingURL, now); err == nil {
			upcoming = items
		}
	})
	open, err := fetchContestKoreaPage(ctx, openURL, now)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for _, h := range slices.Concat(open, upcoming) {
		if !seen[h.ID] {
			seen[h.ID] = true
			out = append(out, h)
		}
	}
	// Ends are all YYYY-MM-DD, so text order is date order.
	sort.SliceStable(out, func(i, j int) bool { return out[i].End < out[j].End })
	return out[:min(len(out), contestkoreaMaxItems)], nil
}

// fetchContestKoreaPage fetches and parses one list page (see parseContestKorea).
func fetchContestKoreaPage(ctx context.Context, u string, now time.Time) ([]Hackathon, error) {
	body, err := fetchHackathonBody(ctx, "contestkorea", u, "text/html")
	if err != nil {
		return nil, err
	}
	items, err := parseContestKorea(body, now)
	if err != nil {
		log.Printf("contestkorea: %v", err)
		return nil, errHackathonUpstream
	}
	return items, nil
}

// parseContestKorea reads the rows of the list block (div.list_style_2) and returns those
// open or upcoming for 접수; a page without the list block is an error, since that means
// the structure changed.
func parseContestKorea(body []byte, now time.Time) ([]Hackathon, error) {
	_, block, ok := bytes.Cut(body, []byte(`<div class="list_style_2">`))
	if !ok {
		return nil, errors.New("no list block")
	}
	block, _, _ = bytes.Cut(block, []byte(`<div class="pagination">`))
	out := []Hackathon{}
	for _, row := range bytes.Split(block, []byte(`<div class="title">`))[1:] {
		if h, ok := contestkoreaRow(string(row), now); ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// contestkoreaRow maps one list row; ok is false for rows closed for 접수 and unreadable ones.
func contestkoreaRow(row string, now time.Time) (Hackathon, bool) {
	switch contestkoreaText(contestkoreaStatus, row) {
	case "접수중", "마감임박", "접수예정":
	default:
		return Hackathon{}, false
	}
	m := contestkoreaLink.FindStringSubmatch(row)
	title := contestkoreaText(contestkoreaTitle, row)
	if m == nil || title == "" {
		return Hackathon{}, false
	}
	ref, err := url.Parse(html.UnescapeString(m[1]))
	if err != nil {
		return Hackathon{}, false
	}
	link := contestkoreaListURL.ResolveReference(ref)
	strNo := link.Query().Get("str_no")
	if !contestkoreaStrNo.MatchString(strNo) || !isHTTPSURL(link.String()) {
		return Hackathon{}, false
	}
	start, end, ok := parseContestKoreaPeriod(contestkoreaText(contestkoreaApply, row), now)
	if !ok {
		return Hackathon{}, false
	}
	categories := []string{}
	for _, c := range contestkoreaCategory.FindAllStringSubmatch(row, -1) {
		if name := contestkoreaClean(c[1]); name != "" {
			categories = append(categories, name)
		}
	}
	targets := contestkoreaTargets(contestkoreaText(contestkoreaTarget, row))
	return Hackathon{
		ID:         "contestkorea:" + strNo,
		Source:     "contestkorea",
		Title:      title,
		URL:        link.String(),
		Host:       contestkoreaText(contestkoreaHost, row),
		Places:     []HackathonPlace{},
		Fields:     contestkoreaFields(categories, title),
		Tags:       categories,
		Targets:    contestTargets(targets),
		PeriodKind: "apply",
		Start:      &start,
		End:        end,
	}, true
}

// contestkoreaTargets splits 대상 ("대학생 , 대학원생"); 누구나 stands for the whole list
// that follows it, and "해당자 ▶" (see the detail page) is no target.
func contestkoreaTargets(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		switch {
		case part == "누구나":
			return []string{part}
		case part != "" && !strings.Contains(part, "▶"):
			out = append(out, part)
		}
	}
	return out
}

func contestkoreaText(re *regexp.Regexp, row string) string {
	if m := re.FindStringSubmatch(row); m != nil {
		return contestkoreaClean(m[1])
	}
	return ""
}

// contestkoreaClean unescapes entities and collapses the template's whitespace.
func contestkoreaClean(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

// parseContestKoreaPeriod parses "MM.DD~MM.DD", which carries no year. The end is the
// date closest to now (so a just-ended or next-year end both resolve), and the start
// falls in the end's year or the year before.
func parseContestKoreaPeriod(s string, now time.Time) (string, string, bool) {
	m := contestkoreaPeriod.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	n := make([]int, 4)
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	sm, sd, em, ed := n[0], n[1], n[2], n[3]
	if sm < 1 || sm > 12 || em < 1 || em > 12 {
		return "", "", false
	}
	now = now.In(shared.Seoul)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, shared.Seoul)
	var end time.Time
	for year := now.Year() - 1; year <= now.Year()+1; year++ {
		d := time.Date(year, time.Month(em), ed, 0, 0, 0, 0, shared.Seoul)
		if d.Day() != ed {
			continue
		}
		if end.IsZero() || d.Sub(today).Abs() < end.Sub(today).Abs() {
			end = d
		}
	}
	if end.IsZero() {
		return "", "", false
	}
	year := end.Year()
	if sm > em || sm == em && sd > ed {
		year--
	}
	start := time.Date(year, time.Month(sm), sd, 0, 0, 0, 0, shared.Seoul)
	if start.Day() != sd {
		return "", "", false
	}
	return start.Format(shared.DateLayout), end.Format(shared.DateLayout), true
}
