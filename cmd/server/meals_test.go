package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func loadMealsFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/dorm_meals_kb.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func contains(items []string, want string) bool {
	for _, s := range items {
		if s == want {
			return true
		}
	}
	return false
}

func TestParseDormMenu(t *testing.T) {
	m, err := parseDormMenu(loadMealsFixture(t), "kb")
	if err != nil {
		t.Fatal(err)
	}
	if m.Week != "2026년 11월 2주" {
		t.Errorf("week = %q", m.Week)
	}
	if len(m.Days) != 7 {
		t.Fatalf("days = %d", len(m.Days))
	}
	if m.Days[0].Date != "2026-11-09" || m.Days[6].Date != "2026-11-15" {
		t.Errorf("dates = %s..%s", m.Days[0].Date, m.Days[6].Date)
	}
	if !contains(m.Days[0].Breakfast, "쑥갓어묵국") {
		t.Errorf("breakfast = %v", m.Days[0].Breakfast)
	}
	sel := false
	for _, s := range m.Days[0].Breakfast {
		if strings.HasPrefix(s, "선택식") {
			sel = true
		}
	}
	if !sel {
		t.Errorf("no 선택식 item: %v", m.Days[0].Breakfast)
	}
	if !contains(m.Days[1].Breakfast, "깍두기") {
		t.Errorf("day1 breakfast = %v", m.Days[1].Breakfast)
	}
	d := m.Days[6].Dinner
	if len(d) == 0 || d[len(d)-1] != "깍두기" {
		t.Errorf("day6 dinner = %v", d)
	}
}

func TestListMeals(t *testing.T) {
	fixture := loadMealsFixture(t)
	status := http.StatusOK
	var gotType string
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/livng/dining/" {
			http.NotFound(w, r)
			return
		}
		gotType = r.URL.Query().Get("foodtype")
		if status != http.StatusOK {
			http.Error(w, "boom", status)
			return
		}
		w.Write([]byte(fixture))
	}))
	defer srv.Close()
	t.Setenv("DORM_MEAL_BASE_URL", srv.URL+"/")
	resetMealsCache()
	t.Cleanup(resetMealsCache)

	rec := httptest.NewRecorder()
	listMeals(rec, httptest.NewRequest("GET", "/api/meals?dorm=surim", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content-type = %q", ct)
	}
	if gotType != "surim" {
		t.Errorf("foodtype = %q", gotType)
	}
	var m DormMenu
	if err := json.NewDecoder(rec.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if m.Dorm != "surim" || len(m.Days) != 7 {
		t.Errorf("menu = %+v", m)
	}

	rec = httptest.NewRecorder()
	listMeals(rec, httptest.NewRequest("GET", "/api/meals?dorm=x", nil))
	if rec.Code != 400 {
		t.Errorf("bad dorm status = %d", rec.Code)
	}

	// kb is not cached yet, so the failing upstream surfaces as 502.
	status = http.StatusInternalServerError
	rec = httptest.NewRecorder()
	listMeals(rec, httptest.NewRequest("GET", "/api/meals", nil))
	if rec.Code != 502 {
		t.Errorf("upstream 500 status = %d", rec.Code)
	}

	// The failure is remembered, so a burst during an outage reaches upstream once.
	before := requests
	rec = httptest.NewRecorder()
	listMeals(rec, httptest.NewRequest("GET", "/api/meals", nil))
	if rec.Code != 502 || requests != before {
		t.Errorf("cached failure status = %d, upstream requests = %d", rec.Code, requests-before)
	}
}
