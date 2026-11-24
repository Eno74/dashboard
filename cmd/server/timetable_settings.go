package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"

	"dashboard/internal/shared"
)

const maxTimetableSettingsBody = 64 << 10

var eclassCourseIDRe = regexp.MustCompile(`^A\d+$`)

type TimetableSettings struct {
	Semester      *string                      `json:"semester"`
	EclassCourses map[string]map[string]string `json:"eclassCourses"`
}

func (s *server) getTimetableSettings(w http.ResponseWriter, r *http.Request, uid int64) {
	out := TimetableSettings{EclassCourses: map[string]map[string]string{}}
	var courses string
	err := s.db.QueryRowContext(r.Context(),
		`SELECT semester, eclass_courses FROM timetable_settings WHERE user_id = ?`, uid).
		Scan(&out.Semester, &courses)
	if err == sql.ErrNoRows {
		shared.WriteJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		shared.InternalError(w, "get timetable settings", err)
		return
	}
	if err := json.Unmarshal([]byte(courses), &out.EclassCourses); err != nil {
		shared.InternalError(w, "decode timetable settings", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

func (s *server) putTimetableSettings(w http.ResponseWriter, r *http.Request, uid int64) {
	var in TimetableSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTimetableSettingsBody))
	if err := dec.Decode(&in); err != nil || in.EclassCourses == nil {
		http.Error(w, "body must be a timetable settings object", http.StatusBadRequest)
		return
	}
	// Consume the entire body to reject trailing JSON and enforce the byte limit.
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "body must be a single timetable settings object", http.StatusBadRequest)
		return
	}
	if in.Semester != nil && !semesterRe.MatchString(*in.Semester) {
		http.Error(w, "invalid semester", http.StatusBadRequest)
		return
	}
	for semester, courses := range in.EclassCourses {
		if !semesterRe.MatchString(semester) || courses == nil {
			http.Error(w, "invalid eclass courses", http.StatusBadRequest)
			return
		}
		for course, id := range courses {
			if course == "" || !eclassCourseIDRe.MatchString(id) {
				http.Error(w, "invalid eclass course", http.StatusBadRequest)
				return
			}
		}
	}
	courses, err := json.Marshal(in.EclassCourses)
	if err != nil {
		shared.InternalError(w, "encode timetable settings", err)
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO timetable_settings (user_id, semester, eclass_courses, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET semester = excluded.semester,
		 eclass_courses = excluded.eclass_courses, updated_at = excluded.updated_at`,
		uid, in.Semester, string(courses), time.Now().UnixMilli()); err != nil {
		shared.InternalError(w, "put timetable settings", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
