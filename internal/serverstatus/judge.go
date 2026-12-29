package serverstatus

import (
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Level is the overall verdict the widget and the page show (and alerts will use).
type Level string

const (
	LevelOK      Level = "ok"
	LevelWarn    Level = "warn"
	LevelProblem Level = "problem"
)

// Limit is one figure's two thresholds: at or above Warn is warn, at or above Problem is problem.
type Limit struct {
	Warn    float64 `json:"warn"`
	Problem float64 `json:"problem"`
}

// Thresholds are the limits of the judged figures: percentages, and °C for temperatures.
type Thresholds struct {
	CPU         Limit `json:"cpu"`
	Memory      Limit `json:"memory"`
	Disk        Limit `json:"disk"`
	Temperature Limit `json:"temperature"`
}

// defaultThresholds apply when the variable is unset or malformed.
var defaultThresholds = Thresholds{
	CPU:         Limit{Warn: 85, Problem: 95},
	Memory:      Limit{Warn: 85, Problem: 95},
	Disk:        Limit{Warn: 85, Problem: 95},
	Temperature: Limit{Warn: 80, Problem: 90},
}

// Reason is one cause of a verdict worse than ok.
type Reason struct {
	Level Level `json:"level"`
	// Metric is cpu, memory, disk, temperature, unit (a watched service is down), unit-run (a
	// watched timer's last run failed), unit-unknown (a watched service could not be read), report
	// (an account's status reporter did not answer), backup (the last successful backup is too old;
	// Value and Limit are hours), load (the 1 minute load average stayed too high), process (one
	// process holds too much memory; Value and Limit are bytes), orca (Orca does not answer) or, for
	// the contest VM only, stale (no reading lately; Value and Limit are minutes, null when none ever came).
	Metric string `json:"metric"`
	// Name is the mount, sensor, service, account or "<command> (PID <pid>, <account>)" of a
	// process; "" for cpu, memory, load, orca, backup and stale.
	Name string `json:"name"`
	// Value is the figure (percent or °C) and Limit the threshold it reached; null for services and orca.
	Value *float64 `json:"value"`
	Limit *float64 `json:"limit"`
}

// Judge decides the verdict of a reading: the signs of a freeze (freeze.go), an account's status
// reporter not answering and a watched service down are problems, a timer whose last run failed and
// a service that could not be read warnings, as is a last successful backup older than backupStale,
// and each figure is compared with its Limit. The verdict is the worst reason.
func Judge(st *Status, t Thresholds) (Level, []Reason) {
	reasons := freezeReasons(st)
	check := func(metric, name string, value float64, limit Limit) {
		reasons = appendOver(reasons, metric, name, value, limit)
	}
	// A silent reporter is a problem, not its services down: they may well still run, but nothing
	// watches them until it answers again (docs/architecture.md '서버 상태').
	for _, r := range st.Reporters {
		if !r.Answered {
			reasons = append(reasons, Reason{Level: LevelProblem, Metric: "report", Name: r.Account})
		}
	}
	for _, u := range st.Units {
		if u.Up == nil {
			reasons = append(reasons, Reason{Level: LevelWarn, Metric: "unit-unknown", Name: u.Name})
		} else if !*u.Up {
			reasons = append(reasons, Reason{Level: LevelProblem, Metric: "unit", Name: u.Name})
		} else if u.LastRunFailed {
			reasons = append(reasons, Reason{Level: LevelWarn, Metric: "unit-run", Name: u.Name})
		}
	}
	if b := st.Backup; b != nil && b.SucceededAt != nil {
		if age := time.Duration(st.At-*b.SucceededAt) * time.Millisecond; age > backupStale {
			hours, limit := math.Floor(age.Hours()), backupStale.Hours()
			reasons = append(reasons, Reason{Level: LevelWarn, Metric: "backup", Value: &hours, Limit: &limit})
		}
	}
	if st.CPU.Percent != nil {
		check("cpu", "", *st.CPU.Percent, t.CPU)
	}
	if st.Memory != nil {
		check("memory", "", st.Memory.Percent, t.Memory)
	}
	for _, d := range st.Disks {
		check("disk", d.Mount, d.Percent, t.Disk)
	}
	for _, temp := range st.Temperatures {
		check("temperature", temp.Name, temp.Celsius, t.Temperature)
	}
	return worst(reasons), reasons
}

// appendOver adds a reason when value reached limit's warn or problem threshold.
func appendOver(reasons []Reason, metric, name string, value float64, limit Limit) []Reason {
	level := LevelOK
	threshold := limit.Warn
	if value >= limit.Problem {
		level, threshold = LevelProblem, limit.Problem
	} else if value >= limit.Warn {
		level = LevelWarn
	}
	if level == LevelOK {
		return reasons
	}
	return append(reasons, Reason{Level: level, Metric: metric, Name: name, Value: &value, Limit: &threshold})
}

// worst is the verdict of a list of reasons: ok without any.
func worst(reasons []Reason) Level {
	level := LevelOK
	for _, r := range reasons {
		if r.Level == LevelProblem {
			return LevelProblem
		}
		level = LevelWarn
	}
	return level
}

// loadThresholds reads DASHBOARD_STATUS_CPU, _MEMORY, _DISK and _TEMPERATURE, each "warn,problem".
func loadThresholds() Thresholds {
	t := defaultThresholds
	for _, v := range []struct {
		env   string
		limit *Limit
	}{
		{"DASHBOARD_STATUS_CPU", &t.CPU},
		{"DASHBOARD_STATUS_MEMORY", &t.Memory},
		{"DASHBOARD_STATUS_DISK", &t.Disk},
		{"DASHBOARD_STATUS_TEMPERATURE", &t.Temperature},
	} {
		raw := strings.TrimSpace(os.Getenv(v.env))
		if raw == "" {
			continue
		}
		limit, ok := parseLimit(raw)
		if !ok {
			log.Printf("%s ignored: want \"warn,problem\" with 0 < warn <= problem", v.env)
			continue
		}
		*v.limit = limit
	}
	return t
}

func parseLimit(raw string) (Limit, bool) {
	warnText, problemText, found := strings.Cut(raw, ",")
	if !found {
		return Limit{}, false
	}
	warn, err1 := strconv.ParseFloat(strings.TrimSpace(warnText), 64)
	problem, err2 := strconv.ParseFloat(strings.TrimSpace(problemText), 64)
	if err1 != nil || err2 != nil || !(warn > 0 && warn <= problem) {
		return Limit{}, false
	}
	return Limit{Warn: warn, Problem: problem}, true
}
