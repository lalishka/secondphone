package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Attempts count across code rotations, successful logins and restarts.
// The tenth failure has no time-based bypass. Only local owner reset clears it.
const (
	pairingFreeAttempts = 5
	pairingBaseLockout  = 30 * time.Second
	pairingMaxLockout   = 15 * time.Minute
	pairingHardLimit    = 10
)

type pairingResult int

const (
	pairingOK pairingResult = iota
	pairingMismatch
	pairingLocked
	pairingUnavailable
)

func isSixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// normalizePairingCode drops the separators people type when copying the
// "123 456" form shown in the app.
func normalizePairingCode(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(s))
}

// fetchPairingCode asks the Android app for the code it is displaying.
func (a *App) fetchPairingCode() (string, error) {
	res, err := a.callPhoneRPC(context.Background(), "pairing_code", nil)
	if err != nil {
		return "", err
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", err
	}
	if !isSixDigits(out.Code) {
		return "", errors.New("phone returned no pairing code")
	}
	return out.Code, nil
}

// checkPairingCode verifies input against the app's code. The lockout check
// and the failure bookkeeping happen under one lock so concurrent guesses
// cannot all slip through before the first one is counted. When the result
// is pairingLocked, the duration is how long the caller has to wait.
func (a *App) checkPairingCode(input string) (pairingResult, time.Duration) {
	result, wait, counted := a.tryPairingCode(input)
	if counted != "" {
		a.recordEvent(counted, "", "", "", "")
	}
	return result, wait
}

// tryPairingCode does the work of checkPairingCode. counted is the kind of
// entry the activity log gets for a guess that was counted, or "".
func (a *App) tryPairingCode(input string) (result pairingResult, wait time.Duration, counted string) {
	want, err := a.pairingCode()
	available := err == nil && isSixDigits(want)
	got := normalizePairingCode(input)
	now := a.now()

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.pairFailures >= pairingHardLimit {
		return pairingLocked, 0, ""
	}
	if now.Before(a.pairLockedUntil) {
		return pairingLocked, a.pairLockedUntil.Sub(now), ""
	}
	if !available {
		// Fail closed: without the phone's code nothing can be approved.
		return pairingUnavailable, 0, ""
	}
	if !isSixDigits(got) {
		// Malformed input cannot match and must not spend the owner's attempts.
		return pairingMismatch, 0, ""
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 {
		return pairingOK, 0, ""
	}

	return a.countPairingFailureLocked(now)
}

// countPairingFailureLocked counts one wrong answer: a wrong code, or a wrong
// number picked on the phone. The caller holds a.mu.
func (a *App) countPairingFailureLocked(now time.Time) (result pairingResult, wait time.Duration, counted string) {
	a.pairFailures++
	a.pairLastFailure = now
	if a.pairFailures >= pairingHardLimit {
		a.pairLockedUntil = time.Time{}
		a.savePairingLocked()
		return pairingLocked, 0, activityPairingLocked
	}
	if a.pairFailures < pairingFreeAttempts {
		a.savePairingLocked()
		return pairingMismatch, 0, activityPairingFailed
	}
	lock := pairingMaxLockout
	if shift := a.pairFailures - pairingFreeAttempts; shift < 5 {
		lock = pairingBaseLockout << shift
	}
	a.pairLockedUntil = now.Add(lock)
	a.savePairingLocked()
	return pairingLocked, lock, activityPairingLocked
}

// The caller holds a.mu. A hard lock has no retry time.
func (a *App) pairingStatusLocked() controlPairing {
	now := a.now()
	p := controlPairing{Failures: a.pairFailures, OwnerResetRequired: a.pairFailures >= pairingHardLimit}
	if left := a.pairLockedUntil.Sub(now); left > 0 {
		p.LockedForMS = left.Milliseconds()
	}
	return p
}

// unlockPairing lifts the lockout and forgets the wrong codes counted so far.
// Only the app can ask for it, over the local link: the person holding the
// phone is the one the limiter protects. It returns the count it cleared.
func (a *App) unlockPairing() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	cleared := a.pairFailures
	a.pairFailures = 0
	a.pairLastFailure = time.Time{}
	a.pairLockedUntil = time.Time{}
	a.savePairingLocked()
	return cleared
}

// pairingState is the part of the attempt limiter that is written to disk.
type pairingState struct {
	Failures      int   `json:"failures"`
	LastFailureMS int64 `json:"last_failure_ms"`
	LockedUntilMS int64 `json:"locked_until_ms,omitempty"`
}

// savePairingLocked stores the limiter with the rest of the state. It is
// written when the count changes, which the limiter itself keeps rare: a wrong
// code during a lockout changes nothing. The caller holds a.mu.
func (a *App) savePairingLocked() {
	if a.pairFailures == 0 {
		if a.state.Pairing == nil {
			return
		}
		a.state.Pairing = nil
	} else {
		p := &pairingState{Failures: a.pairFailures, LastFailureMS: a.pairLastFailure.UnixMilli()}
		if !a.pairLockedUntil.IsZero() {
			p.LockedUntilMS = a.pairLockedUntil.UnixMilli()
		}
		a.state.Pairing = p
	}
	if err := a.saveStateLocked(); err != nil {
		log.Printf("[OAuth] Could not store the pairing attempt count: %v", err)
	}
}

// restorePairingLocked brings the limiter back after a restart. Times that
// cannot be right, which a changed clock or a damaged file can produce, are
// pulled back to what the limiter could have set itself, so a bad value can
// extend a temporary lock. The cumulative limit is independent of time.
// The caller holds a.mu.
func (a *App) restorePairingLocked() {
	p := a.state.Pairing
	if p == nil || p.Failures <= 0 {
		a.state.Pairing = nil
		return
	}
	now := a.now()
	a.pairFailures = min(p.Failures, pairingHardLimit)
	a.pairLastFailure = time.UnixMilli(p.LastFailureMS)
	if a.pairLastFailure.After(now) {
		a.pairLastFailure = now
	}
	if p.LockedUntilMS > 0 {
		a.pairLockedUntil = time.UnixMilli(p.LockedUntilMS)
		if limit := now.Add(pairingMaxLockout); a.pairLockedUntil.After(limit) {
			a.pairLockedUntil = limit
		}
	}
}

// Check the current policy even when the registration predates this version.
func validRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || strings.ContainsAny(raw, "#\\") || u.Hostname() == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return isLoopbackHost(u.Hostname())
	case "cursor", "vscode", "vscode-insiders", "claude":
		return true
	}
	return false
}

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// redirectAllowed reports whether redirectURI is one the client registered.
// Loopback redirects match on any port (RFC 8252 section 7.3), since native
// clients pick an ephemeral port per login.
func redirectAllowed(c OAuthClient, redirectURI string) bool {
	got, err := url.Parse(redirectURI)
	if err != nil || !validRedirectURI(redirectURI) {
		return false
	}
	for _, reg := range c.RedirectURIs {
		if reg == redirectURI {
			return true
		}
		want, err := url.Parse(reg)
		if err != nil {
			continue
		}
		if want.Scheme == "http" && got.Scheme == "http" && validRedirectURI(reg) &&
			isLoopbackHost(want.Hostname()) && want.Hostname() == got.Hostname() &&
			want.Path == got.Path && want.RawQuery == got.RawQuery {
			return true
		}
	}
	return false
}

// pkceProblem explains why an authorization request does not meet the PKCE
// requirement, or returns "" when it does. An S256 challenge is the
// unpadded base64url form of a SHA-256 digest: always 43 characters.
func pkceProblem(cat *catalog, challenge, method string) string {
	if challenge == "" {
		return cat.T("err_pkce_missing")
	}
	if method != "S256" {
		return cat.T("err_pkce_method")
	}
	if len(challenge) != 43 {
		return cat.T("err_pkce_invalid")
	}
	for i := 0; i < len(challenge); i++ {
		c := challenge[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return cat.T("err_pkce_invalid")
		}
	}
	return ""
}

type consentData struct {
	UserCode            string
	ClientName          string
	ClientID            string
	RedirectURI         string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	ReadOnly            bool
	Error               string
	Fatal               bool
}

// The page is assembled by hand rather than with html/template: the template
// package's reflection stops the linker from dropping unused methods, which
// costs about 7 MB in the Android binary. Every value goes through esc().
const consentBrandMark = `<div class="brand"><img class="mark" src="/logo.png" width="44" height="44" alt="">`

const consentHeadPrefix = `<!doctype html>
<html lang="`

const consentHeadMid = `"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light dark">
<title>`

const consentHeadStyle = `</title>
<link rel="icon" type="image/png" sizes="32x32" href="/favicon.png">
<link rel="icon" type="image/svg+xml" href="/favicon.svg">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<style>
:root{
  color-scheme:light dark;
  --ground:#f3f6fa;--surface:#fff;--control:#edf1f7;--divider:#e7ebf1;--outline:#7d899c;
  --ink:#162235;--secondary:#506076;--hint:#59697d;--accent:#145bde;--primary:#165fdf;--active:#e6f0ff;
  --caution:#8b4705;--warning:#fff2da;--danger:#b33241
}
@media (prefers-color-scheme: dark){
  :root{
    --ground:#10141c;--surface:#1c2330;--control:#2c3647;--divider:#333e50;--outline:#7d8da5;
    --ink:#f5f8ff;--secondary:#bdc9db;--hint:#a7b5ca;--accent:#8dbaff;--primary:#2364dc;--active:#1b345a;
    --caution:#ffca80;--warning:#402e1c;--danger:#ffa1a8
  }
}
*{box-sizing:border-box}
body{font:1rem/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;background:var(--ground);color:var(--ink);margin:0;padding:clamp(12px,4vw,48px);min-height:100vh;display:flex;overflow-wrap:anywhere}
:lang(ko){word-break:keep-all}
.card{background:var(--surface);border-radius:24px;padding:clamp(20px,5vw,36px);max-width:520px;min-width:0;width:100%;margin:auto}
.brand{display:flex;gap:14px;align-items:center;margin-bottom:16px}
.mark{flex:none;border-radius:12px}
h1{margin:0;font-size:clamp(1.375rem,4vw,1.75rem);letter-spacing:-.03em;line-height:1.22}
p{color:var(--secondary);font-size:.96rem;margin:0}
strong{color:var(--ink);font-weight:650}
dl{display:grid;grid-template-columns:fit-content(35%) minmax(0,1fr);gap:8px 16px;margin:20px 0 24px;padding:16px;background:var(--ground);border-radius:16px;font-size:.875rem}
dt{color:var(--secondary)}
dd{margin:0;font-weight:550;unicode-bidi:isolate;word-break:normal}
label,.scopes legend{display:block;font-weight:650;margin:0 0 10px;padding:0}
.scopes{border:0;margin:0 0 24px;padding:0;min-width:0}
.opt,.remember{display:flex;gap:12px;align-items:flex-start;cursor:pointer}
.opt{border:1px solid var(--divider);border-radius:16px;padding:14px;margin-bottom:10px;font-weight:400}
.opt:last-child{margin-bottom:0}
.opt:has(input:checked){border-color:var(--accent);background:var(--active)}
input[type=radio],input[type=checkbox]{flex:none;margin:2px 0 0;width:20px;height:20px;accent-color:var(--accent)}
.opt-t{display:block;font-weight:650}
.opt-d,.hint{display:block;color:var(--secondary);font-size:.875rem;font-weight:400;margin-top:5px}
.opt code{display:block;color:var(--secondary);font-size:.8125rem;font-weight:400}
.more{margin:20px 0 0}.more summary{cursor:pointer;font-size:.9375rem;color:#506076}
.remember{margin:12px 0 0;font-size:.9375rem;font-weight:550}
.remember + .hint{margin-left:32px}
input[type=text]{width:100%;padding:14px 10px;border-radius:14px;border:1px solid var(--outline);background:var(--ground);color:var(--ink);caret-color:var(--accent);font:700 1.625rem ui-monospace,monospace;font-variant-numeric:tabular-nums;letter-spacing:.16em;text-align:center}
input[type=text]::placeholder{color:var(--hint)}
#request{font-size:1rem;letter-spacing:.06em}
.err,.warning,.ok{margin:0 0 20px;padding:14px 16px;border-radius:14px;background:var(--warning);color:var(--caution);font-size:.9375rem}
button,select,.star a{font:inherit;font-weight:600;cursor:pointer;border-radius:14px;min-height:50px;padding:13px 16px}
button{width:100%;margin-top:24px;border:0;background:var(--primary);color:white}
.secondary,.star a{background:var(--control);color:var(--ink)}
button + button{margin-top:10px}
:focus-visible{outline:3px solid var(--accent);outline-offset:3px}
.star a{display:inline-flex;align-items:center;gap:8px;margin-top:16px;text-decoration:none}
.star svg{flex:none;color:var(--caution)}
.foot{margin-top:24px;padding-top:16px;border-top:1px solid var(--divider);font-size:.8125rem;color:var(--hint);text-align:center}
@media (hover:hover){button:hover,.star a:hover{filter:brightness(.93)}.opt:hover{border-color:var(--outline)}}
@media (prefers-reduced-motion:no-preference){button:active,.star a:active{transform:scale(.98)}}
@media (max-width:420px){dl{display:block}dd+dt{margin-top:8px}.opt{gap:10px;padding:12px}.brand{gap:10px}}
@media (max-width:360px){.brand{flex-direction:column;align-items:flex-start}}
</style></head><body><main class="card">
`

var esc = html.EscapeString

func consentHeadHTML(cat *catalog) string {
	return consentHeadPrefix + esc(cat.Lang) + consentHeadMid + esc(cat.T("page_title")) + consentHeadStyle
}

// consentIntroHTML escapes both the translation template and the client name
// before placing the client name inside <strong>, so a translation cannot
// inject HTML.
func consentIntroHTML(cat *catalog, clientName, scope string) string {
	key := "consent_intro_read"
	if scopeAllowsControl(scope) {
		key = "consent_intro_full"
	}
	tmpl := esc(cat.T(key))
	strongName := "<strong>" + esc(clientName) + "</strong>"
	if strings.Contains(tmpl, "%s") {
		return strings.Replace(tmpl, "%s", strongName, 1)
	}
	return strongName + " " + tmpl
}

func renderConsent(w http.ResponseWriter, status int, cat *catalog, d consentData) {
	if cat == nil {
		cat = defaultCatalog
	}
	var b strings.Builder
	b.WriteString(consentHeadHTML(cat))
	if d.Fatal {
		b.WriteString(consentBrandMark + "<h1>" + esc(cat.T("fatal_heading")) + "</h1></div>\n<p>" + esc(d.Error) + "</p>")
	} else {
		name := esc(d.ClientName)
		b.WriteString(consentBrandMark + "<h1>" + esc(cat.T("consent_heading")) + "</h1></div>\n")
		b.WriteString("<p>" + consentIntroHTML(cat, d.ClientName, d.Scope) + "</p>\n")
		b.WriteString("<dl>\n<dt>" + esc(cat.T("label_client")) + "</dt><dd>" + name + "</dd>\n")
		if d.UserCode != "" {
			b.WriteString("<dt>" + esc(cat.T("label_request_code")) + "</dt><dd>" + esc(d.UserCode) + "</dd>")
		} else {
			b.WriteString("<dt>" + esc(cat.T("label_returns_to")) + "</dt><dd>" + esc(d.RedirectURI) + "</dd>\n")
		}
		b.WriteString("<dt>" + esc(cat.T("label_permissions")) + "</dt><dd>" + esc(d.Scope) + "</dd>\n</dl>\n")
		if d.UserCode != "" {
			b.WriteString(`<p class="warning">` + esc(cat.T("device_verify_warning")) + `</p>
<form method="POST" action="/oauth/verify" autocomplete="off"><input type="hidden" name="user_code" value="` + esc(d.UserCode) + `">`)
		} else {
			b.WriteString(`<form method="POST" action="/oauth/authorize" autocomplete="off">` + "\n")
			for _, f := range [][2]string{
				{"client_id", d.ClientID},
				{"redirect_uri", d.RedirectURI},
				{"state", d.State},
				{"code_challenge", d.CodeChallenge},
				{"code_challenge_method", d.CodeChallengeMethod},
				{"scope", d.Scope},
			} {
				b.WriteString(`<input type="hidden" name="` + f[0] + `" value="` + esc(f[1]) + `">` + "\n")
			}
		}
		if scopeAllowsControl(d.Scope) {
			fullChecked, readChecked := " checked", ""
			if d.ReadOnly {
				fullChecked, readChecked = "", " checked"
			}
			b.WriteString(`<fieldset class="scopes"><legend>` + esc(cat.T("scope_choose_label")) + `</legend>`)
			b.WriteString(`<label class="opt"><input type="radio" name="grant_scope" value="` + scopeFull + `"` + fullChecked + `><span><span class="opt-t">` + esc(cat.T("scope_full_title")) + `<code>` + scopeFull + `</code></span><span class="opt-d">` + esc(cat.T("scope_full_desc")) + `</span></span></label>`)
			b.WriteString(`<label class="opt"><input type="radio" name="grant_scope" value="` + scopeRead + `"` + readChecked + `><span><span class="opt-t">` + esc(cat.T("scope_read_title")) + `<code>` + scopeRead + `</code></span><span class="opt-d">` + esc(cat.T("scope_read_desc")) + `</span></span></label>`)
			b.WriteString(`</fieldset>` + "\n")
		}
		b.WriteString(pairingField(cat, d.Error, d.Error != ""))
		// Rarely needed, so folded away: remembering this browser for script approvals.
		b.WriteString(`<details class="more"><summary>` + esc(cat.T("more_options")) + `</summary><label class="remember"><input type="checkbox" name="remember_owner" value="1" aria-describedby="remember-hint"><span>` + esc(cat.T("remember_owner_label")) + `</span></label>
<p id="remember-hint" class="hint">` + esc(cat.T("remember_owner_hint")) + `</p></details>
<button type="submit">` + esc(cat.T("btn_approve")) + `</button>`)
		if d.UserCode == "" {
			// One tap on the phone instead of the code (phone_approval.go). It
			// comes after the main button, which Enter in the code field presses.
			b.WriteString(`<button class="secondary" name="ask_phone" value="1" formnovalidate aria-describedby="phone-hint">` + esc(cat.T("btn_phone_approve")) + `</button>
<p id="phone-hint" class="hint">` + esc(cat.T("phone_approve_hint")) + `</p>
`)
		}
		if d.UserCode != "" {
			b.WriteString(`<button class="secondary" name="deny" value="1" formnovalidate>` + esc(cat.T("btn_decline")) + `</button>`)
		}
		b.WriteString("</form>")
	}
	writeConsentPage(w, status, cat, b.String(), d.UserCode != "")
}

// The same input serves OAuth, Device Flow and owner sign-in. Keep errors
// beside the focused field and never echo a submitted value.
func pairingField(cat *catalog, message string, focus bool) string {
	alert, description, autofocus := "", "pairing-hint", ""
	if message != "" {
		alert = `<div class="err" role="alert" id="pairing-error">` + esc(message) + "</div>\n"
		description = "pairing-error pairing-hint"
	}
	if focus {
		autofocus = " autofocus"
	}
	return alert + `<label for="pairing_code">` + esc(cat.T("label_pairing_code")) + `</label>
<input type="text" id="pairing_code" aria-describedby="` + description + `" name="pairing_code" inputmode="numeric" pattern="[0-9 ]*" maxlength="7" autocomplete="one-time-code" placeholder="••• •••" required` + autofocus + `>
<p class="hint" id="pairing-hint">` + esc(cat.T("pairing_code_hint")) + `</p>
`
}

const consentCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; form-action 'self' https: http://127.0.0.1:* http://localhost:* http://[::1]:* cursor: vscode: vscode-insiders: claude:; frame-ancestors 'none'; base-uri 'none'"

func writeConsentPage(w http.ResponseWriter, status int, cat *catalog, page string, device bool) {
	if cat == nil {
		cat = defaultCatalog
	}
	footKey := "footer_pkce"
	if device {
		footKey = "footer_device"
	}
	tail := "\n<div class=\"foot\">" + esc(cat.T(footKey)) + "</div>\n</main></body></html>"

	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Language")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	// OAuth POST redirects to an approved external callback. Restrict the
	// submission to this origin and its validated callback, not arbitrary URLs.
	h.Set("Content-Security-Policy", consentCSP)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, page+tail)
}

// formatWait rounds a lockout up to whole seconds, or whole minutes from one
// minute on, so the page never tells the user to come back too early.
func formatWait(d time.Duration) string {
	return formatWaitWith(defaultCatalog, d)
}

func formatWaitWith(cat *catalog, d time.Duration) string {
	if cat == nil {
		cat = defaultCatalog
	}
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	if secs < 60 {
		if secs == 1 {
			return cat.T("wait_second_one")
		}
		return cat.Tf("wait_second_other", secs)
	}
	mins := (secs + 59) / 60
	if mins == 1 {
		return cat.T("wait_minute_one")
	}
	return cat.Tf("wait_minute_other", mins)
}

// isDroidPodClientID reports whether id has the exact shape produced by
// handleRegister ("client_" followed by 16 unpadded base64url characters).
func isDroidPodClientID(id string) bool {
	const prefix = "client_"
	if len(id) != len(prefix)+16 || !strings.HasPrefix(id, prefix) {
		return false
	}
	for i := len(prefix); i < len(id); i++ {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// describeClientIDForLog classifies an unrecognized client_id for diagnostics
// without echoing any caller-chosen text into the log.
func describeClientIDForLog(id string) string {
	if id == "" {
		return "client_id=missing"
	}
	if isDroidPodClientID(id) {
		return fmt.Sprintf("format=droidpod, hash=%s", tokenHash(id)[len(hashPrefix):len(hashPrefix)+8])
	}
	lower := strings.ToLower(id)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return fmt.Sprintf("format=url, len=%d", len(id))
	}
	return fmt.Sprintf("format=other, len=%d", len(id))
}

func (a *App) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	cat := catalogForRequest(r)
	// Request parameters come from the query on GET and from the form the
	// consent page posts back, so one reader covers both.
	if a.isPaused() {
		// The kill switch also closes the door to new clients, before any
		// request parameter is looked at.
		renderConsent(w, http.StatusServiceUnavailable, cat, consentData{Fatal: true, Error: cat.T("err_paused")})
		return
	}
	if r.Method == http.MethodPost {
		// The consent form is a handful of short fields.
		raw, err := readBody(w, r, maxAuthorizeBody, a.bodyTimeout)
		if err != nil {
			renderConsent(w, bodyErrorStatus(err), cat, consentData{Fatal: true,
				Error: cat.T("err_body_unreadable")})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
	}
	if err := r.ParseForm(); err != nil || len(r.Form["scope"]) > 1 || len(r.PostForm["grant_scope"]) > 1 {
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_body_unreadable")})
		return
	}
	d := consentData{
		ClientID:            r.Form.Get("client_id"),
		RedirectURI:         r.Form.Get("redirect_uri"),
		State:               r.Form.Get("state"),
		CodeChallenge:       r.Form.Get("code_challenge"),
		CodeChallengeMethod: r.Form.Get("code_challenge_method"),
		Scope:               r.Form.Get("scope"),
	}
	// What is shown, approved and stored is the scope DroidPod enforces, not
	// the raw request.
	d.Scope = normalizeScope(d.Scope)

	// The client and its redirect target are checked before anything else:
	// until they are known-good, errors must not be sent to redirect_uri.
	gen := a.authGen.Load()
	a.mu.Lock()
	client, known := a.state.Clients[d.ClientID]
	registeredCount := len(a.state.Clients)
	readOnly := a.stateReadOnly
	a.mu.Unlock()
	if !known {
		log.Printf("[OAuth] Rejected authorization: unknown client (%s, registered=%d, state_read_only=%v)",
			describeClientIDForLog(d.ClientID), registeredCount, readOnly)
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true,
			Error: cat.T("err_client_unregistered")})
		return
	}
	if !redirectAllowed(client, d.RedirectURI) {
		log.Printf("[OAuth] Rejected authorization: redirect_uri not registered (client=%s, registered_redirects=%d, redirect_present=%v)",
			d.ClientID, len(client.RedirectURIs), d.RedirectURI != "")
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true,
			Error: cat.T("err_redirect_not_registered")})
		return
	}
	d.ClientName = client.ClientName
	if d.ClientName == "" {
		d.ClientName = d.ClientID
	}

	// PKCE with S256 is required, on the page request and again on the form
	// post. A missing method is not read as S256: RFC 7636 defines the default
	// as "plain", which is exactly what must not get through.
	if msg := pkceProblem(cat, d.CodeChallenge, d.CodeChallengeMethod); msg != "" {
		log.Printf("[OAuth] Rejected authorization without PKCE S256 (client=%s)", d.ClientID)
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: msg})
		return
	}

	if r.Method == http.MethodGet {
		// The owner's signed policy may approve this request by itself. What
		// it does not approve is left for the pairing code, as before.
		if granted, ok := a.ownerDecision(client, d.RedirectURI, d.Scope); ok {
			if a.approveByPolicy(w, r, gen, d, client, granted) {
				return
			}
		} else if a.ownerPolicyActive() {
			a.recordEvent(activityApprovalHeld, d.ClientID, client.ClientName, "", "")
		}
		// Protect an open browser form even if the registration is older.
		a.mu.Lock()
		if current, ok := a.state.Clients[d.ClientID]; ok {
			current.consentUntil = a.now().Add(deviceTTL)
			a.state.Clients[d.ClientID] = current
		}
		a.mu.Unlock()
		renderConsent(w, http.StatusOK, cat, d)
		return
	}

	granted, ok := resolveGrantedScope(d.Scope, r.PostForm.Get("grant_scope"))
	if !ok {
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_body_unreadable")})
		return
	}
	d.ReadOnly = scopeAllowsControl(d.Scope) && granted == scopeRead

	if r.PostForm.Get("ask_phone") == "1" {
		// One tap on the phone instead of the 6-digit code (phone_approval.go).
		a.startPhoneApproval(w, cat, gen, d, granted)
		return
	}
	if !a.approvePairing(w, cat, d, r.PostForm.Get("pairing_code")) {
		return
	}
	u, err := url.Parse(d.RedirectURI)
	if err != nil {
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_redirect_invalid")})
		return
	}
	code := randomB64(24)
	if !a.unlessRevoked(gen, func() {
		// Only when the owner asked for it does this browser stay signed in
		// as the owner (/approve). The box is unticked by default: a browser
		// on the phone itself must never hold the cookie, since an agent
		// driving the phone could then approve its own requests.
		if r.PostForm.Get("remember_owner") == "1" {
			a.issueOwnerSession(w, r, "oauth")
		}
		a.mu.Lock()
		a.authCodes[code] = AuthCodeRecord{
			ClientID:      d.ClientID,
			RedirectURI:   d.RedirectURI,
			CodeChallenge: d.CodeChallenge,
			Scope:         granted,
			ExpiresAt:     a.now().Add(authCodeTTL).UnixMilli(),
		}
		a.mu.Unlock()
		a.recordPaired(d.ClientID, client.ClientName, granted)
	}) {
		log.Printf("[OAuth] Rejected authorization: access was revoked meanwhile (client=%s)", d.ClientID)
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_client_unregistered")})
		return
	}
	q := u.Query()
	q.Set("code", code)
	if d.State != "" {
		q.Set("state", d.State)
	}
	u.RawQuery = q.Encode()
	log.Printf("[OAuth] Approved client=%s", d.ClientID)
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// approveByPolicy hands out an authorization code for a request the owner's
// policy approved. It reports false when access was revoked meanwhile or the
// redirect cannot be built, and the caller then shows the consent page.
func (a *App) approveByPolicy(w http.ResponseWriter, r *http.Request, gen uint64, d consentData, client OAuthClient, granted string) bool {
	u, err := url.Parse(d.RedirectURI)
	if err != nil {
		return false
	}
	code := randomB64(24)
	if !a.unlessRevoked(gen, func() {
		a.mu.Lock()
		a.authCodes[code] = AuthCodeRecord{
			ClientID:      d.ClientID,
			RedirectURI:   d.RedirectURI,
			CodeChallenge: d.CodeChallenge,
			Scope:         granted,
			ExpiresAt:     a.now().Add(authCodeTTL).UnixMilli(),
			ByPolicy:      true,
		}
		a.mu.Unlock()
		a.recordAutoApproved(d.ClientID, client.ClientName, granted)
	}) {
		return false
	}
	q := u.Query()
	q.Set("code", code)
	if d.State != "" {
		q.Set("state", d.State)
	}
	u.RawQuery = q.Encode()
	log.Printf("[OAuth] Approved client=%s by owner policy", d.ClientID)
	http.Redirect(w, r, u.String(), http.StatusFound)
	return true
}

func pairingLockMessage(w http.ResponseWriter, cat *catalog, wait time.Duration) string {
	if wait <= 0 {
		return cat.T("err_pairing_reset")
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
	return cat.Tf("err_pairing_locked", formatWaitWith(cat, wait))
}

func (a *App) approvePairing(w http.ResponseWriter, cat *catalog, d consentData, input string) bool {
	switch res, wait := a.checkPairingCode(input); res {
	case pairingOK:
		return true
	case pairingLocked:
		d.Error = pairingLockMessage(w, cat, wait)
		renderConsent(w, http.StatusTooManyRequests, cat, d)
		return false
	case pairingUnavailable:
		log.Printf("[OAuth] Pairing code unavailable (client=%s)", d.ClientID)
		d.Error = cat.T("err_pairing_unavailable")
		renderConsent(w, http.StatusServiceUnavailable, cat, d)
		return false
	default:
		log.Printf("[OAuth] Pairing code mismatch (client=%s)", d.ClientID)
		d.Error = cat.T("err_pairing_mismatch")
		renderConsent(w, http.StatusUnauthorized, cat, d)
		return false
	}
}
