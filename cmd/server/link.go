package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"dashboard/internal/shared"
)

// maxLinksBody leaves room for a custom icon on every link of a long list.
const maxLinksBody = 4 << 20

// maxLinkIcon caps one custom icon after base64 decoding. The web app sends a
// 96px PNG (at most ~37 KiB even uncompressed).
const maxLinkIcon = 64 << 10

// linkIconTypes are the raster formats a custom icon may have, as sniffed by
// http.DetectContentType. SVG is never accepted: it can carry scripts.
var linkIconTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/x-icon": true, "image/bmp": true,
}

// Link is one saved link. Home: shown as a shortcut on the start screen; the
// dashboard links widget lists every link either way. Icon: data: URL of a
// custom icon, "" for the site's own favicon. Monitor: the server checks the
// URL for the links widget's status dot (internal/linkstatus).
type Link struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Home    bool   `json:"home"`
	Icon    string `json:"icon"`
	Monitor bool   `json:"monitor"`
	// keepIcon: the PUT left icon out (a client from before custom icons), so the
	// link keeps the icon saved for its URL.
	keepIcon bool
}

// UnmarshalJSON treats a missing home as true, so clients that predate the
// flag keep every link on the start screen, a missing monitor as true (checking
// is on by default), and a missing (or null) icon as "keep the saved one".
func (l *Link) UnmarshalJSON(data []byte) error {
	var p struct {
		Title   string  `json:"title"`
		URL     string  `json:"url"`
		Home    *bool   `json:"home"`
		Icon    *string `json:"icon"`
		Monitor *bool   `json:"monitor"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*l = Link{Title: p.Title, URL: p.URL, Home: p.Home == nil || *p.Home, Monitor: p.Monitor == nil || *p.Monitor, keepIcon: p.Icon == nil}
	if p.Icon != nil {
		l.Icon = *p.Icon
	}
	return nil
}

// iconURL is the data: URL for stored icon bytes, "" when there are none.
func iconURL(icon []byte) string {
	if len(icon) == 0 {
		return ""
	}
	return "data:" + http.DetectContentType(icon) + ";base64," + base64.StdEncoding.EncodeToString(icon)
}

// iconBytes decodes a custom icon data: URL. ok is false unless it is "" (no
// icon, nil bytes) or base64 of an allowed raster image within maxLinkIcon
// whose declared type matches its content.
func iconBytes(icon string) (b []byte, ok bool) {
	if icon == "" {
		return nil, true
	}
	rest, found := strings.CutPrefix(icon, "data:")
	if !found {
		return nil, false
	}
	mime, payload, found := strings.Cut(rest, ";base64,")
	if !found || base64.StdEncoding.DecodedLen(len(payload)) > maxLinkIcon+2 {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(b) == 0 || len(b) > maxLinkIcon {
		return nil, false
	}
	if mime == "image/vnd.microsoft.icon" {
		mime = "image/x-icon"
	}
	sniffed := http.DetectContentType(b)
	return b, linkIconTypes[sniffed] && mime == sniffed
}

func (s *server) listLinks(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT title, url, home, icon, monitor FROM links WHERE user_id = ? ORDER BY position`, uid)
	if err != nil {
		shared.InternalError(w, "list links", err)
		return
	}
	defer rows.Close()

	out := []Link{}
	for rows.Next() {
		var l Link
		var icon []byte
		if err := rows.Scan(&l.Title, &l.URL, &l.Home, &icon, &l.Monitor); err != nil {
			shared.InternalError(w, "scan link", err)
			return
		}
		l.Icon = iconURL(icon)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list links", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// validLink accepts non-empty titles and absolute http(s) URLs without credentials.
func validLink(l Link) bool {
	if strings.TrimSpace(l.Title) == "" {
		return false
	}
	u, err := url.Parse(l.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	return true
}

// replaceLinks swaps the whole list in one transaction; array order is the display
// order. Icons go with their rows, so a removed link takes its icon along.
func (s *server) replaceLinks(w http.ResponseWriter, r *http.Request, uid int64) {
	var in []Link
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLinksBody))
	if err := dec.Decode(&in); err != nil || in == nil {
		http.Error(w, "body must be a JSON array of {title, url, home, icon, monitor}", http.StatusBadRequest)
		return
	}
	icons := make([][]byte, len(in))
	keep := false
	for i, l := range in {
		if !validLink(l) {
			http.Error(w, "each link needs a title and an http(s) url", http.StatusBadRequest)
			return
		}
		b, ok := iconBytes(l.Icon)
		if !ok {
			http.Error(w, "icon must be a data: URL of a PNG, JPEG, GIF, WebP, ICO or BMP image up to 64 KiB", http.StatusBadRequest)
			return
		}
		icons[i] = b
		keep = keep || l.keepIcon
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	defer tx.Rollback()

	if keep {
		saved, err := savedIcons(r, tx, uid)
		if err != nil {
			shared.InternalError(w, "replace links", err)
			return
		}
		for i, l := range in {
			if l.keepIcon {
				icons[i] = saved[l.URL]
			}
		}
	}

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM links WHERE user_id = ?`, uid); err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	for i, l := range in {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO links (user_id, position, title, url, home, icon, monitor) VALUES (?, ?, ?, ?, ?, ?, ?)`, uid, i, l.Title, l.URL, l.Home, icons[i], l.Monitor); err != nil {
			shared.InternalError(w, "replace links", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	s.linkStatus.CheckSoon()
	w.WriteHeader(http.StatusNoContent)
}

// savedIcons maps each URL of the account's current links to its custom icon
// (the first one in list order when a URL repeats).
func savedIcons(r *http.Request, tx *sql.Tx, uid int64) (map[string][]byte, error) {
	rows, err := tx.QueryContext(r.Context(), `SELECT url, icon FROM links WHERE user_id = ? AND icon IS NOT NULL ORDER BY position`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var u string
		var icon []byte
		if err := rows.Scan(&u, &icon); err != nil {
			return nil, err
		}
		if _, seen := out[u]; !seen {
			out[u] = icon
		}
	}
	return out, rows.Err()
}
