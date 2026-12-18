package middleware

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
)

const RawRemoteIPContextKey contextKey = "raw_remote_ip"

// TrustedProxyConfig configures reverse-proxy header authentication.
// Authentication is disabled unless Header, CIDRs, and AllowedEmails are all configured.
type TrustedProxyConfig struct {
	Header        string
	CIDRs         []net.IPNet
	AllowedEmails []string
	TokenVersion  *TokenVersionStore
}

type rawRemoteIPValue struct {
	ip net.IP
}

// CaptureRawRemoteIP records the raw TCP peer IP before RealIP/Forwarded middlewares
// rewrite r.RemoteAddr. Must be registered before middleware.RealIP.
func CaptureRawRemoteIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), RawRemoteIPContextKey, rawRemoteIPValue{
			ip: ParseRemoteIP(r.RemoteAddr),
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ParseRemoteIP extracts a net.IP from host:port or a bare IP string.
func ParseRemoteIP(remoteAddr string) net.IP {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	if zoneIdx := strings.IndexByte(trimmed, '%'); zoneIdx != -1 {
		trimmed = trimmed[:zoneIdx]
	}
	trimmed = strings.Trim(trimmed, "[]")
	return net.ParseIP(trimmed)
}

func resolveTrustedProxyUser(r *http.Request, cfg TrustedProxyConfig) (email string, authenticated bool, forbidden bool) {
	if cfg.Header == "" || len(cfg.CIDRs) == 0 || len(cfg.AllowedEmails) == 0 {
		return "", false, false
	}

	var peerIP net.IP
	if v, hasCtx := r.Context().Value(RawRemoteIPContextKey).(rawRemoteIPValue); hasCtx {
		peerIP = v.ip
	} else {
		peerIP = ParseRemoteIP(r.RemoteAddr)
	}
	if peerIP == nil || !ipInCIDRs(peerIP, cfg.CIDRs) {
		return "", false, false
	}

	values := r.Header.Values(cfg.Header)
	if len(values) > 1 {
		return "", false, true
	}

	rawEmail := strings.TrimSpace(r.Header.Get(cfg.Header))
	if rawEmail == "" {
		return "", false, false
	}

	for _, allowed := range cfg.AllowedEmails {
		if strings.EqualFold(rawEmail, allowed) {
			return rawEmail, true, false
		}
	}

	return "", false, true
}

func ipInCIDRs(ip net.IP, cidrs []net.IPNet) bool {
	for i := range cidrs {
		if cidrs[i].Contains(ip) {
			return true
		}
	}
	return false
}

func writeForbidden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error": "Forbidden",
	})
}
