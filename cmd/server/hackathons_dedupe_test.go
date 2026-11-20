package main

import (
	"reflect"
	"testing"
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
		"same source": {
			{ID: "allcon:1", Source: "allcon", Title: "Example Hackathon Seoul", End: "2026-11-30"},
			{ID: "allcon:2", Source: "allcon", Title: "Example Hackathon Seoul", End: "2026-11-30"},
		},
		"ends two days apart": {
			{ID: "allcon:1", Source: "allcon", Title: "Example Hackathon Seoul", End: "2026-11-30"},
			{ID: "wevity:1", Source: "wevity", Title: "Example Hackathon Seoul", End: "2026-12-02"},
		},
		"short title": {
			{ID: "allcon:1", Source: "allcon", Title: "제3회 공모전 2026", End: "2026-11-30"},
			{ID: "wevity:1", Source: "wevity", Title: "공모전", End: "2026-11-30"},
		},
	}
	for name, items := range cases {
		if got := dedupeContests(items); len(got) != 2 {
			t.Errorf("%s: merged into %+v", name, got)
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
