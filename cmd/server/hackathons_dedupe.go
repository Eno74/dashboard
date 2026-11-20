package main

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// contestSourcePriority orders sources when the same contest comes from several: the first
// one listed becomes the shown item.
var contestSourcePriority = []string{
	"devevent", "devpost", "devfolio", "unstop", "mlh", "linkareer", "thinkgood", "contestkorea", "allcon", "wevity",
}

var (
	contestKeyYear  = regexp.MustCompile(`20\d{2}년?`)
	contestKeyRound = regexp.MustCompile(`제\s*\d+\s*회`)
)

const (
	minContestKeyRunes = 8
	contestEndSlack    = 24 * time.Hour
)

// contestKey is the title reduced for matching across sources: lower case, without the year
// and the round ("제 N 회"), letters and digits only. "" when too short to match safely.
func contestKey(title string) string {
	s := strings.ToLower(title)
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

func contestSourceRank(source string) int {
	if i := slices.Index(contestSourcePriority, source); i >= 0 {
		return i
	}
	return len(contestSourcePriority)
}

// dedupeContests merges items of different sources that are the same contest (same title key,
// ends within 24 hours). Two items of one source are never merged. The item of the highest
// priority source is kept and gets the others' values; merged values are new slices because
// items share their arrays with the source caches.
func dedupeContests(items []Hackathon) []Hackathon {
	sorted := slices.Clone(items)
	sort.SliceStable(sorted, func(i, j int) bool {
		return contestSourceRank(sorted[i].Source) < contestSourceRank(sorted[j].Source)
	})

	type group struct {
		members []Hackathon
		end     time.Time
	}
	var groups []*group
	byKey := map[string][]*group{}
	for _, h := range sorted {
		key := contestKey(h.Title)
		end, _ := hackathonEnd(h.End)
		var into *group
		if key != "" {
			for _, g := range byKey[key] {
				d := g.end.Sub(end)
				if d < 0 {
					d = -d
				}
				if d > contestEndSlack || slices.ContainsFunc(g.members, func(m Hackathon) bool { return m.Source == h.Source }) {
					continue
				}
				into = g
				break
			}
		}
		if into == nil {
			into = &group{end: end}
			groups = append(groups, into)
			if key != "" {
				byKey[key] = append(byKey[key], into)
			}
		}
		into.members = append(into.members, h)
	}

	out := make([]Hackathon, 0, len(groups))
	for _, g := range groups {
		if len(g.members) == 1 {
			out = append(out, g.members[0])
			continue
		}
		out = append(out, mergeContestGroup(g.members))
	}
	return out
}

// mergeContestGroup folds rest into the first (representative) member.
func mergeContestGroup(members []Hackathon) Hackathon {
	rep := members[0]
	others := make([]HackathonAlias, 0, len(rep.Others)+len(members)-1)
	others = append(others, rep.Others...)
	var fields, targets []string
	fields = append(fields, rep.Fields...)
	targets = append(targets, rep.Targets...)
	zeroAdded := rep.AddedAt == 0
	added := rep.AddedAt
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
