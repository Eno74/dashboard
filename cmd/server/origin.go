package main

import (
	"net/http"
	"strings"
)

// sameOriginRequests keeps other sites from using the dashboard through the owner's browser. The
// account of a request is the tailnet identity of the device it comes from, which the browser
// carries to this server whatever page asked, so every request is checked against the page's
// origin "https://"+Host (tailscale serve terminates TLS and forwards the Host header):
//   - a write must name that origin in Origin, or, without Origin, be marked
//     Sec-Fetch-Site: same-origin by the browser;
//   - an API read that the browser marks as coming from another site is refused unless it is a
//     navigation (a followed link, an OAuth provider returning to a callback), so no other page
//     can load the API as an image, script or fetch.
//
// Nothing from the request is logged.
func sameOriginRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Nothing here may be framed (clickjacking from other tailnet sites) or type-sniffed.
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
		site := r.Header.Get("Sec-Fetch-Site")
		allowed := false
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			allowed = !strings.HasPrefix(r.URL.Path, "/api/") || site == "" || site == "same-origin" || site == "none" ||
				r.Header.Get("Sec-Fetch-Mode") == "navigate"
		default:
			if origins := r.Header.Values("Origin"); len(origins) > 0 {
				allowed = len(origins) == 1 && r.Host != "" && strings.EqualFold(origins[0], "https://"+r.Host)
			} else {
				allowed = site == "same-origin"
			}
		}
		if !allowed {
			http.Error(w, "cross-origin request rejected", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
