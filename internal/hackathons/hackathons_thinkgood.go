package hackathons

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	// thinkgoodDefaultBase is ThinkGood's public site (THINKGOOD_BASE_URL overrides it); the
	// code POSTs <base>/thinkgood/user/contest/subList.do. Contest pages always link to
	// thinkgoodWebBase.
	thinkgoodDefaultBase = "https://www.thinkcontest.com"
	thinkgoodWebBase     = "https://www.thinkcontest.com"
	thinkgoodListPath    = "/thinkgood/user/contest/subList.do"
	// The page size is fixed at 10 and the site answers about five pages a second, so all
	// open contests (about 290) do not fit the fetch deadline. One concurrent round reads the
	// nearest deadlines and the newest notices (new contests whatever their deadline).
	thinkgoodDeadlinePages = 5
	thinkgoodNewestPages   = 10
	thinkgoodMaxItems      = 250
	thinkgoodTime          = "2006-01-02 15:04:05"
)

// thinkgoodLists are the list orders read: nearest deadline first, then newest notice first.
var thinkgoodLists = []struct {
	sidx, sord string
	pages      int
}{{"d_day", "ASC", thinkgoodDeadlinePages}, {"putup_sdt", "DESC", thinkgoodNewestPages}}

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
	PrizeMoney     string          `json:"prize_money"`
	PutUpAt        string          `json:"putup_sdt"`
}

// fetchThinkgood reads open contests from ThinkGood's list API (JSON POSTs, read-only, no
// login), every page of thinkgoodLists concurrently. Only a failed or malformed first page
// of the deadline list fails the source.
func fetchThinkgood(ctx context.Context, base string) ([]Hackathon, error) {
	n := 0
	for _, list := range thinkgoodLists {
		n += list.pages
	}
	pages := make([][]json.RawMessage, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	i := 0
	for _, list := range thinkgoodLists {
		for p := range list.pages {
			k := i
			wg.Go(func() {
				pages[k], errs[k] = thinkgoodPage(ctx, base, list.sidx, list.sord, p+1)
			})
			i++
		}
	}
	wg.Wait()
	if errs[0] != nil {
		return nil, errs[0]
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for _, rows := range pages {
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

func thinkgoodPage(ctx context.Context, base, sidx, sord string, page int) ([]json.RawMessage, error) {
	req := fmt.Sprintf(`{"recordsPerPage":10,"currentPageNo":%d,"searchProcess":"ING","searchStatus":"Y","sidx":%q,"sord":%q}`, page, sidx, sord)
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
	prize := thinkgoodPrize(r.PrizeMoney, r.AwardSize)
	id := strconv.FormatInt(pk, 10)
	var posted int64
	if t, _, ok := thinkgoodDate(r.PutUpAt); ok {
		posted = t.UnixMilli()
	}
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
		Posted:     posted,
	}, true
}

// thinkgoodDate reads "2026-11-25 18:00:00.0" (Seoul time): midnight becomes a date-only
// value, any other time RFC 3339 with +09:00.
func thinkgoodDate(s string) (time.Time, string, bool) {
	if len(s) < len(thinkgoodTime) {
		return time.Time{}, "", false
	}
	t, err := time.ParseInLocation(thinkgoodTime, s[:len(thinkgoodTime)], shared.Seoul)
	if err != nil {
		return time.Time{}, "", false
	}
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t, t.Format(shared.DateLayout), true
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

// thinkgoodBareAmount is a prize written as a number alone ("5,000,000").
var thinkgoodBareAmount = regexp.MustCompile(`^[\d,]+$`)

// thinkgoodPrize is the prize the notice states (prize_money: "450만원", "치킨 모바일
// 상품권X20명"), or else the size class ("1천만원 미만"; "기타" is none). A bare number is
// read as won when it is at least 10,000 ("5,000,000" → "5,000,000원") and otherwise
// ignored, since "100" may be 100만원.
func thinkgoodPrize(money, size string) string {
	money = strings.TrimSpace(money)
	if thinkgoodBareAmount.MatchString(money) {
		if n, err := strconv.Atoi(strings.ReplaceAll(money, ",", "")); err == nil && n >= 10000 {
			return money + "원"
		}
		money = ""
	}
	if money != "" {
		return money
	}
	if size = strings.TrimSpace(size); size != "기타" {
		return size
	}
	return ""
}
