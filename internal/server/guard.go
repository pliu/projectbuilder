package server

import (
	"mime"
	"net"
	"net/http"
	"net/url"
)

// guard keeps other websites that are open in the user's browser away from the
// server, which has no login.
func guard(port string, next http.Handler) http.Handler {
	// A request that came by way of a foreign name has that name as its Host.
	local := func(hostport string) bool {
		host, p, err := net.SplitHostPort(hostport)
		if err != nil {
			host, p = hostport, "80"
		}
		return p == port && (host == "localhost" || host == "127.0.0.1")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !local(r.Host) {
			respondError(w, http.StatusForbidden, "forbidden", "This server only answers on its local address.", nil)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				if u, err := url.Parse(origin); err != nil || u.Scheme != "http" || !local(u.Host) {
					respondError(w, http.StatusForbidden, "forbidden", "Changes from other websites are not accepted.", nil)
					return
				}
			}
			if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
				respondError(w, http.StatusForbidden, "forbidden", "Changes must be sent as application/json.", nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
