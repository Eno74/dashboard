package hackathons

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"dashboard/internal/shared"
)

const wevityPage1 = `<html><body>
<ul class="list">
	<li class="top">
		<div class="tit">공모전명</div>
		<div class="organ">주최사</div>
		<div class="day">현재현황</div>
	</li>
	<li ><!--class="bg" -->
		<div class="tit">
			<a href="?c=find&s=1&mode=ing&gub=1&gbn=view&gp=1&ix=112343">VIVID AI 해커톤 &amp; 영상 공모전  <span class='stat spec'>SPECIAL</span> </a>
			<div class="sub-tit">분야 : 광고/마케팅, 영상/UCC/사진, 웹/모바일/IT</div>
		</div>
		<div class="organ">(주)아캐인</div>
		<div class="day">
			D-10							<span class="dday ing">접수중</span>
		</div>
	</li>
	<li  class='bg'>
		<div class="tit">
			<a href="?c=find&s=1&mode=ing&gub=1&gbn=view&gp=1&ix=200">끝난 공모전</a>
			<div class="sub-tit">분야 : 기타</div>
		</div>
		<div class="organ">어딘가</div>
		<div class="day">D+3 <span class="dday end">마감</span></div>
	</li>
	<li >
		<div class="tit">
			<a href="?c=find&s=1&mode=ing&gub=1&gbn=view&gp=1&ix=300">오늘 마감 글쓰기</a>
			<div class="sub-tit">분야 : 문학/글/시나리오</div>
		</div>
		<div class="organ">작필</div>
		<div class="day">D-day <span class="dday ing">접수중</span></div>
	</li>
</ul>
</body></html>`

const wevityPage2 = `<ul class="list">
	<li><div class="tit"><a href="?c=find&gbn=view&gp=2&ix=112343">VIVID AI 해커톤 &amp; 영상 공모전</a></div>
		<div class="day">D-10</div></li>
	<li><div class="tit"><a href="?c=find&gbn=view&gp=2&ix=400">둘째 쪽 공모전</a>
		<div class="sub-tit">분야 : 디자인/캐릭터/웹툰</div></div>
		<div class="organ">주최</div><div class="day">D-1</div></li>
</ul>`

func setWevityNow(t *testing.T) {
	t.Helper()
	orig := hackathonNow
	// 23:30 Seoul on Nov 20 is still 2026-11-20 in Seoul (UTC is 14:30 the same day).
	hackathonNow = func() time.Time { return time.Date(2026, 11, 20, 23, 30, 0, 0, shared.Seoul) }
	t.Cleanup(func() { hackathonNow = orig })
}

func newWevityServer(t *testing.T, pages map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("c") != "find" || q.Get("gbn") != "list" || q.Get("mode") != "ing" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		body, ok := pages[q.Get("gp")]
		if !ok {
			http.Error(w, "missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchWevity(t *testing.T) {
	setWevityNow(t)
	srv := newWevityServer(t, map[string]string{"1": wevityPage1, "2": wevityPage2})
	items, err := fetchWevity(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, h := range items {
		ids = append(ids, h.ID)
	}
	if want := []string{"wevity:112343", "wevity:300", "wevity:400"}; !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	h := items[0]
	if h.Source != "wevity" || h.Title != "VIVID AI 해커톤 & 영상 공모전" || h.Host != "(주)아캐인" {
		t.Errorf("item = %+v", h)
	}
	if h.URL != "https://www.wevity.com/?c=find&s=1&gub=1&gbn=view&ix=112343" {
		t.Errorf("url = %q", h.URL)
	}
	if h.End != "2026-11-30" || h.Start != nil || h.PeriodKind != "apply" {
		t.Errorf("period = %v %q %q", h.Start, h.End, h.PeriodKind)
	}
	if want := []string{"광고/마케팅", "영상/UCC/사진", "웹/모바일/IT"}; !slices.Equal(h.Tags, want) {
		t.Errorf("tags = %v", h.Tags)
	}
	if !slices.Contains(h.Fields, "hackathon") || !slices.Contains(h.Fields, "design") || !slices.Contains(h.Fields, "it") {
		t.Errorf("fields = %v", h.Fields)
	}
	if h.Online || h.Free != nil || h.Places == nil || len(h.Places) != 0 || len(h.Targets) != 0 {
		t.Errorf("defaults = %+v", h)
	}
	if items[1].End != "2026-11-20" {
		t.Errorf("D-day end = %q", items[1].End)
	}
	if items[2].End != "2026-11-21" || !slices.Equal(items[2].Fields, []string{"design"}) {
		t.Errorf("page 2 item = %+v", items[2])
	}
}

func TestFetchWevityMonthRollover(t *testing.T) {
	setWevityNow(t)
	page := `<ul class="list"><li><a href="?gbn=view&ix=1">긴 공모전</a><div class="day">D-45</div></li></ul>`
	items, err := fetchWevity(context.Background(), newWevityServer(t, map[string]string{"1": page}).URL)
	if err != nil || len(items) != 1 || items[0].End != "2027-01-04" {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
}

func TestFetchWevityNoList(t *testing.T) {
	setWevityNow(t)
	srv := newWevityServer(t, map[string]string{"1": "<html>점검 중</html>", "2": wevityPage2})
	if _, err := fetchWevity(context.Background(), srv.URL); !errors.Is(err, errHackathonUpstream) {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchWevityFirstPageFails(t *testing.T) {
	setWevityNow(t)
	srv := newWevityServer(t, map[string]string{"2": wevityPage2})
	if _, err := fetchWevity(context.Background(), srv.URL); err == nil {
		t.Fatal("want error")
	}
}

func TestFetchWevityLaterPageFails(t *testing.T) {
	setWevityNow(t)
	srv := newWevityServer(t, map[string]string{"1": wevityPage1, "2": "<html>no list</html>"})
	items, err := fetchWevity(context.Background(), srv.URL)
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %d, err = %v", len(items), err)
	}
}
