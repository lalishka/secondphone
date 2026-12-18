package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIconAssetsAreValidAndInSync(t *testing.T) {
	// These are the public assets supplied with SecondPhone, including
	// separate sizes for the browser tab and the iOS home screen.
	for name, data := range map[string][]byte{
		"icon-512.png":         secondPhoneIconPNG,
		"favicon-32.png":       secondPhoneFaviconPNG,
		"apple-touch-icon.png": secondPhoneTouchIcon,
		"favicon.ico":          secondPhoneFaviconICO,
	} {
		src, err := os.ReadFile(filepath.Join("..", "..", "docs", "brand", "web", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(src, data) {
			t.Errorf("embedded %s differs from the approved original", name)
		}
	}
	if !bytes.Contains(secondPhoneIconSVG, []byte(`preserveAspectRatio="xMidYMid meet"`)) ||
		!bytes.Contains(secondPhoneIconSVG, []byte("data:image/png;base64,"+base64.StdEncoding.EncodeToString(secondPhoneIconPNG))) {
		t.Error("SVG must contain the approved icon at its original aspect ratio")
	}
	size, err := png.DecodeConfig(bytes.NewReader(secondPhoneIconPNG))
	if err != nil || size.Width != 512 || size.Height != 512 {
		t.Error("icon must match the 512x512 size advertised to clients")
	}
	// Standard ICO header: reserved=0, type=1 (icon), count>=1.
	if len(secondPhoneFaviconICO) < 22 || !bytes.HasPrefix(secondPhoneFaviconICO, []byte{0, 0, 1, 0}) {
		t.Error("embedded favicon.ico lacks standard ICO header")
	}
	if !strings.HasPrefix(string(secondPhoneIconSVG), "<svg ") || !strings.Contains(string(secondPhoneIconSVG), `xmlns="http://www.w3.org/2000/svg"`) {
		t.Error("embedded favicon.svg is not a standalone SVG")
	}
}

func TestFallbackIconMatchesRegistry(t *testing.T) {
	manifest, err := os.ReadFile(filepath.Join("..", "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	var registered struct {
		Icons []struct{ Src string }
	}
	if err := json.Unmarshal(manifest, &registered); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	if len(registered.Icons) == 0 || app.serverIcons(t.Context())[0]["src"] != registered.Icons[0].Src {
		t.Error("fallback icon must use SecondPhone's published asset")
	}
}

func TestBrowserIconSizes(t *testing.T) {
	_, _, srv := newTestApp(t)
	for path, size := range map[string]int{
		"/icon.png": 512, "/favicon.png": 32, "/apple-touch-icon.png": 180,
		"/apple-touch-icon-precomposed.png": 180, "/logo.png": 132,
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		config, err := png.DecodeConfig(resp.Body)
		resp.Body.Close()
		if err != nil || config.Width != size || config.Height != size {
			t.Errorf("%s should be %dpx square", path, size)
		}
	}
}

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

func TestMCPInitializeOverHTTPUsesSameOriginIcons(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, clientID)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`))
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status = %d", resp.StatusCode)
	}
	var payload struct {
		Result struct {
			ServerInfo struct {
				Name        string `json:"name"`
				Title       string `json:"title"`
				Version     string `json:"version"`
				Description string `json:"description"`
				WebsiteURL  string `json:"websiteUrl"`
				Icons       []struct {
					Src      string   `json:"src"`
					MimeType string   `json:"mimeType"`
					Sizes    []string `json:"sizes"`
				} `json:"icons"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	info := payload.Result.ServerInfo
	if info.Name != "secondphone" || info.Title != serverTitle || info.Version != serverVersion || info.WebsiteURL != serverWebsiteURL {
		t.Fatalf("unexpected serverInfo: %+v", info)
	}
	if len(info.Icons) != 2 {
		t.Fatalf("serverInfo.icons = %+v, want 2 icons", info.Icons)
	}
	if !strings.HasSuffix(info.Icons[0].Src, "/icon.png") || info.Icons[0].MimeType != "image/png" {
		t.Errorf("icons[0] = %+v, want same-origin /icon.png", info.Icons[0])
	}
	if !strings.HasSuffix(info.Icons[1].Src, "/favicon.svg") || info.Icons[1].MimeType != "image/svg+xml" {
		t.Errorf("icons[1] = %+v, want same-origin /favicon.svg", info.Icons[1])
	}
}

func TestConsentAndOwnerPagesLinkIcons(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	form := authorizeForm(clientID, "")
	form.Del("pairing_code")

	resp, err := http.Get(srv.URL + "/oauth/authorize?" + form.Encode())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	page := string(body)
	for _, want := range []string{
		`<link rel="icon" type="image/png" sizes="32x32" href="/favicon.png">`,
		`class="mark" src="/logo.png"`,
		`<link rel="icon" type="image/svg+xml" href="/favicon.svg">`,
		`<link rel="apple-touch-icon" href="/apple-touch-icon.png">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("consent page missing %s", want)
		}
	}
}
