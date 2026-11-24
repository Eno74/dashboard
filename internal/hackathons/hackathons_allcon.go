package hackathons

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	allconDefaultBase = "https://www.all-con.co.kr"
	allconPublicBase  = "https://www.all-con.co.kr"
	allconMaxPages    = 12
	allconMaxItems    = 250
)

var (
	allconAnchor = regexp.MustCompile(`(?is)<a\b[^>]*>(.*?)</a>`)
	allconBadge  = regexp.MustCompile(`(?is)<span\b[^>]*>(.*?)</span>`)
	allconTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	allconDate   = regexp.MustCompile(`^(\d{2})\.(\d{2})\.(\d{2})\s*~\s*(\d{2})\.(\d{2})\.(\d{2})$`)
	allconSrl    = regexp.MustCompile(`^[0-9]+$`)
)

type allconPage struct {
	TotalPage json.RawMessage   `json:"totalPage"`
	Rows      []json.RawMessage `json:"rows"`
}

type allconRow struct {
	Srl   json.RawMessage `json:"cl_srl"`
	Title string          `json:"cl_title"`
	Date  string          `json:"cl_date"`
	Host  string          `json:"cl_host"`
	Cate  string          `json:"cl_cate"`
}

// fetchAllcon lists open contests of 올콘 by deadline: page 1, then up to allconMaxPages
// pages at once. Only a failed or malformed first page fails the source.
func fetchAllcon(ctx context.Context, base string) ([]Hackathon, error) {
	first, err := allconFetchPage(ctx, base, 1)
	if err != nil {
		return nil, err
	}
	total := allconNumber(first.TotalPage)
	if total > allconMaxPages {
		total = allconMaxPages
	}
	if total < 1 {
		total = 1
	}
	pages := make([]*allconPage, total)
	pages[0] = first
	var wg sync.WaitGroup
	for n := 2; n <= total; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if p, err := allconFetchPage(ctx, base, n); err == nil {
				pages[n-1] = p
			}
		}(n)
	}
	wg.Wait()

	items := []Hackathon{}
	seen := map[string]bool{}
	for _, p := range pages {
		if p == nil {
			continue
		}
		for _, raw := range p.Rows {
			var row allconRow
			if json.Unmarshal(raw, &row) != nil {
				continue
			}
			item, ok := row.hackathon()
			if !ok || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			items = append(items, item)
			if len(items) == allconMaxItems {
				return items, nil
			}
		}
	}
	return items, nil
}

func allconFetchPage(ctx context.Context, base string, n int) (*allconPage, error) {
	body := fmt.Sprintf("t=1&page=%d&sortname=cl_end_date&sortorder=asc", n)
	out, err := hackathonRequest(ctx, "allcon", http.MethodPost, base+"/page/ajax.contest_list.php",
		"application/json", "application/x-www-form-urlencoded", []byte(body))
	if err != nil {
		return nil, err
	}
	var shape map[string]json.RawMessage
	var p allconPage
	if json.Unmarshal(out, &shape) != nil || json.Unmarshal(shape["rows"], &p.Rows) != nil || p.Rows == nil {
		log.Printf("allcon: missing rows")
		return nil, errHackathonUpstream
	}
	p.TotalPage = shape["totalPage"]
	return &p, nil
}

// allconNumber reads a JSON number or numeric string; anything else is 0.
func allconNumber(raw json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func allconText(s string) string {
	return strings.TrimSpace(html.UnescapeString(allconTag.ReplaceAllString(s, "")))
}

func (r allconRow) hackathon() (Hackathon, bool) {
	srl := strings.Trim(strings.TrimSpace(string(r.Srl)), `"`)
	if !allconSrl.MatchString(srl) {
		return Hackathon{}, false
	}
	m := allconAnchor.FindStringSubmatch(r.Title)
	if m == nil {
		return Hackathon{}, false
	}
	title := allconText(m[1])
	if title == "" {
		return Hackathon{}, false
	}
	start, end, ok := allconPeriod(strings.TrimSpace(r.Date))
	if !ok {
		return Hackathon{}, false
	}
	badges := []string{}
	for _, b := range allconBadge.FindAllStringSubmatch(r.Cate, -1) {
		if name := allconText(b[1]); name != "" {
			badges = append(badges, name)
		}
	}
	tags := []string{}
	fields := []string{}
	for _, b := range badges {
		if f := contestFieldOf(b); f != "" {
			tags = append(tags, b)
			fields = append(fields, f)
		}
	}
	return Hackathon{
		ID:         "allcon:" + srl,
		Source:     "allcon",
		Title:      title,
		URL:        allconPublicBase + "/view/contest/" + srl,
		Host:       allconText(r.Host),
		Places:     []HackathonPlace{},
		Fields:     contestFields(fields, hackathonTitle.MatchString(title)),
		Tags:       tags,
		Targets:    contestTargets(badges),
		PeriodKind: "apply",
		Start:      &start,
		End:        end,
	}, true
}

// allconPeriod reads "YY.MM.DD~YY.MM.DD" into two YYYY-MM-DD dates (start not after end).
func allconPeriod(s string) (string, string, bool) {
	m := allconDate.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	parse := func(y, mo, d string) (time.Time, bool) {
		t, err := time.Parse("2006-01-02", "20"+y+"-"+mo+"-"+d)
		return t, err == nil
	}
	st, ok1 := parse(m[1], m[2], m[3])
	en, ok2 := parse(m[4], m[5], m[6])
	if !ok1 || !ok2 || st.After(en) {
		return "", "", false
	}
	return st.Format("2006-01-02"), en.Format("2006-01-02"), true
}
