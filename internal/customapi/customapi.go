// Package customapi keeps the sources of the custom API widget: a URL the account picked, the
// request headers to send with it and how the widget shows the JSON answer (a list path and
// fields picked by path). The server makes the request, so tailnet and internal hosts work, and
// the header values stay here: they are sealed at rest and only a masked hint goes back to the
// browser. Answers are cached per source for its refresh interval and fetches are rate limited
// per account. Nothing of a source or an answer is logged.
package customapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
	"dashboard/internal/shared"
)

const (
	maxBody       = 16 << 10
	maxSources    = 50
	maxTitle      = 80
	maxURL        = 2048
	maxHeaders    = 16
	maxHeaderName = 64
	maxHeaderVal  = 4096
	maxFields     = 20
	maxLabel      = 40
	maxPath       = 200
	maxLimit      = 50
	defaultLimit  = 10
	minTTL        = 30
	maxTTL        = 86400
	defaultTTL    = 300
	// fetchesPerMinute bounds the upstream requests one account starts; cached answers are free.
	fetchesPerMinute = 30
)

// Header is a stored request header as the browser sees it: its name and a masked hint of the value.
type Header struct {
	Name string `json:"name"`
	Hint string `json:"hint"`
}

// Field is one value the widget shows: a label and the path of the value in the answer (or list item).
type Field struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Template says what the widget shows of the answer: with List, the array at that path, one row
// per item (at most Limit) with Fields read from each item; without, Fields read from the answer.
type Template struct {
	List   string  `json:"list"`
	Fields []Field `json:"fields"`
	Limit  int     `json:"limit"`
}

// Source is one custom API of an account.
type Source struct {
	ID         int64    `json:"id"`
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Headers    []Header `json:"headers"`
	Template   Template `json:"template"`
	TTLSeconds int      `json:"ttlSeconds"`
	UpdatedAt  int64    `json:"updatedAt"`
}

// headerValue is a stored header with its value; only the sealed form leaves memory.
type headerValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Server answers /api/custom-apis*.
type Server struct {
	db      *sql.DB
	tokens  oauth.Sealer
	client  *http.Client
	limiter *ratelimit.Limiter
	now     func() time.Time
	cache   *answerCache
}

// New makes the server over the custom_apis table. tokens seals the header values.
func New(db *sql.DB, tokens oauth.Sealer) *Server {
	return &Server{
		db:      db,
		tokens:  tokens,
		client:  newClient(),
		limiter: ratelimit.New(fetchesPerMinute, time.Minute),
		now:     time.Now,
		cache:   newAnswerCache(),
	}
}

// Register adds the source CRUD and GET /api/custom-apis/{id}/data.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/custom-apis", authed(s.list))
	mux.HandleFunc("POST /api/custom-apis", authed(s.create))
	mux.HandleFunc("PUT /api/custom-apis/{id}", authed(s.update))
	mux.HandleFunc("DELETE /api/custom-apis/{id}", authed(s.remove))
	mux.HandleFunc("GET /api/custom-apis/{id}/data", authed(s.data))
}

// row is a stored source with its opened headers.
type row struct {
	Source
	values []headerValue
}

func (s *Server) load(ctx context.Context, uid, id int64) (row, error) {
	var r row
	var sealed []byte
	var template string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, url, headers, template, ttl_seconds, updated_at FROM custom_apis WHERE user_id = ? AND id = ?`, uid, id).
		Scan(&r.ID, &r.Title, &r.URL, &sealed, &template, &r.TTLSeconds, &r.UpdatedAt)
	if err != nil {
		return r, err
	}
	return r, s.open(uid, &r, sealed, template)
}

func (s *Server) open(uid int64, r *row, sealed []byte, template string) error {
	if err := json.Unmarshal([]byte(template), &r.Template); err != nil {
		return err
	}
	plain, err := s.tokens.OpenCustomAPI(uid, r.ID, sealed)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(plain), &r.values); err != nil {
		return err
	}
	r.Headers = make([]Header, len(r.values))
	for i, h := range r.values {
		r.Headers[i] = Header{Name: h.Name, Hint: hint(h.Value)}
	}
	return nil
}

// hint shows the last four characters of a long value only: enough to tell two keys apart.
func hint(v string) string {
	if utf8.RuneCountInString(v) < 12 {
		return "••••"
	}
	r := []rune(v)
	return "••••" + string(r[len(r)-4:])
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, title, url, headers, template, ttl_seconds, updated_at FROM custom_apis WHERE user_id = ? ORDER BY id`, uid)
	if err != nil {
		shared.InternalError(w, "list custom apis", err)
		return
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var src row
		var sealed []byte
		var template string
		if err := rows.Scan(&src.ID, &src.Title, &src.URL, &sealed, &template, &src.TTLSeconds, &src.UpdatedAt); err != nil {
			shared.InternalError(w, "list custom apis", err)
			return
		}
		if err := s.open(uid, &src, sealed, template); err != nil {
			shared.InternalError(w, "list custom apis", err)
			return
		}
		out = append(out, src.Source)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list custom apis", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// input is the body of POST and PUT. A header without a value keeps the stored value of the
// same name (PUT only), so the browser never needs the secret to save a source again.
type input struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Headers []struct {
		Name  string  `json:"name"`
		Value *string `json:"value"`
	} `json:"headers"`
	Template   Template `json:"template"`
	TTLSeconds int      `json:"ttlSeconds"`
}

var (
	headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	// Headers the transport owns or that would change how the answer is read.
	reservedHeaders = map[string]bool{
		"Host": true, "Content-Length": true, "Content-Type": true, "Transfer-Encoding": true, "Connection": true,
		"Keep-Alive": true, "Upgrade": true, "Te": true, "Trailer": true, "Accept-Encoding": true,
		"Proxy-Authorization": true, "Proxy-Connection": true,
	}
)

// validate checks the input and returns the headers to store; stored holds the source's current
// headers (nil for a new source).
func (in *input) validate(stored []headerValue) ([]headerValue, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > maxTitle {
		return nil, errors.New("title must be 1 to 80 characters")
	}
	in.URL = strings.TrimSpace(in.URL)
	if err := checkURL(in.URL); err != nil {
		return nil, err
	}
	if len(in.Headers) > maxHeaders {
		return nil, errors.New("too many headers")
	}
	out := make([]headerValue, 0, len(in.Headers))
	seen := map[string]bool{}
	for _, h := range in.Headers {
		name := http.CanonicalHeaderKey(strings.TrimSpace(h.Name))
		if len(name) > maxHeaderName || !headerNameRe.MatchString(name) || reservedHeaders[name] || seen[name] {
			return nil, errors.New("invalid or repeated header name")
		}
		seen[name] = true
		var value string
		if h.Value != nil {
			value = *h.Value
		} else {
			found := false
			for _, old := range stored {
				if old.Name == name {
					value, found = old.Value, true
					break
				}
			}
			if !found {
				return nil, errors.New("header value is required")
			}
		}
		if len(value) > maxHeaderVal || !validHeaderValue(value) {
			return nil, errors.New("invalid header value")
		}
		out = append(out, headerValue{Name: name, Value: value})
	}
	t := &in.Template
	t.List = strings.TrimSpace(t.List)
	if len(t.List) > maxPath || len(t.Fields) > maxFields {
		return nil, errors.New("invalid template")
	}
	if t.Fields == nil {
		t.Fields = []Field{}
	}
	for i := range t.Fields {
		f := &t.Fields[i]
		f.Label, f.Path = strings.TrimSpace(f.Label), strings.TrimSpace(f.Path)
		if utf8.RuneCountInString(f.Label) > maxLabel || len(f.Path) > maxPath || f.Label == "" && f.Path == "" {
			return nil, errors.New("invalid template field")
		}
	}
	if t.Limit == 0 {
		t.Limit = defaultLimit
	}
	if t.Limit < 1 || t.Limit > maxLimit {
		return nil, errors.New("limit must be 1 to 50")
	}
	if in.TTLSeconds == 0 {
		in.TTLSeconds = defaultTTL
	}
	if in.TTLSeconds < minTTL || in.TTLSeconds > maxTTL {
		return nil, errors.New("ttlSeconds must be 30 to 86400")
	}
	return out, nil
}

// checkURL accepts an absolute http(s) URL without user info: credentials go in a header, where
// they stay on the server.
func checkURL(raw string) error {
	if len(raw) > maxURL {
		return errors.New("url is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("url must be an http or https URL")
	}
	if u.User != nil {
		return errors.New("url must not carry credentials; use a header")
	}
	return nil
}

func sameOrigin(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

// validHeaderValue rejects control characters other than tab, which would split the request.
func validHeaderValue(v string) bool {
	for i := range len(v) {
		if c := v[i]; c < ' ' && c != '\t' || c == 0x7f {
			return false
		}
	}
	return utf8.ValidString(v)
}

func decode(w http.ResponseWriter, r *http.Request, in *input) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) seal(uid, id int64, headers []headerValue) ([]byte, error) {
	plain, err := json.Marshal(headers)
	if err != nil {
		return nil, err
	}
	return s.tokens.SealCustomAPI(uid, id, string(plain)), nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, uid int64) {
	var in input
	if !decode(w, r, &in) {
		return
	}
	headers, err := in.validate(nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	template, err := json.Marshal(in.Template)
	if err != nil {
		shared.InternalError(w, "create custom api", err)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "create custom api", err)
		return
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM custom_apis WHERE user_id = ?`, uid).Scan(&count); err != nil {
		shared.InternalError(w, "create custom api", err)
		return
	}
	if count >= maxSources {
		http.Error(w, "too many custom apis", http.StatusBadRequest)
		return
	}
	now := s.now().UnixMilli()
	// The sealed headers name the row, so the row exists first.
	var id int64
	if err := tx.QueryRowContext(r.Context(),
		`INSERT INTO custom_apis (user_id, title, url, headers, template, ttl_seconds, updated_at) VALUES (?, ?, ?, x'', ?, ?, ?) RETURNING id`,
		uid, in.Title, in.URL, string(template), in.TTLSeconds, now).Scan(&id); err != nil {
		shared.InternalError(w, "create custom api", err)
		return
	}
	sealed, err := s.seal(uid, id, headers)
	if err == nil {
		_, err = tx.ExecContext(r.Context(), `UPDATE custom_apis SET headers = ? WHERE id = ?`, sealed, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		shared.InternalError(w, "create custom api", err)
		return
	}
	shared.WriteJSON(w, http.StatusCreated, sourceOf(id, &in, headers, now))
}

func sourceOf(id int64, in *input, headers []headerValue, now int64) Source {
	out := Source{ID: id, Title: in.Title, URL: in.URL, Headers: make([]Header, len(headers)), Template: in.Template, TTLSeconds: in.TTLSeconds, UpdatedAt: now}
	for i, h := range headers {
		out.Headers[i] = Header{Name: h.Name, Hint: hint(h.Value)}
	}
	return out
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func (s *Server) update(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in input
	if !decode(w, r, &in) {
		return
	}
	current, err := s.load(r.Context(), uid, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		shared.InternalError(w, "update custom api", err)
		return
	}
	// A stored value goes only to the origin it was saved for: a new scheme or host needs the
	// values again, so whoever can edit the source cannot send its keys elsewhere.
	stored := current.values
	if !sameOrigin(in.URL, current.URL) {
		stored = nil
	}
	headers, err := in.validate(stored)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	template, err := json.Marshal(in.Template)
	if err != nil {
		shared.InternalError(w, "update custom api", err)
		return
	}
	sealed, err := s.seal(uid, id, headers)
	if err != nil {
		shared.InternalError(w, "update custom api", err)
		return
	}
	// A later updated_at than any earlier answer was fetched for, so the cache never serves the old source.
	now := max(s.now().UnixMilli(), current.UpdatedAt+1)
	res, err := s.db.ExecContext(r.Context(),
		`UPDATE custom_apis SET title = ?, url = ?, headers = ?, template = ?, ttl_seconds = ?, updated_at = ? WHERE user_id = ? AND id = ?`,
		in.Title, in.URL, sealed, string(template), in.TTLSeconds, now, uid, id)
	if err != nil {
		shared.InternalError(w, "update custom api", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.NotFound(w, r)
		return
	}
	s.cache.drop(id)
	shared.WriteJSON(w, http.StatusOK, sourceOf(id, &in, headers, now))
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	res, err := s.db.ExecContext(r.Context(), `DELETE FROM custom_apis WHERE user_id = ? AND id = ?`, uid, id)
	if err != nil {
		shared.InternalError(w, "delete custom api", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.NotFound(w, r)
		return
	}
	s.cache.drop(id)
	w.WriteHeader(http.StatusNoContent)
}
