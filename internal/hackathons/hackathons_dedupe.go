package hackathons

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"dashboard/internal/shared"
)

// contestSourcePriority orders sources when the same contest comes from several: the first
// one listed becomes the shown item.
var contestSourcePriority = []string{
	"devevent", "devpost", "devfolio", "unstop", "mlh", "linkareer", "thinkgood", "contestkorea", "allcon", "wevity",
}

var (
	contestKeyYear  = regexp.MustCompile(`20\d{2}\s*년?`)
	contestKeyRound = regexp.MustCompile(`제\s*\d+\s*회`)
	// contestKeyLabel is a leading "[주최]" or "【...】" label that sites put before the title.
	contestKeyLabel = regexp.MustCompile(`^\s*(?:\[[^\]]*\]|【[^】]*】)`)
	// contestKeyNote is a parenthesized note: "(~11/26)", "(내용수정)", "(기간연장)".
	contestKeyNote = regexp.MustCompile(`\([^()]*\)`)
	// contestHostLegal is a legal-form word that one site writes and another leaves out.
	contestHostLegal = regexp.MustCompile(`\((?:주|사|재)\)|주식회사|사단법인|재단법인`)
)

const (
	// minContestKeyRunes is the shortest key that is matched (7 Hangul runes already name a
	// contest, e.g. "백석글판공모전"); "공모전" alone never is.
	minContestKeyRunes = 6
	// contestDaySlack is how many Seoul days apart the last days of one contest may be: one
	// site stores "11-29 23:59:59", another the date "11-30".
	contestDaySlack = 1
	// minContestContainRunes is the shortest key that, contained in another key, merges
	// without a matching organizer (sites name different organizers for one contest).
	minContestContainRunes = 12
	// minContestSimilarity is the bigram (Dice) similarity two keys of the same organizer
	// need. Measured on live lists: true duplicates of one organizer and deadline score
	// 0.7 and up ("타구·바쿠와 함께하는 신규 캐릭터…" vs "타구·바쿠 캐릭터…" 0.76).
	minContestSimilarity = 0.7
)

// contestKind is a kind of entry that tells two contests of one organizer apart: a photo
// contest and a video contest of the same city and deadline are two contests.
var contestKinds = []string{
	"사진", "영상", "웹툰", "만화", "포스터", "표어", "슬로건", "수기", "그림", "캐릭터",
	"음악", "노래", "시나리오", "소설", "네이밍", "로고", "엠블럼", "굿즈", "논문",
}

// contestKey is the title reduced for matching across sources: lower case, without a leading
// "[label]", parenthesized notes, the year and the round ("제 N 회"), letters and digits
// only. A label or note is kept when dropping it would leave too short a key. "" when too
// short to match safely.
func contestKey(title string) string {
	s := strings.ToLower(title)
	if t := contestKeyLabel.ReplaceAllString(s, ""); keyRunes(t) >= minContestKeyRunes {
		s = t
	}
	if t := contestKeyNote.ReplaceAllString(s, ""); keyRunes(t) >= minContestKeyRunes {
		s = t
	}
	s = contestKeyYear.ReplaceAllString(s, "")
	s = contestKeyRound.ReplaceAllString(s, "")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			n++
		}
	}
	if n < minContestKeyRunes {
		return ""
	}
	return b.String()
}

// keyRunes counts the letters and digits of s after the year and round are dropped.
func keyRunes(s string) int {
	s = contestKeyRound.ReplaceAllString(contestKeyYear.ReplaceAllString(s, ""), "")
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// contestHostKey is the organizer reduced for comparison: no legal-form words, letters and
// digits only.
func contestHostKey(host string) string {
	s := contestHostLegal.ReplaceAllString(strings.ToLower(host), "")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sameContestHost reports whether two organizer keys name the same organizer: equal, or one
// contains the other ("한국체육산업개발" in "한국체육산업개발주"). Unknown organizers never match.
func sameContestHost(a, b string) bool {
	if len([]rune(a)) < 2 || len([]rune(b)) < 2 {
		return false
	}
	return a == b || strings.Contains(a, b) || strings.Contains(b, a)
}

// contestSimilarity is the Dice coefficient of the rune bigrams of two keys, 1 when one key
// contains the other.
func contestSimilarity(a, b string) float64 {
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return 1
	}
	grams := func(s string) map[string]int {
		r := []rune(s)
		m := make(map[string]int, len(r))
		for i := 0; i+1 < len(r); i++ {
			m[string(r[i:i+2])]++
		}
		return m
	}
	ga, gb := grams(a), grams(b)
	total, common := 0, 0
	for g, n := range ga {
		total += n
		common += min(n, gb[g])
	}
	for _, n := range gb {
		total += n
	}
	if total == 0 {
		return 0
	}
	return 2 * float64(common) / float64(total)
}

// differentKinds reports whether both titles name a kind of entry and share none of them.
func differentKinds(a, b string) bool {
	var ka, kb []string
	for _, k := range contestKinds {
		if strings.Contains(a, k) {
			ka = append(ka, k)
		}
		if strings.Contains(b, k) {
			kb = append(kb, k)
		}
	}
	if len(ka) == 0 || len(kb) == 0 {
		return false
	}
	for _, k := range ka {
		if slices.Contains(kb, k) {
			return false
		}
	}
	return true
}

func contestSourceRank(source string) int {
	if i := slices.Index(contestSourcePriority, source); i >= 0 {
		return i
	}
	return len(contestSourcePriority)
}

// dedupeContests merges items that are the same contest. Their last Seoul days are at most a
// day apart, and they have the same title key, or they come from different sources and one
// long key contains the other, or they have the same organizer, titles similar by
// contestSimilarity and not naming different kinds of entry (사진 vs 영상). Two items of one
// source merge only on the same key (a site listing one contest twice). The item of the
// highest priority source is kept and gets the others' values; merged values are new slices
// because items share their arrays with the source caches.
func dedupeContests(items []Hackathon) []Hackathon {
	sorted := slices.Clone(items)
	sort.SliceStable(sorted, func(i, j int) bool {
		return contestSourceRank(sorted[i].Source) < contestSourceRank(sorted[j].Source)
	})

	type member struct {
		h    Hackathon
		key  string
		host string
	}
	type group struct {
		members []member
		day     int
	}
	var groups []*group
	for _, h := range sorted {
		m := member{h: h, key: contestKey(h.Title), host: contestHostKey(h.Host)}
		end, _ := hackathonEnd(h.End)
		day := contestLastDay(end)
		var into *group
		best := 0.0
		for _, g := range groups {
			if d := g.day - day; d > contestDaySlack || d < -contestDaySlack {
				continue
			}
			for _, o := range g.members {
				score := 0.0
				switch {
				case m.key == "" || o.key == "":
				case m.key == o.key:
					score = 2
				case o.h.Source != h.Source && containsLongKey(m.key, o.key):
					score = 1
				case o.h.Source != h.Source && sameContestHost(m.host, o.host) && !differentKinds(m.key, o.key):
					if s := contestSimilarity(m.key, o.key); s >= minContestSimilarity {
						score = s
					}
				}
				if score > best {
					best, into = score, g
				}
			}
		}
		if into == nil {
			into = &group{day: day}
			groups = append(groups, into)
		}
		into.members = append(into.members, m)
	}

	out := make([]Hackathon, 0, len(groups))
	for _, g := range groups {
		if len(g.members) == 1 {
			out = append(out, g.members[0].h)
			continue
		}
		hs := make([]Hackathon, len(g.members))
		for i, m := range g.members {
			hs[i] = m.h
		}
		out = append(out, mergeContestGroup(hs))
	}
	return out
}

// contestLastDay numbers the last Seoul day an end still runs on (a date-only end lasts until
// the next midnight, so its own date).
func contestLastDay(end time.Time) int {
	t := end.Add(-time.Nanosecond).In(shared.Seoul)
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// containsLongKey reports whether one key contains the other and the shorter one is long
// enough to name a contest on its own.
func containsLongKey(a, b string) bool {
	if len([]rune(a)) > len([]rune(b)) {
		a, b = b, a
	}
	return len([]rune(a)) >= minContestContainRunes && strings.Contains(b, a)
}

// mergeContestGroup folds rest into the first (representative) member. Among members whose
// last Seoul day is the representative's, the earliest end wins: a source that gives 17:00
// is never overruled by one that only gives the day. Another day (one site may lag behind an
// extension) keeps the representative's end.
func mergeContestGroup(members []Hackathon) Hackathon {
	rep := members[0]
	others := make([]HackathonAlias, 0, len(rep.Others)+len(members)-1)
	others = append(others, rep.Others...)
	var fields, targets []string
	fields = append(fields, rep.Fields...)
	targets = append(targets, rep.Targets...)
	zeroAdded := rep.AddedAt == 0
	added := rep.AddedAt
	end, _ := hackathonEnd(rep.End)
	for _, m := range members[1:] {
		others = append(others, HackathonAlias{ID: m.ID, Source: m.Source, URL: m.URL})
		fields = append(fields, m.Fields...)
		targets = append(targets, m.Targets...)
		if rep.Host == "" {
			rep.Host = m.Host
		}
		if rep.Prize == "" {
			rep.Prize = m.Prize
		}
		if len(rep.Places) == 0 && len(m.Places) > 0 {
			rep.Places = m.Places
		}
		if rep.Free == nil {
			rep.Free = m.Free
		}
		if m.AddedAt == 0 {
			zeroAdded = true
		} else if m.AddedAt < added {
			added = m.AddedAt
		}
		if e, ok := hackathonEnd(m.End); ok && e.Before(end) && contestLastDay(e) == contestLastDay(end) {
			end, rep.End = e, m.End
		}
	}
	rep.Others = others

	uniq := []string{}
	for _, f := range fields {
		if !slices.Contains(uniq, f) {
			uniq = append(uniq, f)
		}
	}
	if len(uniq) > 1 {
		uniq = slices.DeleteFunc(uniq, func(f string) bool { return f == "etc" })
	}
	rep.Fields = uniq

	merged := []string{}
	for _, t := range []string{"teen", "university", "adult"} {
		if slices.Contains(targets, t) {
			merged = append(merged, t)
		}
	}
	rep.Targets = merged

	if zeroAdded {
		rep.AddedAt = 0
	} else {
		rep.AddedAt = added
	}
	return rep
}

// contestTitleDeadline is a deadline time written in a title: "(~11. 23.(월) 17:00)".
var contestTitleDeadline = regexp.MustCompile(`~\s*(\d{1,2})\s*[./]\s*(\d{1,2})\.?\s*(?:\(\s*[월화수목금토일]\s*\))?\s*(\d{1,2})\s*:\s*(\d{2})`)

// titleDeadline moves the end of h to the time its title gives when that time is on the
// same Seoul day as the end and earlier: sites often store the day's end (23:59) for a
// contest whose notice closes at 17:00. Any other title date is ignored (it may be stale).
func titleDeadline(h Hackathon) Hackathon {
	m := contestTitleDeadline.FindStringSubmatch(h.Title)
	if m == nil {
		return h
	}
	end, ok := hackathonEnd(h.End)
	if !ok {
		return h
	}
	// The Seoul day the contest still runs on: a date-only end lasts until the next midnight.
	day := end.Add(-time.Nanosecond).In(shared.Seoul)
	month, _ := strconv.Atoi(m[1])
	date, _ := strconv.Atoi(m[2])
	hour, _ := strconv.Atoi(m[3])
	minute, _ := strconv.Atoi(m[4])
	if month != int(day.Month()) || date != day.Day() || hour > 23 || minute > 59 {
		return h
	}
	t := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, shared.Seoul)
	if t.Before(end) {
		h.End = t.Format(time.RFC3339)
	}
	return h
}
