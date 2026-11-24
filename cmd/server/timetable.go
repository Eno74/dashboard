package main

import (
	"encoding/json"
	"net/http"
	"regexp"

	"dashboard/internal/shared"
)

const maxTimetableBody = 1 << 20

var (
	semesterRe    = regexp.MustCompile(`^20\d{2}-(1|2|summer|winter)$`)
	hhmmRe        = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	subjectCodeRe = regexp.MustCompile(`^(\d{6})?$`)
	sectionRe     = regexp.MustCompile(`^(\d{5})?$`)
)

type TimetableEntry struct {
	Course      string `json:"course"`
	Day         int    `json:"day"`
	Start       string `json:"start"`
	End         string `json:"end"`
	Room        string `json:"room"`
	Professor   string `json:"professor"`
	SubjectCode string `json:"subjectCode"`
	Section     string `json:"section"`
}

func validTimetableEntry(e TimetableEntry) bool {
	return e.Course != "" && e.Day >= 1 && e.Day <= 7 &&
		hhmmRe.MatchString(e.Start) && hhmmRe.MatchString(e.End) && e.Start < e.End &&
		subjectCodeRe.MatchString(e.SubjectCode) && sectionRe.MatchString(e.Section)
}

// listTimetableSemesters lists only semesters that contain saved classes.
func (s *server) listTimetableSemesters(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT DISTINCT semester
		FROM timetable_entries WHERE user_id = ? ORDER BY substr(semester, 1, 4) DESC,
		CASE substr(semester, 6)
			WHEN 'winter' THEN 4 WHEN '2' THEN 3 WHEN 'summer' THEN 2 ELSE 1 END DESC`, uid)
	if err != nil {
		shared.InternalError(w, "list timetable semesters", err)
		return
	}
	defer rows.Close()

	semesters := []string{}
	for rows.Next() {
		var semester string
		if err := rows.Scan(&semester); err != nil {
			shared.InternalError(w, "scan timetable semester", err)
			return
		}
		semesters = append(semesters, semester)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list timetable semesters", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, semesters)
}

func (s *server) getTimetable(w http.ResponseWriter, r *http.Request, uid int64) {
	sem := r.PathValue("semester")
	if !semesterRe.MatchString(sem) {
		http.Error(w, "invalid semester", http.StatusBadRequest)
		return
	}
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT course, day, start_time, end_time, room, professor, subject_code, section
		 FROM timetable_entries WHERE semester = ? AND user_id = ? ORDER BY id`, sem, uid)
	if err != nil {
		shared.InternalError(w, "get timetable", err)
		return
	}
	defer rows.Close()

	out := []TimetableEntry{}
	for rows.Next() {
		var e TimetableEntry
		if err := rows.Scan(&e.Course, &e.Day, &e.Start, &e.End, &e.Room, &e.Professor, &e.SubjectCode, &e.Section); err != nil {
			shared.InternalError(w, "scan timetable entry", err)
			return
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "get timetable", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// putTimetable replaces only the given semester's entries in one transaction.
func (s *server) putTimetable(w http.ResponseWriter, r *http.Request, uid int64) {
	sem := r.PathValue("semester")
	if !semesterRe.MatchString(sem) {
		http.Error(w, "invalid semester", http.StatusBadRequest)
		return
	}
	var in []TimetableEntry
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTimetableBody)).Decode(&in); err != nil || in == nil {
		http.Error(w, "body must be a JSON array of timetable entries", http.StatusBadRequest)
		return
	}
	for _, e := range in {
		if !validTimetableEntry(e) {
			http.Error(w, "invalid timetable entry", http.StatusBadRequest)
			return
		}
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "put timetable", err)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM timetable_entries WHERE semester = ? AND user_id = ?`, sem, uid); err != nil {
		shared.InternalError(w, "put timetable", err)
		return
	}
	for _, e := range in {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO timetable_entries (semester, course, day, start_time, end_time, room, professor, user_id, subject_code, section)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sem, e.Course, e.Day, e.Start, e.End, e.Room, e.Professor, uid, e.SubjectCode, e.Section); err != nil {
			shared.InternalError(w, "put timetable", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "put timetable", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
