package hackathons

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const (
	// linkareerDefaultBase is Linkareer's public GraphQL API host (LINKAREER_BASE_URL overrides
	// it); the code GETs <base>/graphql. Activity pages live on linkareerWebBase.
	linkareerDefaultBase = "https://api.linkareer.com"
	linkareerWebBase     = "https://linkareer.com"
	// linkareerMaxItems holds every open contest (about 380) and the keyword lists.
	linkareerMaxItems = 500
	// linkareerNoRegion is the region Linkareer gives an activity open to every region.
	linkareerNoRegion = "지역 제한없음"
)

// linkareerQuery reads, in one request, open activities of any type whose text mentions
// 해커톤 or hackathon, and the first 400 open contests (activity type 3, every category; the
// API caps pageSize at 100), which is every open contest. Each list runs earliest
// application deadline first. awards is the prize in 만원; createdAt is when the notice went up.
const linkareerQuery = `query Hackathons {
korean: activities(filterBy: {status: OPEN, q: "해커톤"}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 50}) { nodes { ...item } }
english: activities(filterBy: {status: OPEN, q: "hackathon"}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 50}) { nodes { ...item } }
contests1: activities(filterBy: {activityTypeID: "3", status: OPEN}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 100}) { nodes { ...item } }
contests2: activities(filterBy: {activityTypeID: "3", status: OPEN}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 2, pageSize: 100}) { nodes { ...item } }
contests3: activities(filterBy: {activityTypeID: "3", status: OPEN}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 3, pageSize: 100}) { nodes { ...item } }
contests4: activities(filterBy: {activityTypeID: "3", status: OPEN}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 4, pageSize: 100}) { nodes { ...item } }
}
fragment item on Activity { id title organizationName createdAt recruitStartAt recruitCloseAt awards regions { name } categories { id name } targets { name } }`

// linkareerLists are the query's lists in reading order; keyword lists come first so their
// hackathons always fit under linkareerMaxItems.
var linkareerLists = []struct {
	alias   string
	keyword bool
}{{"korean", true}, {"english", true}, {"contests1", false}, {"contests2", false}, {"contests3", false}, {"contests4", false}}

// linkareerCategoryFields maps contest category ids to contest fields. 39 (해외) and the
// categories of other activity types (멘토링, ...) name no field.
var linkareerCategoryFields = map[string]string{
	"28": "idea",    // 기획/아이디어
	"29": "idea",    // 광고/마케팅
	"30": "design",  // 사진/영상/UCC
	"31": "design",  // 디자인/순수미술/공예
	"32": "idea",    // 네이밍/슬로건
	"33": "design",  // 캐릭터/만화/게임
	"34": "design",  // 건축/건설/인테리어
	"35": "science", // 과학/공학
	"36": "etc",     // 예체능/패션
	"37": "etc",     // 전시/페스티벌
	"38": "etc",     // 문학/시나리오
	"40": "science", // 학술
	"41": "idea",    // 창업
	"42": "etc",     // 기타
}

// linkareerHackathon matches titles naming a hackathon.
var linkareerHackathon = regexp.MustCompile(`(?i)해커톤|hackathon`)

type linkareerConnection struct {
	// Raw nodes so one malformed item is skipped instead of failing the source; a pointer
	// so a missing or null array (structure change) is told apart from an empty list.
	Nodes *[]json.RawMessage `json:"nodes"`
}

type linkareerResponse struct {
	Data map[string]*linkareerConnection `json:"data"`
}

type linkareerActivity struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	OrganizationName string `json:"organizationName"`
	CreatedAt        *int64 `json:"createdAt"`
	RecruitStartAt   *int64 `json:"recruitStartAt"`
	RecruitCloseAt   *int64 `json:"recruitCloseAt"`
	Awards           string `json:"awards"`
	Regions          []struct {
		Name string `json:"name"`
	} `json:"regions"`
	Categories []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"categories"`
	Targets []struct {
		Name string `json:"name"`
	} `json:"targets"`
}

// fetchLinkareer reads open hackathons and contests from Linkareer's GraphQL API (one GET,
// read-only, no login).
func fetchLinkareer(ctx context.Context, base string) ([]Hackathon, error) {
	u := base + "/graphql?" + url.Values{"query": {linkareerQuery}}.Encode()
	body, err := fetchHackathonBody(ctx, "linkareer", u, "application/json")
	if err != nil {
		return nil, err
	}
	var resp linkareerResponse
	if json.Unmarshal(body, &resp) != nil || resp.Data == nil {
		log.Printf("linkareer: bad body")
		return nil, errHackathonUpstream
	}
	for _, list := range linkareerLists {
		if c := resp.Data[list.alias]; c == nil || c.Nodes == nil {
			log.Printf("linkareer: missing activity list")
			return nil, errHackathonUpstream
		}
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for _, list := range linkareerLists {
		for _, raw := range *resp.Data[list.alias].Nodes {
			if len(out) >= linkareerMaxItems {
				return out, nil
			}
			var a linkareerActivity
			if json.Unmarshal(raw, &a) != nil {
				continue
			}
			if h, ok := a.hackathon(list.keyword); ok && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

// hackathon maps the activity (keyword: it came from a 해커톤/hackathon list); ok is false
// when the id, title or application deadline is missing.
func (a linkareerActivity) hackathon(keyword bool) (Hackathon, bool) {
	title := strings.TrimSpace(a.Title)
	id, err := strconv.ParseInt(a.ID, 10, 64)
	if err != nil || id <= 0 || title == "" || a.RecruitCloseAt == nil || *a.RecruitCloseAt <= 0 {
		return Hackathon{}, false
	}
	u := linkareerWebBase + "/activity/" + strconv.FormatInt(id, 10)
	var start *string
	if a.RecruitStartAt != nil && *a.RecruitStartAt > 0 && *a.RecruitStartAt <= *a.RecruitCloseAt {
		s := linkareerTime(*a.RecruitStartAt)
		start = &s
	}
	places := []HackathonPlace{}
	for _, r := range a.Regions {
		if name := strings.TrimSpace(r.Name); name != "" && name != linkareerNoRegion {
			places = append(places, koreanPlace(name))
		}
	}
	fields := []string{}
	tags := []string{}
	for _, c := range a.Categories {
		if f, ok := linkareerCategoryFields[strings.TrimSpace(c.ID)]; ok {
			fields = append(fields, f)
		}
		if name := strings.TrimSpace(c.Name); name != "" {
			tags = append(tags, name)
		}
	}
	targets := make([]string, 0, len(a.Targets))
	for _, t := range a.Targets {
		targets = append(targets, t.Name)
	}
	return Hackathon{
		ID:         "linkareer:" + strconv.FormatInt(id, 10),
		Source:     "linkareer",
		Title:      title,
		URL:        u,
		Host:       strings.TrimSpace(a.OrganizationName),
		Places:     places,
		Fields:     contestFields(fields, keyword || linkareerHackathon.MatchString(title)),
		Tags:       tags,
		Targets:    contestTargets(targets),
		Prize:      linkareerPrize(a.Awards),
		PeriodKind: "apply",
		Start:      start,
		End:        linkareerTime(*a.RecruitCloseAt),
		Posted:     linkareerPosted(a.CreatedAt),
	}, true
}

// linkareerTime formats epoch milliseconds as RFC 3339 in Asia/Seoul.
func linkareerTime(ms int64) string {
	return time.UnixMilli(ms).In(shared.Seoul).Format(time.RFC3339)
}

// linkareerPosted is createdAt (epoch ms), 0 when missing.
func linkareerPosted(ms *int64) int64 {
	if ms == nil || *ms <= 0 {
		return 0
	}
	return *ms
}

// linkareerPrize renders the 시상 규모 (an integer in 만원, as the site shows it); zero or
// unreadable is no prize.
func linkareerPrize(awards string) string {
	n, err := strconv.ParseInt(strings.TrimSpace(awards), 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10) + "만 원"
}
