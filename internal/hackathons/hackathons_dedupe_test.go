package hackathons

import (
	"reflect"
	"testing"
	"time"

	"dashboard/internal/shared"
)

func TestDedupeContestsMerges(t *testing.T) {
	fields := []string{"etc"}
	items := []Hackathon{
		{ID: "wevity:9", Source: "wevity", Title: "제5회 2026년 대한민국 청년 아이디어 공모전", URL: "https://www.wevity.com/9",
			Fields: fields, Targets: []string{}, Tags: []string{"w"}, End: "2026-11-30", AddedAt: 50},
		// Ends exactly 24 hours before the date-only 2026-11-30 (which lasts until 12-01 00:00).
		{ID: "linkareer:1", Source: "linkareer", Title: "2026 대한민국 청년 아이디어 공모전!", URL: "https://linkareer.com/1",
			Fields: []string{"idea"}, Targets: []string{"adult"}, Tags: []string{"l"}, End: "2026-11-30T00:00:00+09:00", AddedAt: 70},
		{ID: "allcon:3", Source: "allcon", Title: "대한민국 청년 아이디어 공모전 (제 5 회)", URL: "https://www.all-con.co.kr/3",
			Host: "주최", Prize: "1천만원", Fields: []string{"design"}, Targets: []string{"teen", "university"}, End: "2026-11-30", AddedAt: 60},
		{ID: "allcon:4", Source: "allcon", Title: "Unrelated contest long", End: "2026-11-30", Fields: fields, Targets: []string{}},
	}
	got := dedupeContests(items)
	if len(got) != 2 {
		t.Fatalf("len = %d: %+v", len(got), got)
	}
	rep := got[0]
	if rep.ID != "linkareer:1" || rep.Title != "2026 대한민국 청년 아이디어 공모전!" || !reflect.DeepEqual(rep.Tags, []string{"l"}) {
		t.Fatalf("representative = %+v", rep)
	}
	wantOthers := []HackathonAlias{
		{ID: "allcon:3", Source: "allcon", URL: "https://www.all-con.co.kr/3"},
		{ID: "wevity:9", Source: "wevity", URL: "https://www.wevity.com/9"},
	}
	if !reflect.DeepEqual(rep.Others, wantOthers) {
		t.Errorf("others = %+v", rep.Others)
	}
	if !reflect.DeepEqual(rep.Fields, []string{"idea", "design"}) || !reflect.DeepEqual(rep.Targets, []string{"teen", "university", "adult"}) {
		t.Errorf("fields %v targets %v", rep.Fields, rep.Targets)
	}
	if rep.Host != "주최" || rep.Prize != "1천만원" || rep.AddedAt != 50 {
		t.Errorf("host %q prize %q added %d", rep.Host, rep.Prize, rep.AddedAt)
	}
	if got[1].ID != "allcon:4" {
		t.Errorf("unmerged = %+v", got[1])
	}
	// Shared slices untouched.
	if !reflect.DeepEqual(items[1].Fields, []string{"idea"}) || !reflect.DeepEqual(items[1].Targets, []string{"adult"}) || !reflect.DeepEqual(fields, []string{"etc"}) {
		t.Errorf("input changed: %+v", items[1])
	}
}

func TestDedupeContestsAddedAtZero(t *testing.T) {
	got := dedupeContests([]Hackathon{
		{ID: "allcon:1", Source: "allcon", Title: "Example Hackathon Seoul", End: "2026-11-30", AddedAt: 5},
		{ID: "wevity:1", Source: "wevity", Title: "Example Hackathon Seoul", End: "2026-11-30", AddedAt: 0},
	})
	if len(got) != 1 || got[0].AddedAt != 0 || got[0].Source != "allcon" {
		t.Fatalf("got %+v", got)
	}
}

func TestDedupeContestsKeepsApart(t *testing.T) {
	cases := map[string][]Hackathon{
		"same source, similar titles": {
			{ID: "allcon:1", Source: "allcon", Host: "제주시", Title: "2026년 제주시 안전문화운동 우수사례 공모전", End: "2026-11-30"},
			{ID: "allcon:2", Source: "allcon", Host: "제주시", Title: "2026년 제주시 생활 속 안전문화운동 우수사례 공모전", End: "2026-11-30"},
		},
		"ends two days apart": {
			{ID: "allcon:1", Source: "allcon", Title: "Example Hackathon Seoul", End: "2026-11-30"},
			{ID: "wevity:1", Source: "wevity", Title: "Example Hackathon Seoul", End: "2026-12-02"},
		},
		"short title": {
			{ID: "allcon:1", Source: "allcon", Title: "제3회 공모전 2026", End: "2026-11-30"},
			{ID: "wevity:1", Source: "wevity", Title: "공모전", End: "2026-11-30"},
		},
		// One letter apart, but two newspapers: the organizer decides.
		"near-identical names of different organizers": {
			{ID: "linkareer:1", Source: "linkareer", Host: "경상일보", Title: "2027 경상일보 신춘문예", End: "2026-12-02"},
			{ID: "wevity:1", Source: "wevity", Host: "경인일보", Title: "2027 경인일보 신춘문예", End: "2026-12-02"},
		},
		"similar titles without organizer": {
			{ID: "linkareer:1", Source: "linkareer", Title: "2026 제주시 안전문화운동 우수사례 공모전", End: "2026-11-30"},
			{ID: "thinkgood:1", Source: "thinkgood", Title: "2026 제주시 생활 속 안전문화운동 우수사례 공모전", End: "2026-11-30"},
		},
		"same organizer, photo and video contests": {
			{ID: "linkareer:1", Source: "linkareer", Host: "화성시", Title: "2026 화성 황금해안길 사진 공모전", End: "2026-11-30"},
			{ID: "contestkorea:1", Source: "contestkorea", Host: "화성시", Title: "2026 화성 황금해안길 영상 공모전", End: "2026-11-30"},
		},
		"same organizer, different contests": {
			{ID: "linkareer:1", Source: "linkareer", Host: "서울시", Title: "서울 청년 정책 아이디어 공모전", End: "2026-11-30"},
			{ID: "contestkorea:1", Source: "contestkorea", Host: "서울시", Title: "서울 어린이 안전 그림 그리기 대회", End: "2026-11-30"},
		},
	}
	for name, items := range cases {
		if got := dedupeContests(items); len(got) != 2 {
			t.Errorf("%s: merged into %+v", name, got)
		}
	}
}

func TestDedupeContestsMergesListingVariants(t *testing.T) {
	cases := map[string][]Hackathon{
		"short Korean title, round written apart": {
			{ID: "linkareer:1", Source: "linkareer", Title: "제 20회 백석 글판 공모전", End: "2026-11-23T23:59:59+09:00"},
			{ID: "thinkgood:1", Source: "thinkgood", Title: "제 20회 백석 글판 공모전", End: "2026-11-23"},
			{ID: "contestkorea:1", Source: "contestkorea", Title: "제20회 백석글판 공모전", End: "2026-11-23"},
		},
		"leading organizer label and trailing notes": {
			{ID: "linkareer:1", Source: "linkareer", Title: "[부산정보산업진흥원] 2026 뮤직텔링 부산 공모전", End: "2026-11-23"},
			{ID: "contestkorea:1", Source: "contestkorea", Title: "2026 뮤직텔링 부산 공모전 (기간연장)", End: "2026-11-23"},
			{ID: "wevity:1", Source: "wevity", Title: "2026 뮤직텔링 부산 공모전(~11/23)", End: "2026-11-23"},
		},
		"label that is the whole name": {
			{ID: "devevent:1", Source: "devevent", Title: "[2026 서울관광 프롬프톤] 참가자모집", End: "2026-11-29"},
			{ID: "allcon:1", Source: "allcon", Title: "2026 서울관광 프롬프톤 참가자모집", End: "2026-11-29"},
		},
		"same organizer, similar titles": {
			{ID: "linkareer:1", Source: "linkareer", Host: "제주시", Title: "2026년 제주시 생활 속 안전문화운동 우수사례 공모전", End: "2026-11-23"},
			{ID: "thinkgood:1", Source: "thinkgood", Host: "제주시", Title: "2026년 제주시 안전문화운동 우수사례 공모전", End: "2026-11-23"},
		},
		"last days a day apart": {
			{ID: "linkareer:1", Source: "linkareer", Title: "2026 회기랑길 숏폼 어워즈", End: "2026-11-29T23:59:59+09:00"},
			{ID: "allcon:1", Source: "allcon", Title: "2026 회기랑길 숏폼 어워즈", End: "2026-11-30"},
		},
		"long title inside another, organizers named differently": {
			{ID: "linkareer:1", Source: "linkareer", Host: "스마트크리에이터", Title: "2026 경북대학교 창업대학원 '지역전략산업 스타트업 아이디어 경진대회' 참가자 모집", End: "2026-11-28"},
			{ID: "allcon:1", Source: "allcon", Host: "경북대학교 창업대학원", Title: "2026 경북대학교 창업대학원 지역전략산업 스타트업 아이디어 경진대회", End: "2026-11-28"},
		},
		"same organizer with legal form, one title inside the other": {
			{ID: "linkareer:1", Source: "linkareer", Host: "(재)한국세라믹기술원", Title: "2026 한국세라믹기술원 AI 영상 공모전 「세라믹이 사라진 세상」", End: "2026-11-23"},
			{ID: "allcon:1", Source: "allcon", Host: "한국세라믹기술원", Title: "2026 한국세라믹기술원 AI 영상 공모전", End: "2026-11-23"},
		},
		"one site listing a contest twice": {
			{ID: "linkareer:1", Source: "linkareer", Title: "제 9 회 법학경시대회", End: "2026-11-30"},
			{ID: "linkareer:2", Source: "linkareer", Title: "제9회 법학경시대회", End: "2026-11-30"},
		},
	}
	for name, items := range cases {
		if got := dedupeContests(items); len(got) != 1 {
			t.Errorf("%s: %d items: %+v", name, len(got), got)
		}
	}
}

func TestDedupeContestsEarliestEnd(t *testing.T) {
	got := dedupeContests([]Hackathon{
		{ID: "contestkorea:1", Source: "contestkorea", Title: "2026 K-콘텐츠 관광마케팅 기초 아카데미 모집", End: "2026-11-25"},
		{ID: "linkareer:1", Source: "linkareer", Title: "2026 K-콘텐츠 관광마케팅 기초 아카데미 모집 (~11/25)", End: "2026-11-25T23:59:59+09:00"},
		{ID: "thinkgood:1", Source: "thinkgood", Title: "2026 K-콘텐츠 관광마케팅 기초 아카데미 모집", End: "2026-11-25T17:00:00+09:00"},
	})
	if len(got) != 1 || got[0].ID != "linkareer:1" || got[0].End != "2026-11-25T17:00:00+09:00" {
		t.Fatalf("got %+v", got)
	}
}

func TestTitleDeadline(t *testing.T) {
	cases := []struct{ title, end, want string }{
		{"「2026 한-아랍 스타트업 공모전」 참가 스타트업 모집(~11. 23.(월) 17:00)", "2026-11-23T23:59:59+09:00", "2026-11-23T17:00:00+09:00"},
		{"모집 (~11/23 18:00)", "2026-11-23", "2026-11-23T18:00:00+09:00"},
		// Another day (maybe a stale title after an extension) or a later time is ignored.
		{"모집 (~11/20 17:00)", "2026-11-23", "2026-11-23"},
		{"모집 (~11/23 17:00)", "2026-11-23T12:00:00+09:00", "2026-11-23T12:00:00+09:00"},
		{"모집 (~11/23)", "2026-11-23", "2026-11-23"},
	}
	for _, c := range cases {
		if got := titleDeadline(Hackathon{Title: c.title, End: c.end}).End; got != c.want {
			t.Errorf("%q %s: end %s, want %s", c.title, c.end, got, c.want)
		}
	}
}

func TestDedupeContestsPriority(t *testing.T) {
	var ids []string
	for _, h := range dedupeContests([]Hackathon{
		{ID: "wevity:1", Source: "wevity", Title: "Example Hackathon Seoul", End: "2026-11-30"},
		{ID: "contestkorea:1", Source: "contestkorea", Title: "Example Hackathon Seoul", End: "2026-11-30"},
		{ID: "thinkgood:1", Source: "thinkgood", Title: "Example Hackathon Seoul", End: "2026-11-30"},
		{ID: "devpost:1", Source: "devpost", Title: "Example Hackathon Seoul", End: "2026-11-30"},
	}) {
		ids = append(ids, h.ID)
		for _, o := range h.Others {
			ids = append(ids, o.ID)
		}
	}
	if want := []string{"devpost:1", "thinkgood:1", "contestkorea:1", "wevity:1"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("order = %v", ids)
	}
}

func TestMergeHackathonsClosedEarlierToday(t *testing.T) {
	now := time.Date(2026, 11, 23, 20, 0, 0, 0, shared.Seoul)
	got := mergeHackathons([]Hackathon{
		// Closed at 17:00 by its title; the other site gives only the day.
		{ID: "linkareer:1", Source: "linkareer", Title: "「2026 한-아랍 스타트업 공모전」 참가 스타트업 모집(~11. 23.(월) 17:00)", End: "2026-11-23T23:59:59+09:00"},
		{ID: "contestkorea:1", Source: "contestkorea", Title: "「2026 한-아랍 스타트업 공모전」 참가 스타트업 모집", End: "2026-11-23"},
		// Ended yesterday on one site, extended on another: the open one stays.
		{ID: "thinkgood:2", Source: "thinkgood", Title: "2026 뮤직텔링 부산 공모전", End: "2026-11-22"},
		{ID: "contestkorea:2", Source: "contestkorea", Title: "2026 뮤직텔링 부산 공모전 (기간연장)", End: "2026-11-23"},
	}, now)
	if len(got) != 1 || got[0].ID != "contestkorea:2" || got[0].End != "2026-11-23" {
		t.Fatalf("got %+v", got)
	}
}
