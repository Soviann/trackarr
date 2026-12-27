package notifications

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

var blockedMetadataHosts = map[string]bool{
	"169.254.169.254":          true,
	"metadata.google.internal": true,
	"metadata.goog":            true,
	"fd00:ec2::254":            true,
}

// ValidateChannelURL verifies that raw is a valid http or https URL and does
// not target cloud instance metadata endpoints. Self-hosted LAN and localhost
// addresses are explicitly permitted for homelab services (ntfy, Gotify, etc.).
func ValidateChannelURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: URL cannot be empty", ErrInvalidURL)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		// Unwrap every *url.Error layer so raw URLs containing secret tokens are not echoed.
		for {
			var uErr *url.Error
			if !errors.As(err, &uErr) {
				break
			}
			err = uErr.Err
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: scheme must be http or https", ErrInvalidURL)
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return nil, fmt.Errorf("%w: hostname is required", ErrInvalidURL)
	}

	if blockedMetadataHosts[host] {
		return nil, fmt.Errorf("%w: cloud metadata host %q is not allowed", ErrInvalidURL, host)
	}

	if ip := net.ParseIP(host); ip != nil {
		// Block IPv4 link-local 169.254.0.0/16 (cloud metadata range).
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 169 && ip4[1] == 254 {
			return nil, fmt.Errorf("%w: link-local metadata IP %q is not allowed", ErrInvalidURL, host)
		}
		if ip.Equal(net.ParseIP("fd00:ec2::254")) {
			return nil, fmt.Errorf("%w: cloud metadata IP %q is not allowed", ErrInvalidURL, host)
		}
	}

	return parsed, nil
}

// ResolveDeepLink combines an optional publicBaseURL with a relative route
// (e.g. "/title/42") into an absolute http(s) URL. External services such as
// ntfy Click headers and Discord embeds reject relative paths, so an empty string
// is returned when no valid absolute URL can be formed.
func ResolveDeepLink(publicBaseURL, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	if u, err := ValidateChannelURL(rawPath); err == nil {
		return u.String()
	}
	base, err := ValidateChannelURL(publicBaseURL)
	if err != nil {
		return ""
	}
	baseStr := strings.TrimRight(base.String(), "/")
	if !strings.HasPrefix(rawPath, "/") {
		rawPath = "/" + rawPath
	}
	return baseStr + rawPath
}

// SanitizeNotificationURL permits only empty strings or safe relative in-app
// paths starting with "/" (and not "//" or "/\"), rejecting control characters,
// unsafe schemes, protocol-relative URLs, and external origins.
func SanitizeNotificationURL(raw string) string {
	if raw == "" {
		return ""
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return ""
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, `/\`) {
		return ""
	}
	return trimmed
}

// NewSafeHTTPClient builds an http.Client capped at timeout whose CheckRedirect
// hook validates every redirect target with ValidateChannelURL (blocking SSRF
// via 301/302/307/308 redirects to cloud metadata IPs or unsafe schemes).
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: stopped after 5 redirects", ErrInvalidURL)
			}
			if _, err := ValidateChannelURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			return nil
		},
	}
}
