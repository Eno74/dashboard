package main

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	contestkoreaDefaultBase = "https://www.contestkorea.com"
	// 학문•과학•IT: the site's former IT•소프트웨어•게임 category (030510001) lists nothing.
	contestkoreaCategory = "030310001"
	contestkoreaPerPage  = 60
	contestkoreaMaxItems = 150
)

var (
	// Links in the list are relative to the list page; they always point at the public site,
	// whichever base the list was fetched from.
	contestkoreaListURL, _ = url.Parse(contestkoreaDefaultBase + "/sub/list.php")

	contestkoreaLink   = regexp.MustCompile(`<a href="([^"]*view\.php\?[^"]*)"`)
	contestkoreaStrNo  = regexp.MustCompile(`^\d+$`)
	contestkoreaField  = regexp.MustCompile(`<span class="category">([^<]*)</span>`)
	contestkoreaTitle  = regexp.MustCompile(`<span class="txt">([^<]*)</span>`)
	contestkoreaHost   = regexp.MustCompile(`<strong>주최</strong>\s*\.([^<]*)</li>`)
	contestkoreaTarget = regexp.MustCompile(`<strong>대상</strong>\s*\.([^<]*)</li>`)
	contestkoreaApply  = regexp.MustCompile(`<em>접수</em>([^<]*)</span>`)
	contestkoreaStatus = regexp.MustCompile(`<span class="condition"[^>]*>([^<]*)</span>`)
	contestkoreaPeriod = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})\s*~\s*(\d{1,2})\.(\d{1,2})$`)
)

// fetchContestKorea reads the category's 접수중 list (earliest 접수 end first; a second
// page only when the first is full) and its 접수예정 list. Only the first request failing
// fails the source.
func fetchContestKorea(ctx context.Context, base string) ([]Hackathon, error) {
	list := base + "/sub/list.php?int_gbn=1&Txt_bcode=" + contestkoreaCategory +
		"&displayrow=" + strconv.Itoa(contestkoreaPerPage)
	open := list + "&Txt_sortkey=a.str_aedate&Txt_sortword=asc&page="
	upcoming := list + "&Txt_sortkey=a.str_asdate&Txt_sortword=desc&page=1"
	now := hackathonNow()
	out := []Hackathon{}
	seen := map[string]bool{}
	add := func(items []Hackathon) {
		for _, h := range items {
			if !seen[h.ID] && len(out) < contestkoreaMaxItems {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	rows, items, err := fetchContestKoreaPage(ctx, open+"1", now)
	if err != nil {
		return nil, err
	}
	add(items)
	if rows >= contestkoreaPerPage {
		if _, items, err := fetchContestKoreaPage(ctx, open+"2", now); err == nil {
			add(items)
		}
	}
	if _, items, err := fetchContestKoreaPage(ctx, upcoming, now); err == nil {
		add(items)
	}
	return out, nil
}

// fetchContestKoreaPage fetches and parses one list page (see parseContestKorea).
func fetchContestKoreaPage(ctx context.Context, u string, now time.Time) (int, []Hackathon, error) {
	body, err := fetchHackathonBody(ctx, "contestkorea", u, "text/html")
	if err != nil {
		return 0, nil, err
	}
	rows, items, err := parseContestKorea(body, now)
	if err != nil {
		log.Printf("contestkorea: %v", err)
		return 0, nil, errHackathonUpstream
	}
	return rows, items, nil
}

// parseContestKorea reads the rows of the list block (div.list_style_2). It returns the
// row count and the rows open or upcoming for 접수; a page without the list block is an
// error, since that means the structure changed.
func parseContestKorea(body []byte, now time.Time) (int, []Hackathon, error) {
	_, block, ok := bytes.Cut(body, []byte(`<div class="list_style_2">`))
	if !ok {
		return 0, nil, errors.New("no list block")
	}
	block, _, _ = bytes.Cut(block, []byte(`<div class="pagination">`))
	rows := bytes.Split(block, []byte(`<div class="title">`))[1:]
	out := []Hackathon{}
	for _, row := range rows {
		if h, ok := contestkoreaRow(string(row), now); ok {
			out = append(out, h)
		}
	}
	return len(rows), out, nil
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
	tags := []string{}
	for _, c := range contestkoreaField.FindAllStringSubmatch(row, -1) {
		if name := contestkoreaClean(c[1]); name != "" {
			tags = append(tags, name)
		}
	}
	tags = append(tags, contestkoreaTargets(contestkoreaText(contestkoreaTarget, row))...)
	return Hackathon{
		ID:         "contestkorea:" + strNo,
		Source:     "contestkorea",
		Title:      title,
		URL:        link.String(),
		Host:       contestkoreaText(contestkoreaHost, row),
		Places:     []HackathonPlace{},
		Tags:       tags,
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
	now = now.In(seoul)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, seoul)
	var end time.Time
	for year := now.Year() - 1; year <= now.Year()+1; year++ {
		d := time.Date(year, time.Month(em), ed, 0, 0, 0, 0, seoul)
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
	start := time.Date(year, time.Month(sm), sd, 0, 0, 0, 0, seoul)
	if start.Day() != sd {
		return "", "", false
	}
	return start.Format(dateLayout), end.Format(dateLayout), true
}
