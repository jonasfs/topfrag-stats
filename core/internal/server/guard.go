package server

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
)

// guard protects the local API:
//   - only loopback clients are served (remote access is a later, opt-in mode with TLS and tokens);
//   - the Host header must be a loopback name for our port, which defeats DNS rebinding;
//   - requests from web pages must come from a loopback origin on our port, so a website the user
//     visits can't call the daemon. Native clients send no Origin header.
func guard(port int, next http.Handler) http.Handler {
	allowedHosts := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]"} {
		allowedHosts[h+":"+strconv.Itoa(port)] = true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackAddr(r.RemoteAddr) {
			http.Error(w, "remote access is not enabled", http.StatusForbidden)
			return
		}
		if !allowedHosts[r.Host] {
			http.Error(w, "invalid host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !allowedHosts[u.Host] {
				http.Error(w, "cross-origin requests are not allowed", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
