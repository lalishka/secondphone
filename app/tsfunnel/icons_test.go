package main

import (
	"bytes"
	"io"
	"net/http"
	"testing"
)

func TestIconRoutes(t *testing.T) {
	app, _, srv := newTestApp(t)

	cases := []struct {
		path     string
		wantType string
		wantBody []byte
	}{
		{"/favicon.ico", "image/x-icon", secondPhoneFaviconICO},
		{"/favicon.png", "image/png", secondPhoneFaviconPNG},
		{"/logo.png", "image/png", secondPhoneLogo},
		{"/icon.png", "image/png", secondPhoneIconPNG},
		{"/apple-touch-icon.png", "image/png", secondPhoneTouchIcon},
		{"/apple-touch-icon-precomposed.png", "image/png", secondPhoneTouchIcon},
		{"/favicon.svg", "image/svg+xml", secondPhoneIconSVG},
		{"/icon.svg", "image/svg+xml", secondPhoneIconSVG},
	}

	// Icons stay reachable even while paused so connector cards keep rendering.
	app.setPaused(true)

	for _, tc := range cases {
		resp, err := http.Get(srv.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tc.path, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); got != tc.wantType {
			t.Errorf("GET %s Content-Type = %q, want %q", tc.path, got, tc.wantType)
		}
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("GET %s CORS = %q, want *", tc.path, got)
		}
		if !bytes.Equal(body, tc.wantBody) {
			t.Errorf("GET %s body length = %d, want %d", tc.path, len(body), len(tc.wantBody))
		}

		headReq, _ := http.NewRequest(http.MethodHead, srv.URL+tc.path, nil)
		headResp, err := http.DefaultClient.Do(headReq)
		if err != nil {
			t.Fatalf("HEAD %s: %v", tc.path, err)
		}
		headBody, _ := io.ReadAll(headResp.Body)
		headResp.Body.Close()
		if headResp.StatusCode != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200", tc.path, headResp.StatusCode)
		}
		if len(headBody) != 0 {
			t.Errorf("HEAD %s returned %d bytes, want empty body", tc.path, len(headBody))
		}

		postResp, err := http.Post(srv.URL+tc.path, "text/plain", nil)
		if err != nil {
			t.Fatalf("POST %s: %v", tc.path, err)
		}
		postResp.Body.Close()
		if postResp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", tc.path, postResp.StatusCode)
		}
		if got := postResp.Header.Get("Allow"); got != "GET, HEAD" {
			t.Errorf("POST %s Allow = %q, want GET, HEAD", tc.path, got)
		}
	}
}
