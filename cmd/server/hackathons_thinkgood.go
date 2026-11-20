package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// thinkgoodDefaultBase is ThinkGood's public site (THINKGOOD_BASE_URL overrides it); the
	// code POSTs <base>/thinkgood/user/contest/subList.do. Contest pages always link to
	// thinkgoodWebBase.
	thinkgoodDefaultBase = "https://www.thinkcontest.com"
	thinkgoodWebBase     = "https://www.thinkcontest.com"
	thinkgoodListPath    = "/thinkgood/user/contest/subList.do"
	// The page size is fixed at 10 and a page takes over a second, so only the first pages
	// (open contests, nearest deadline first) are read, concurrently.
	thinkgoodPages    = 6
	thinkgoodMaxItems = 250
	thinkgoodTime     = "2006-01-02 15:04:05"
)

type thinkgoodResponse struct {
	// Raw rows so one malformed row is skipped; a pointer tells a missing list from an empty one.
	List *[]json.RawMessage `json:"listJsonData"`
}

type thinkgoodRow struct {
	PK             json.RawMessage `json:"contest_pk"`
	RegType        string          `json:"reg_type"`
	Title          string          `json:"program_nm"`
	Host           string          `json:"host_company"`
	AcceptAt       string          `json:"accept_dt"`
	FinishAt       string          `json:"finish_dt"`
	FieldNames     string          `json:"contest_field_nm"`
	QualifiedNames string          `json:"enter_qualified_nm"`
	AwardSize      string          `json:"award_size_nm"`
}

// fetchThinkgood reads open contests from ThinkGood's list API (JSON POSTs, read-only, no
// login). Only a failed or malformed first page fails the source.
func fetchThinkgood(ctx context.Context, base string) ([]Hackathon, error) {
	pages := make([][]json.RawMessage, thinkgoodPages)
	errs := make([]error, thinkgoodPages)
	var wg sync.WaitGroup
	for i := range thinkgoodPages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pages[i], errs[i] = thinkgoodPage(ctx, base, i+1)
		}()
	}
	wg.Wait()
	if errs[0] != nil {
		return nil, errs[0]
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for i, rows := range pages {
		if errs[i] != nil {
			continue
		}
		for _, raw := range rows {
			if len(out) >= thinkgoodMaxItems {
				return out, nil
			}
			var row thinkgoodRow
			if json.Unmarshal(raw, &row) != nil {
				continue
			}
			if h, ok := row.hackathon(); ok && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

func thinkgoodPage(ctx context.Context, base string, page int) ([]json.RawMessage, error) {
	req := fmt.Sprintf(`{"recordsPerPage":10,"currentPageNo":%d,"searchProcess":"ING","searchStatus":"Y","sidx":"d_day","sord":"ASC"}`, page)
	body, err := hackathonRequest(ctx, "thinkgood", http.MethodPost, base+thinkgoodListPath, "application/json", "application/json", []byte(req))
	if err != nil {
		return nil, err
	}
	var resp thinkgoodResponse
	if json.Unmarshal(body, &resp) != nil || resp.List == nil {
		log.Printf("thinkgood: bad body")
		return nil, errHackathonUpstream
	}
	return *resp.List, nil
}

// hackathon maps the row; ok is false for non-contest rows and rows without a valid id,
// title or deadline.
func (r thinkgoodRow) hackathon() (Hackathon, bool) {
	pk, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(string(r.PK)), `"`), 10, 64)
	title := strings.TrimSpace(r.Title)
	if err != nil || pk <= 0 || title == "" || r.RegType != "contest" {
		return Hackathon{}, false
	}
	endT, end, ok := thinkgoodDate(r.FinishAt)
	if !ok {
		return Hackathon{}, false
	}
	var start *string
	if st, s, ok := thinkgoodDate(r.AcceptAt); ok && !st.After(endT) {
		start = &s
	}
	tags := splitNames(r.FieldNames)
	fields := []string{}
	for _, t := range tags {
		if f := contestFieldOf(t); f != "" {
			fields = append(fields, f)
		}
	}
	prize := strings.TrimSpace(r.AwardSize)
	if prize == "기타" {
		prize = ""
	}
	id := strconv.FormatInt(pk, 10)
	return Hackathon{
		ID:         "thinkgood:" + id,
		Source:     "thinkgood",
		Title:      title,
		URL:        thinkgoodWebBase + "/thinkgood/user/contest/view.do?contest_pk=" + id,
		Host:       strings.TrimSpace(r.Host),
		Places:     []HackathonPlace{},
		Fields:     contestFields(fields, hackathonTitle.MatchString(title)),
		Tags:       tags,
		Targets:    contestTargets(splitNames(r.QualifiedNames)),
		Others:     []HackathonAlias{},
		Prize:      prize,
		PeriodKind: "apply",
		Start:      start,
		End:        end,
	}, true
}

// thinkgoodDate reads "2026-11-25 18:00:00.0" (Seoul time): midnight becomes a date-only
// value, any other time RFC 3339 with +09:00.
func thinkgoodDate(s string) (time.Time, string, bool) {
	if len(s) < len(thinkgoodTime) {
		return time.Time{}, "", false
	}
	t, err := time.ParseInLocation(thinkgoodTime, s[:len(thinkgoodTime)], seoul)
	if err != nil {
		return time.Time{}, "", false
	}
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t, t.Format(dateLayout), true
	}
	return t, t.Format(time.RFC3339), true
}

// splitNames splits a comma-separated name list, dropping blanks.
func splitNames(s string) []string {
	out := []string{}
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}
