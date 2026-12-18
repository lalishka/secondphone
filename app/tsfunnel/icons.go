package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"net/http"
	"strconv"
)

const (
	serverTitle          = "SecondPhone"
	serverDescription    = "Turn a spare Android phone into a remote MCP server. Read screens, operate apps, reply to alerts."
	serverWebsiteURL     = "https://github.com/sweetheart-dev/secondphone"
	defaultServerIconURL = "https://raw.githubusercontent.com/sweetheart-dev/secondphone/main/docs/brand/web/icon-512.png"
)

//go:embed assets/icon-512.png
var secondPhoneIconPNG []byte

//go:embed assets/favicon.ico
var secondPhoneFaviconICO []byte

//go:embed assets/favicon-32.png
var secondPhoneFaviconPNG []byte

//go:embed assets/apple-touch-icon.png
var secondPhoneTouchIcon []byte

//go:embed assets/logo.png
var secondPhoneLogo []byte

// Serve the same approved pixels to SVG clients. The viewBox keeps a square
// canvas, and the embedded image needs no network request or external font.
var secondPhoneIconSVG = []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512" width="512" height="512"><image width="512" height="512" preserveAspectRatio="xMidYMid meet" href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(secondPhoneIconPNG) + `"/></svg>`)

type baseURLCtxKey struct{}

func withBaseURL(ctx context.Context, base string) context.Context {
	if base == "" {
		return ctx
	}
	return context.WithValue(ctx, baseURLCtxKey{}, base)
}

func baseURLFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(baseURLCtxKey{}).(string)
	return s
}

// serverIcons returns the MCP serverInfo.icons list (2025-11-25 spec).
// Over HTTP it prefers same-origin URLs served by this phone so clients that
// restrict icons to the server's own origin can render them without an
// external fetch; when no request host is known, it falls back to the static
// project icon URL recorded in server.json.
func (a *App) serverIcons(ctx context.Context) []map[string]any {
	base := baseURLFromContext(ctx)
	if base == "" && a != nil {
		base = a.publicBase
	}
	if base != "" {
		return []map[string]any{
			{
				"src":      base + "/icon.png",
				"mimeType": "image/png",
				"sizes":    []string{"512x512"},
			},
			{
				"src":      base + "/favicon.svg",
				"mimeType": "image/svg+xml",
				"sizes":    []string{"any"},
			},
		}
	}
	return []map[string]any{
		{
			"src":      defaultServerIconURL,
			"mimeType": "image/png",
			"sizes":    []string{"512x512"},
		},
	}
}

func serveIcon(w http.ResponseWriter, r *http.Request, contentType string, data []byte) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	setCORS(w)
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}
