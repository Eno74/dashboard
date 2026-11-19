package main

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// linkareerDefaultBase is Linkareer's public GraphQL API host (LINKAREER_BASE_URL overrides
	// it); the code GETs <base>/graphql. Activity pages live on linkareerWebBase.
	linkareerDefaultBase = "https://api.linkareer.com"
	linkareerWebBase     = "https://linkareer.com"
	linkareerMaxItems    = 150
	// linkareerNoRegion is the region Linkareer gives an activity open to every region.
	linkareerNoRegion = "지역 제한없음"
)

// linkareerQuery reads, in one request, open contests (activity type 3) in the 과학/공학
// category (id 35, the closest to IT/SW; contests have no IT category) and open activities
// of any type whose text mentions 해커톤 or hackathon. awards is the prize in 만원.
const linkareerQuery = `query Hackathons {
science: activities(filterBy: {activityTypeID: "3", status: OPEN, categoryIDs: ["35"]}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 100}) { nodes { ...item } }
korean: activities(filterBy: {status: OPEN, q: "해커톤"}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 50}) { nodes { ...item } }
english: activities(filterBy: {status: OPEN, q: "hackathon"}, orderBy: {field: RECRUIT_CLOSE_AT, direction: ASC}, pagination: {page: 1, pageSize: 50}) { nodes { ...item } }
}
fragment item on Activity { id title organizationName recruitStartAt recruitCloseAt awards regions { name } categories { name } }`

type linkareerConnection struct {
	// Raw nodes so one malformed item is skipped instead of failing the source; a pointer
	// so a missing or null array (structure change) is told apart from an empty list.
	Nodes *[]json.RawMessage `json:"nodes"`
}

type linkareerResponse struct {
	Data *struct {
		Science *linkareerConnection `json:"science"`
		Korean  *linkareerConnection `json:"korean"`
		English *linkareerConnection `json:"english"`
	} `json:"data"`
}

type linkareerActivity struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	OrganizationName string `json:"organizationName"`
	RecruitStartAt   *int64 `json:"recruitStartAt"`
	RecruitCloseAt   *int64 `json:"recruitCloseAt"`
	Awards           string `json:"awards"`
	Regions          []struct {
		Name string `json:"name"`
	} `json:"regions"`
	Categories []struct {
		Name string `json:"name"`
	} `json:"categories"`
}

// fetchLinkareer reads open IT-ish contests and hackathons from Linkareer's GraphQL API
// (one GET, read-only, no login), earliest application deadline first per list.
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
	lists := []*linkareerConnection{resp.Data.Science, resp.Data.Korean, resp.Data.English}
	for _, list := range lists {
		if list == nil || list.Nodes == nil {
			log.Printf("linkareer: missing activity list")
			return nil, errHackathonUpstream
		}
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for _, list := range lists {
		for _, raw := range *list.Nodes {
			if len(out) >= linkareerMaxItems {
				return out, nil
			}
			var a linkareerActivity
			if json.Unmarshal(raw, &a) != nil {
				continue
			}
			if h, ok := a.hackathon(); ok && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

// hackathon maps the activity; ok is false when the id, title or application deadline is missing.
func (a linkareerActivity) hackathon() (Hackathon, bool) {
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
	tags := []string{}
	for _, c := range a.Categories {
		if name := strings.TrimSpace(c.Name); name != "" {
			tags = append(tags, name)
		}
	}
	return Hackathon{
		ID:         "linkareer:" + strconv.FormatInt(id, 10),
		Source:     "linkareer",
		Title:      title,
		URL:        u,
		Host:       strings.TrimSpace(a.OrganizationName),
		Places:     places,
		Tags:       tags,
		Prize:      linkareerPrize(a.Awards),
		PeriodKind: "apply",
		Start:      start,
		End:        linkareerTime(*a.RecruitCloseAt),
	}, true
}

// linkareerTime formats epoch milliseconds as RFC 3339 in Asia/Seoul.
func linkareerTime(ms int64) string {
	return time.UnixMilli(ms).In(seoul).Format(time.RFC3339)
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
