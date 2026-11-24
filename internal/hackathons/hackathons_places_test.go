package hackathons

import "testing"

func TestKoreanRegion(t *testing.T) {
	for in, want := range map[string]string{
		"서울": "서울", "서울시": "서울", "서울특별시 강남구": "서울", "서울 강남구": "서울",
		"부산광역시": "부산", "대구": "대구", "인천 연수구": "인천", "광주광역시 북구": "광주",
		"대전광역시": "대전", "울산": "울산", "세종특별자치시": "세종", "세종시": "세종",
		"경기도 성남시": "경기", "경기 성남시": "경기", "강원도": "강원", "강원특별자치도 춘천시": "강원",
		"충청북도": "충북", "충북 청주시": "충북", "충청남도 천안시": "충남", "충남 천안": "충남",
		"전라북도": "전북", "전북특별자치도": "전북", "전북": "전북", "전라남도": "전남", "전남 순천시": "전남",
		"경상북도": "경북", "경북": "경북", "경상남도 창원시": "경남", "경남": "경남",
		"제주도": "제주", "제주특별자치도 제주시": "제주", "제주": "제주",
		"Seoul": "서울", "Gyeonggi-do": "경기", "North Jeolla Province": "전북", "Busan Metropolitan City": "부산",
		"코엑스": "", "전주시": "", "": "", "Tokyo": "",
	} {
		if got := koreanRegion(in); got != want {
			t.Errorf("koreanRegion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCountryCode(t *testing.T) {
	for in, want := range map[string]string{
		"India": "IN", "Thailand": "TH", "United States": "US", "USA": "US", "US": "US",
		"Canada": "CA", "CA": "CA", "United Kingdom": "GB", "UK": "GB", "GB": "GB", "England": "GB",
		"Scotland": "GB", "Spain": "ES", "ES": "ES", "Germany": "DE", "France": "FR", "Japan": "JP",
		"Singapore": "SG", "Korea": "KR", "South Korea": "KR", "Republic of Korea": "KR", " south  korea ": "KR",
		"Atlantis": "", "ZZ": "", "": "",
	} {
		if got := countryCode(in); got != want {
			t.Errorf("countryCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStateExpansion(t *testing.T) {
	if len(usStates) != 51 || len(caProvinces) != 13 {
		t.Fatalf("tables: %d US, %d CA", len(usStates), len(caProvinces))
	}
	for _, c := range []struct{ got, want string }{
		{usState("CA"), "California"}, {usState("ga"), "Georgia"}, {usState("DC"), "District of Columbia"},
		{usState("ON"), ""}, {caProvince("ON"), "Ontario"}, {caProvince("QC"), "Quebec"}, {caProvince("CA"), ""},
		{placeRegion("US", "TX"), "Texas"}, {placeRegion("US", "New York"), "New York"},
		{placeRegion("CA", "BC"), "British Columbia"}, {placeRegion("IN", "Tamil Nadu"), "Tamil Nadu"},
		{placeRegion("KR", "Seoul"), "서울"}, {placeRegion("KR", "Nowhere"), ""},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestFieldsPlace(t *testing.T) {
	for _, c := range []struct {
		city, state, country string
		want                 HackathonPlace
	}{
		{"Kolkata", "West Bengal", "India", HackathonPlace{"IN", "West Bengal", "Kolkata, West Bengal"}},
		{"Kolkata", "", "India", HackathonPlace{"IN", "", "Kolkata, India"}},
		{"", "", "Thailand", HackathonPlace{"TH", "", "Thailand"}},
		{"", "Tamil Nadu", "", HackathonPlace{"", "Tamil Nadu", "Tamil Nadu"}},
		{"Atlanta", "GA", "US", HackathonPlace{"US", "Georgia", "Atlanta, Georgia"}},
		{"Lleida", "Lleida", "ES", HackathonPlace{"ES", "Lleida", "Lleida, ES"}},
		{"Seoul", "", "South Korea", HackathonPlace{"KR", "서울", "Seoul, South Korea"}},
	} {
		got, ok := fieldsPlace(c.city, c.state, c.country)
		if !ok || got != c.want {
			t.Errorf("fieldsPlace(%q, %q, %q) = %+v, %v; want %+v", c.city, c.state, c.country, got, ok, c.want)
		}
	}
	if p, ok := fieldsPlace(" ", "", ""); ok {
		t.Errorf("empty fields gave %+v", p)
	}
}
