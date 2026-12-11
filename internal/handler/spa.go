package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"strings"

	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/version"
)

// SPAShareResolver resolves a public share token for server-rendered OpenGraph metadata.
type SPAShareResolver interface {
	GetPublicTitle(ctx context.Context, rawToken string) (*model.PublicSharedTitle, error)
}

// SPAHandler serves the embedded Preact SPA.
// For any path not starting with /api, it serves static files or falls back to index.html.
func SPAHandler(distFS fs.FS) http.Handler {
	return SPAHandlerWithShare(distFS, nil)
}

// SPAHandlerWithShare serves the embedded Preact SPA and injects OpenGraph meta tags on /s/{token}.
func SPAHandlerWithShare(distFS fs.FS, shareResolver SPAShareResolver) http.Handler {
	sub, _ := fs.Sub(distFS, "frontend/dist")
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")

		// Explicit index.html or root is served as root to avoid http.FileServer 301 canonicalization
		if path == "" || path == "index.html" {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			r.URL.Path = "/"
			fileServer.ServeHTTP(w, r)
			return
		}

		// Try serving the file directly
		if f, err := sub.Open(path); err == nil {
			f.Close()
			if strings.HasPrefix(path, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// Server-rendered OpenGraph meta tags for public share links (/s/{token})
		if shareResolver != nil && strings.HasPrefix(path, "s/") {
			token := strings.TrimPrefix(path, "s/")
			if token != "" && !strings.Contains(token, "/") {
				if dto, err := shareResolver.GetPublicTitle(r.Context(), token); err == nil && dto != nil {
					if rawHTML, readErr := fs.ReadFile(sub, "index.html"); readErr == nil {
						rendered := injectShareOGTags(string(rawHTML), r, dto)
						w.Header().Set("Content-Type", "text/html; charset=utf-8")
						w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
						_, _ = w.Write([]byte(rendered))
						return
					}
				}
			}
		}

		// Fallback to index.html for client-side routing
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		r.URL.Path = "/"
		fileServer.ServeHTTP(w, r)
	})
}

func injectShareOGTags(indexHTML string, r *http.Request, dto *model.PublicSharedTitle) string {
	ogTitle := dto.Title
	if dto.Year > 0 {
		ogTitle = fmt.Sprintf("%s (%d)", dto.Title, dto.Year)
	}
	if dto.MyRating != nil && *dto.MyRating > 0 {
		ogTitle = fmt.Sprintf("%s — ★ %d/10", ogTitle, *dto.MyRating)
	}

	ogType := "video.tv_show"
	if dto.Type == model.TitleTypeMovie {
		ogType = "video.movie"
	}

	var meta strings.Builder
	meta.WriteString(fmt.Sprintf(`  <meta property="og:type" content="%s" />`+"\n", ogType))
	meta.WriteString(fmt.Sprintf(`  <meta property="og:title" content="%s" />`+"\n", html.EscapeString(ogTitle)))
	meta.WriteString(`  <meta property="og:site_name" content="Trackarr" />` + "\n")

	if dto.Overview != nil && strings.TrimSpace(*dto.Overview) != "" {
		desc := strings.TrimSpace(*dto.Overview)
		if runes := []rune(desc); len(runes) > 220 {
			desc = string(runes[:217]) + "..."
		}
		meta.WriteString(fmt.Sprintf(`  <meta property="og:description" content="%s" />`+"\n", html.EscapeString(desc)))
	}

	if dto.CoverURL != nil && *dto.CoverURL != "" {
		imgURL := *dto.CoverURL
		if strings.HasPrefix(imgURL, "/") && r != nil && r.Host != "" {
			scheme := "http"
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
			imgURL = fmt.Sprintf("%s://%s%s", scheme, r.Host, imgURL)
		}
		meta.WriteString(fmt.Sprintf(`  <meta property="og:image" content="%s" />`+"\n", html.EscapeString(imgURL)))
		meta.WriteString(`  <meta name="twitter:card" content="summary_large_image" />` + "\n")
	}

	out := strings.Replace(indexHTML, "<title>Trackarr</title>", fmt.Sprintf("<title>%s — Trackarr</title>", html.EscapeString(ogTitle)), 1)
	out = strings.Replace(out, "</head>", meta.String()+"</head>", 1)
	return out
}

func Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"version": version.Version,
	})
}

func PublicConfig(googleClientID, vapidPublicKey string, devLogin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// dev_login is only emitted when enabled — prod responses must not even
		// hint that the dev login flow exists. The frontend treats a missing
		// key as falsy (Login.tsx:33), so omitting is safe.
		body := map[string]any{
			"google_client_id": googleClientID,
			"vapid_public_key": vapidPublicKey,
		}
		if devLogin {
			body["dev_login"] = true
		}
		httputil.WriteJSON(w, http.StatusOK, body)
	}
}
