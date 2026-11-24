package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	mealsDefaultBase = "https://housing.seoultech.ac.kr"
	mealsCacheTTL    = 30 * time.Minute
	mealsFailureTTL  = 2 * time.Minute
)

var mealsClient = &http.Client{Timeout: 15 * time.Second}

// DormMenu is one week of dormitory meals, Monday..Sunday.
type DormMenu struct {
	Dorm string        `json:"dorm"`
	Week string        `json:"week"`
	Days []DormMenuDay `json:"days"`
}

// DormMenuDay lists the dishes of each meal; empty meals encode as [].
type DormMenuDay struct {
	Date      string   `json:"date"`
	Breakfast []string `json:"breakfast"`
	Lunch     []string `json:"lunch"`
	Dinner    []string `json:"dinner"`
}

type mealsCacheEntry struct {
	fetchedAt time.Time
	menu      DormMenu
	// failed marks a recent upstream failure, answered with 502 until mealsFailureTTL passes.
	failed bool
}

// mealsCache is keyed by base URL + dorm so tests pointing at different
// servers never share entries.
var mealsCache = struct {
	sync.Mutex
	m map[string]mealsCacheEntry
}{m: map[string]mealsCacheEntry{}}

// mealsFetch lets one upstream request run at a time, so anonymous traffic during
// an outage cannot multiply load on the school site.
var mealsFetch sync.Mutex

// cachedMeals returns a fresh entry for key, if any.
func cachedMeals(key string) (mealsCacheEntry, bool) {
	mealsCache.Lock()
	defer mealsCache.Unlock()
	e, ok := mealsCache.m[key]
	ttl := mealsCacheTTL
	if e.failed {
		ttl = mealsFailureTTL
	}
	return e, ok && time.Since(e.fetchedAt) < ttl
}

func storeMeals(key string, e mealsCacheEntry) {
	mealsCache.Lock()
	mealsCache.m[key] = e
	mealsCache.Unlock()
}

func resetMealsCache() {
	mealsCache.Lock()
	mealsCache.m = map[string]mealsCacheEntry{}
	mealsCache.Unlock()
}

var (
	mealsWeekRe  = regexp.MustCompile(`(?s)<b>\s*([^<]*?)\s*</b>`)
	mealsFormRe  = regexp.MustCompile(`(?s)<form[^>]*name="NEXTYEAR".*?</form>`)
	mealsInputRe = regexp.MustCompile(`<input[^>]*name="(year|month|day)"[^>]*value="(\d+)"`)
	mealsRowRe   = regexp.MustCompile(`(?s)<tr>\s*<th[^>]*>[^<]*</th>\s*<th[^>]*>[^<]*</th>\s*<td[^>]*>(.*?)</td>`)
	mealsLabelRe = regexp.MustCompile(`<font[^>]*>\s*(아침|점심|저녁)\s*:?\s*</font>`)
	mealsTagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	mealsBrRe    = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// parseMealItems turns the text after a meal label into dish names.
func parseMealItems(s string) []string {
	items := []string{}
	for _, line := range mealsBrRe.Split(s, -1) {
		line = html.UnescapeString(mealsTagRe.ReplaceAllString(line, ""))
		for _, part := range strings.Split(line, ",") {
			part = strings.TrimSpace(strings.ReplaceAll(part, "\u00a0", " "))
			part = strings.TrimSpace(strings.TrimSuffix(part, "/"))
			if part != "" {
				items = append(items, part)
			}
		}
	}
	return items
}

// parseDormMenu extracts the weekly menu from the upstream dining page.
func parseDormMenu(body string, dorm string) (DormMenu, error) {
	menu := DormMenu{Dorm: dorm, Days: []DormMenuDay{}}

	form := mealsFormRe.FindString(body)
	if form == "" {
		return menu, errors.New("next-week form not found")
	}
	nums := map[string]int{}
	for _, m := range mealsInputRe.FindAllStringSubmatch(form, -1) {
		n, _ := strconv.Atoi(m[2])
		nums[m[1]] = n
	}
	if nums["year"] == 0 || nums["month"] == 0 || nums["day"] == 0 {
		return menu, errors.New("next-week date incomplete")
	}
	next := time.Date(nums["year"], time.Month(nums["month"]), nums["day"], 0, 0, 0, 0, time.UTC)
	monday := next.AddDate(0, 0, -7)

	// The week heading is the first <b> before the NEXTYEAR form that mentions 주.
	head := body[:strings.Index(body, form)]
	for _, m := range mealsWeekRe.FindAllStringSubmatch(head, -1) {
		if strings.Contains(m[1], "주") {
			menu.Week = strings.TrimSpace(m[1])
		}
	}

	for i, row := range mealsRowRe.FindAllStringSubmatch(body, -1) {
		if i >= 7 {
			break
		}
		day := DormMenuDay{
			Date:      monday.AddDate(0, 0, i).Format("2006-01-02"),
			Breakfast: []string{}, Lunch: []string{}, Dinner: []string{},
		}
		td := row[1]
		locs := mealsLabelRe.FindAllStringSubmatchIndex(td, -1)
		for j, loc := range locs {
			end := len(td)
			if j+1 < len(locs) {
				end = locs[j+1][0]
			}
			items := parseMealItems(td[loc[1]:end])
			switch td[loc[2]:loc[3]] {
			case "아침":
				day.Breakfast = items
			case "점심":
				day.Lunch = items
			case "저녁":
				day.Dinner = items
			}
		}
		menu.Days = append(menu.Days, day)
	}
	if len(menu.Days) == 0 {
		return menu, errors.New("no menu rows parsed")
	}
	return menu, nil
}

func fetchDormMenu(r *http.Request, base, dorm string) (DormMenu, error) {
	u := base + "/livng/dining/?foodtype=" + url.QueryEscape(dorm)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
	if err != nil {
		return DormMenu{}, err
	}
	resp, err := mealsClient.Do(req)
	if err != nil {
		return DormMenu{}, errors.New("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return DormMenu{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return DormMenu{}, errors.New("read failed")
	}
	return parseDormMenu(string(b), dorm)
}

// listMeals serves the weekly dormitory menu (read-only, cached 30 minutes per dorm).
// Upstream base URL: DORM_MEAL_BASE_URL.
func listMeals(w http.ResponseWriter, r *http.Request) {
	dorm := r.URL.Query().Get("dorm")
	if dorm == "" {
		dorm = "kb"
	}
	switch dorm {
	case "kb", "sunglim", "surim":
	default:
		http.Error(w, "invalid dorm", http.StatusBadRequest)
		return
	}
	base := strings.TrimRight(shared.EnvOr("DORM_MEAL_BASE_URL", mealsDefaultBase), "/")
	key := base + "|" + dorm

	e, fresh := cachedMeals(key)
	if !fresh {
		mealsFetch.Lock()
		// Another request may have fetched while this one waited.
		if e, fresh = cachedMeals(key); !fresh {
			menu, err := fetchDormMenu(r, base, dorm)
			if err != nil {
				log.Printf("meals upstream failed (%s): %v", dorm, err)
			}
			e = mealsCacheEntry{fetchedAt: time.Now(), menu: menu, failed: err != nil}
			// A client that gave up says nothing about the upstream.
			if r.Context().Err() == nil {
				storeMeals(key, e)
			}
		}
		mealsFetch.Unlock()
	}
	if e.failed {
		http.Error(w, "meals upstream failed", http.StatusBadGateway)
		return
	}
	menu := e.menu

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(menu)
}
