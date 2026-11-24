package hackathons

import "strings"

// HackathonPlace is one offline venue. Country is an ISO 3166-1 alpha-2 code (” when
// unidentifiable). Region is one of the 17 short 시/도 names for KR, elsewhere the
// state/province in English with US and CA abbreviations expanded (” when unknown).
// Label is the place as the source shows it.
type HackathonPlace struct {
	Country string `json:"country"`
	Region  string `json:"region"`
	Label   string `json:"label"`
}

// koreanRegions maps the short 시/도 name to the other forms its leading token takes once
// koreanRegion has cut the administrative suffix, plus English romanizations (lowercase).
var koreanRegions = map[string][]string{
	"서울": {"seoul"},
	"부산": {"busan"},
	"대구": {"daegu"},
	"인천": {"incheon"},
	"광주": {"gwangju"},
	"대전": {"daejeon"},
	"울산": {"ulsan"},
	"세종": {"sejong"},
	"경기": {"gyeonggi"},
	"강원": {"gangwon"},
	"충북": {"충청북", "chungbuk", "chungcheongbuk", "north chungcheong"},
	"충남": {"충청남", "chungnam", "chungcheongnam", "south chungcheong"},
	"전북": {"전라북", "jeonbuk", "jeollabuk", "north jeolla"},
	"전남": {"전라남", "jeonnam", "jeollanam", "south jeolla"},
	"경북": {"경상북", "gyeongbuk", "gyeongsangbuk", "north gyeongsang"},
	"경남": {"경상남", "gyeongnam", "gyeongsangnam", "south gyeongsang"},
	"제주": {"jeju"},
}

var koreanRegionLookup = func() map[string]string {
	m := map[string]string{}
	for short, forms := range koreanRegions {
		m[short] = short
		for _, f := range forms {
			m[f] = short
		}
	}
	return m
}()

// koreanRegion maps the leading token of Korean place text ("서울특별시 강남구", "충남 천안",
// "경기도") to its short 시/도 name; an English name ("Seoul", "Gyeonggi-do", "North
// Jeolla Province") is read whole. ” when nothing matches.
func koreanRegion(s string) string {
	s = strings.TrimSpace(s)
	token, _, _ := strings.Cut(s, " ")
	for _, suffix := range []string{"특별자치시", "특별자치도", "특별시", "광역시", "시", "도"} {
		if t, ok := strings.CutSuffix(token, suffix); ok && t != "" {
			token = t
			break
		}
	}
	if r, ok := koreanRegionLookup[token]; ok {
		return r
	}
	en := strings.ToLower(strings.Join(strings.Fields(s), " "))
	for _, suffix := range []string{" province", " special city", " metropolitan city", " city", "-do", "-si"} {
		en = strings.TrimSuffix(en, suffix)
	}
	return koreanRegionLookup[en]
}

// countryNames lists, per ISO code, the lowercase names and aliases sources use.
var countryNames = map[string]string{
	"AE": "united arab emirates|uae", "AU": "australia", "BD": "bangladesh", "BR": "brazil",
	"CA": "canada", "CH": "switzerland", "CN": "china", "DE": "germany", "EG": "egypt",
	"ES": "spain", "FR": "france", "GB": "united kingdom|uk|great britain|england|scotland|wales|northern ireland",
	"HK": "hong kong", "ID": "indonesia", "IE": "ireland", "IN": "india", "IT": "italy", "JP": "japan",
	"KE": "kenya", "KR": "korea|south korea|republic of korea|korea, republic of|대한민국|한국",
	"LK": "sri lanka", "MX": "mexico", "MY": "malaysia", "NG": "nigeria", "NL": "netherlands",
	"NP": "nepal", "NZ": "new zealand", "PH": "philippines", "PK": "pakistan", "PL": "poland",
	"PT": "portugal", "SA": "saudi arabia", "SG": "singapore", "TH": "thailand", "TW": "taiwan",
	"US": "united states|united states of america|usa|america", "VN": "vietnam|viet nam",
}

var countryLookup = func() map[string]string {
	m := map[string]string{}
	for code, names := range countryNames {
		m[strings.ToLower(code)] = code
		for n := range strings.SplitSeq(names, "|") {
			m[n] = code
		}
	}
	return m
}()

// countryCode maps a country name, alias or known ISO code ("India", "USA", "GB") to its
// ISO 3166-1 alpha-2 code; ” when unknown.
func countryCode(name string) string {
	return countryLookup[strings.ToLower(strings.Join(strings.Fields(name), " "))]
}

// usStates and caProvinces pair each postal abbreviation with its name.
var usStates = map[string]string{
	"AL": "Alabama", "AK": "Alaska", "AZ": "Arizona", "AR": "Arkansas", "CA": "California",
	"CO": "Colorado", "CT": "Connecticut", "DE": "Delaware", "DC": "District of Columbia",
	"FL": "Florida", "GA": "Georgia", "HI": "Hawaii", "ID": "Idaho", "IL": "Illinois",
	"IN": "Indiana", "IA": "Iowa", "KS": "Kansas", "KY": "Kentucky", "LA": "Louisiana",
	"ME": "Maine", "MD": "Maryland", "MA": "Massachusetts", "MI": "Michigan", "MN": "Minnesota",
	"MS": "Mississippi", "MO": "Missouri", "MT": "Montana", "NE": "Nebraska", "NV": "Nevada",
	"NH": "New Hampshire", "NJ": "New Jersey", "NM": "New Mexico", "NY": "New York",
	"NC": "North Carolina", "ND": "North Dakota", "OH": "Ohio", "OK": "Oklahoma", "OR": "Oregon",
	"PA": "Pennsylvania", "RI": "Rhode Island", "SC": "South Carolina", "SD": "South Dakota",
	"TN": "Tennessee", "TX": "Texas", "UT": "Utah", "VT": "Vermont", "VA": "Virginia",
	"WA": "Washington", "WV": "West Virginia", "WI": "Wisconsin", "WY": "Wyoming",
}

var caProvinces = map[string]string{
	"AB": "Alberta", "BC": "British Columbia", "MB": "Manitoba", "NB": "New Brunswick",
	"NL": "Newfoundland and Labrador", "NS": "Nova Scotia", "NT": "Northwest Territories",
	"NU": "Nunavut", "ON": "Ontario", "PE": "Prince Edward Island", "QC": "Quebec",
	"SK": "Saskatchewan", "YT": "Yukon",
}

// usState expands a US state abbreviation ("CA" → "California"); ” when unknown.
func usState(abbr string) string { return usStates[strings.ToUpper(strings.TrimSpace(abbr))] }

// caProvince expands a Canadian province/territory abbreviation ("ON" → "Ontario"); ” when unknown.
func caProvince(abbr string) string { return caProvinces[strings.ToUpper(strings.TrimSpace(abbr))] }

// placeRegion normalizes a state/province for the country: US and CA abbreviations are
// expanded, KR is mapped to its short 시/도 name (” when unmatched), others kept as given.
func placeRegion(country, state string) string {
	state = strings.Join(strings.Fields(state), " ")
	switch country {
	case "US":
		if s := usState(state); s != "" {
			return s
		}
	case "CA":
		if s := caProvince(state); s != "" {
			return s
		}
	case "KR":
		return koreanRegion(state)
	}
	return state
}

// fieldsPlace builds a place from separate city, state and country fields (a country
// name or code). The label is "city, region", else "city, country", else the region
// (with the country) or the country alone. ok is false when every field is empty.
func fieldsPlace(city, state, country string) (HackathonPlace, bool) {
	city = strings.Join(strings.Fields(city), " ")
	state = strings.Join(strings.Fields(state), " ")
	country = strings.Join(strings.Fields(country), " ")
	p := HackathonPlace{Country: countryCode(country)}
	p.Region = placeRegion(p.Country, state)
	shown := p.Region
	if p.Country == "KR" {
		// The KR region is the Korean short name; the label keeps the source's text.
		if p.Region == "" {
			p.Region = koreanRegion(city)
		}
		shown = state
	}
	parts := []string{}
	add := func(s string) {
		if s != "" && len(parts) < 2 && (len(parts) == 0 || !strings.EqualFold(parts[0], s)) {
			parts = append(parts, s)
		}
	}
	add(city)
	add(shown)
	add(country)
	if len(parts) == 0 {
		return HackathonPlace{}, false
	}
	p.Label = strings.Join(parts, ", ")
	return p, true
}

// koreanPlace is a place in Korea from Korean place text ("서울 강남구", "대구").
func koreanPlace(label string) HackathonPlace {
	return HackathonPlace{Country: "KR", Region: koreanRegion(label), Label: label}
}
