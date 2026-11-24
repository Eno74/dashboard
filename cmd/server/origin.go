package main

import (
	"net/http"
	"strings"

	"dashboard/internal/auth"
)

// sameOriginWrites rejects cross-site browser writes (CSRF). A mutating
// request that carries an Origin header must come from exactly
// "https://"+Host, the origin the browser used to reach this server (tailscale
// serve terminates TLS and forwards the Host header). A write without Origin is
// allowed only when it carries no session cookie (a non-browser client without
// credentials) or the browser marks it Sec-Fetch-Site: same-origin; a cookie-bearing
// write with neither is refused. Nothing from the request is logged.
func sameOriginWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Nothing here may be framed (clickjacking from sibling *.eno74.party sites) or type-sniffed.
		h := w.Header()
		h.Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if r.URL.Path == "/api" || strings.ContainsAny(r.URL.Path, "\\\x00") {
			http.NotFound(w, r)
			return
		}
		for _, part := range strings.Split(r.URL.Path, "/") {
			if part == "." || part == ".." {
				http.NotFound(w, r)
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if origins := r.Header.Values("Origin"); len(origins) > 0 {
				if len(origins) != 1 || r.Host == "" || !strings.EqualFold(origins[0], "https://"+r.Host) {
					http.Error(w, "cross-origin request rejected", http.StatusForbidden)
					return
				}
			} else if _, err := r.Cookie(auth.SessionCookie); err == nil && r.Header.Get("Sec-Fetch-Site") != "same-origin" {
				http.Error(w, "cross-origin request rejected", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
