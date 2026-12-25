package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// phone_file: the MCP side of files.go.

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

const fileSaveNext = "This Android version asks where to save. Call phone_file save with this id, then tap Save on the phone's screen."

func init() {
	for code, hint := range map[string]string{
		"file_too_big":       "One file is at most " + strconv.FormatInt(fileMaxSize>>20, 10) + " MB. Make it smaller or split it.",
		"storage_full":       "The phone keeps some storage free, and a file needs twice its size while it is saved. Ask the user to make room.",
		"transfer_day_full":  "Files through the relay have a daily amount; everything else on the phone works on. Try again tomorrow, or with the computer on the same Wi-Fi as the phone.",
		"transfers_off":      "The relay takes no new files for now; everything else on the phone works on. Files still go with the computer on the same Wi-Fi as the phone. Otherwise try again next month.",
		"too_many_transfers": "Finish or cancel the open ones first. Two files move at once; run the commands one after another.",
		"transfer_not_found": "Use the id from this connection's own phone_file call. Ended transfers are forgotten after an hour.",
		"transfer_expired":   "Call phone_file again for a new address, and run its command at once.",
		"transfer_ended":     "Call phone_file again if the user still wants the file.",
		"sha256_mismatch":    "Nothing was saved. Compute size and sha256 from the very file you send, then call send again.",
		"save_failed":        "Check the phone's Files app for the file before you send it again.",
		"picked_by_owner":    "Only a file that you choose yourself leaves the phone: call get again and tap the row with the file's name with phone_click, not a preview or a button. What the user taps stays.",
		"pick_cancelled":     "The picker was closed, or you no longer had the screen: it stays open only while you use the phone. Call get again if the user still wants the file.",
		"notice_needed":      "The user must see when a file leaves. Ask them to turn on SecondPhone's notifications in Android settings.",
		"pick_not_allowed":   "That file belongs to an app the user protects. Do not look for another way.",
	} {
		errorHints[code] = hint
		activityCodes[code] = true
	}
}

var fileArgs = map[string][]string{"send": {"files"}, "get": nil, "status": {"id"}, "cancel": {"id"}, "save": {"id"}}

var fileActions = []string{"send", "get", "status", "cancel", "save"}

var fileTool = map[string]any{
	"name": "phone_file",
	"description": "Move files between your computer and the phone without a cable: photos, videos, PDFs, any file. It needs a computer where you can run a command (curl). " +
		"send: give name, size in bytes and sha256 of each file; run the command it returns for each, with your file's path. The file then is in the phone's gallery (Pictures or Movies, folder SecondPhone) or in Download/SecondPhone. " +
		"get: opens the phone's file picker; tap one file's row there with phone_click at once, then call status until it is ready and run its command. The user gets a notice. Take only what the user asked for. " +
		"status: how a transfer is going and, after a cut, the command to go on. cancel ends one. save: only when status says arrived (Android 9). " +
		"In old Windows PowerShell run commands one by one, the second only if the first fails, and write curl.exe. An address works once, for that file only: never show or store it.",
	"inputSchema": func() map[string]any {
		s := schema([]string{"action"}, map[string]any{
			"action": enumProp("", fileActions...),
			"files": map[string]any{"type": "array", "minItems": 1, "maxItems": fileMaxCall, "description": "For send.",
				"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"name", "size", "sha256"},
					"properties": map[string]any{
						"name":   prop("string", "File name with its extension."),
						"size":   prop("integer", "Bytes."),
						"sha256": prop("string", "64 hex digits.")}}},
			"id": prop("string", "For status, cancel and save."),
		})
		s["additionalProperties"] = false
		return s
	}(),
	"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": false, "openWorldHint": true},
}

var fileSHA = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func fileSize(v any) (int64, bool) {
	if x, ok := v.(float64); ok && x == math.Trunc(x) && math.Abs(x) < 1<<53 {
		return int64(x), true
	}
	return asInt64(v)
}

func checkFileArgs(args map[string]any) string {
	action, ok, msg := checkEnum(args, "action", fileActions...)
	if msg != "" {
		return msg
	}
	if !ok {
		return "action must be one of: " + strings.Join(fileActions, ", ") + "."
	}
	for _, k := range []string{"files", "id"} {
		wanted := slices.Contains(fileArgs[action], k)
		if !wanted && nonNil(args, k) {
			return k + " is not used with action \"" + action + "\"."
		}
		if wanted && !nonNil(args, k) {
			return k + " is required for action \"" + action + "\"."
		}
	}
	if _, _, msg := checkString(args, "id"); msg != "" || action != "send" {
		return msg
	}
	files, ok := args["files"].([]any)
	if !ok || len(files) == 0 || len(files) > fileMaxCall {
		return fmt.Sprintf("files must list 1 to %d files.", fileMaxCall)
	}
	for i, raw := range files {
		one, ok := raw.(map[string]any)
		if !ok {
			return fmt.Sprintf("files[%d] must be an object.", i)
		}
		if msg := rejectUnknownKeys("files", one, keySet("name", "size", "sha256"), nil); msg != "" {
			return msg
		}
		name, _ := one["name"].(string)
		size, isSize := fileSize(one["size"])
		sum, _ := one["sha256"].(string)
		switch {
		case strings.TrimSpace(name) == "":
			return fmt.Sprintf("files[%d].name is required.", i)
		case !isSize || size <= 0:
			return fmt.Sprintf("files[%d].size must be the size in bytes, above 0.", i)
		case !fileSHA.MatchString(sum):
			return fmt.Sprintf("files[%d].sha256 must be 64 hex digits.", i)
		}
	}
	return ""
}

// cleanFileName is the last part of a name, fit to be a file on Android.
func cleanFileName(s string) string {
	s = path.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if !unicode.IsGraphic(r) || r == unicode.ReplacementChar || strings.ContainsRune(`"*:<>?|/`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimLeft(strings.TrimSpace(s), ".")
	ext := path.Ext(s)
	if len(ext) > 16 {
		ext = ""
	}
	stem := strings.TrimSuffix(s, ext)
	for len(stem) > 180 {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	if stem == "" {
		stem = "file"
	}
	return stem + ext
}

// fileKinds are the types that go to the gallery, when the content is of the
// very format the name says. Everything else goes to Download, where nothing
// opens by itself.
var fileKinds = map[string]struct{ kind, mime, format string }{
	".jpg": {"image", "image/jpeg", "jpeg"}, ".jpeg": {"image", "image/jpeg", "jpeg"}, ".png": {"image", "image/png", "png"},
	".gif": {"image", "image/gif", "gif"}, ".webp": {"image", "image/webp", "webp"},
	".heic": {"image", "image/heic", "heif"}, ".heif": {"image", "image/heif", "heif"}, ".avif": {"image", "image/avif", "avif"},
	// The four names of one container: cameras and tools mix them.
	".mp4": {"video", "video/mp4", "mp4"}, ".m4v": {"video", "video/mp4", "mp4"},
	".mov": {"video", "video/quicktime", "mp4"}, ".3gp": {"video", "video/3gpp", "mp4"},
	".webm": {"video", "video/webm", "webm"}, ".mkv": {"video", "video/x-matroska", "matroska"},
}

func fileKind(at, name string) (kind, mime string) {
	want, known := fileKinds[strings.ToLower(path.Ext(name))]
	if !known {
		return "file", ""
	}
	file, err := os.Open(at)
	if err != nil {
		return "file", ""
	}
	defer file.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(file, head)
	if contentFormat(head[:n]) != want.format {
		return "file", "application/octet-stream"
	}
	return want.kind, want.mime
}

// videoBrands start the main brand of an ISO file that holds a video. The same
// container also holds sound (M4A) and more.
var videoBrands = []string{"iso", "mp4", "mmp4", "avc1", "hvc1", "av01", "dash", "M4V", "MSNV", "XAVC", "qt  ", "3g"}

func contentFormat(b []byte) string {
	starts := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch {
	case starts("\xff\xd8\xff"):
		return "jpeg"
	case starts("\x89PNG\r\n\x1a\n"):
		return "png"
	case starts("GIF87a"), starts("GIF89a"):
		return "gif"
	case len(b) >= 12 && starts("RIFF") && string(b[8:12]) == "WEBP":
		return "webp"
	case starts("\x1a\x45\xdf\xa3"): // EBML: the document type (0x4282) says which
		_, doc, _ := bytes.Cut(b, []byte("\x42\x82"))
		if len(doc) > 1 {
			for _, format := range []string{"webm", "matroska"} {
				if bytes.HasPrefix(doc[1:], []byte(format)) {
					return format
				}
			}
		}
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand, others := string(b[8:12]), b[12:min(len(b), max(12, int(b[3])))]
		switch brand {
		case "avif", "avis":
			return "avif"
		case "heic", "heix", "heim", "heis", "hevc", "hevx":
			return "heif"
		case "mif1", "msf1":
			if bytes.Contains(others, []byte("avif")) {
				return "avif"
			}
			return "heif"
		}
		for _, v := range videoBrands {
			if strings.HasPrefix(brand, v) {
				return "mp4"
			}
		}
	}
	return ""
}

func (a *App) handleFileTool(ctx context.Context, id any, args map[string]any, caller rpcCaller) map[string]any {
	refuse := func(code, msg string) map[string]any {
		return errorResult(id, true, &phoneError{outcomeNotSent, code, msg})
	}
	if a.pausedSince(ctx) {
		return refuse("paused", pausedMessage)
	}
	if pe := validateToolArgs("phone_file", args); pe != nil {
		return errorResult(id, true, pe)
	}
	action := optString(args, "action")
	switch action {
	case "send":
		return a.sendFiles(ctx, id, args["files"].([]any), caller)
	case "get":
		return a.getFile(ctx, id, caller)
	}
	t := a.files.find(optString(args, "id"), caller)
	if t == nil {
		return refuse("transfer_not_found", "There is no such transfer.")
	}
	switch action {
	case "cancel":
		a.files.end(t, fileCancelled, "", "")
	case "save":
		return a.saveOnScreen(ctx, id, t, caller)
	case "status":
		a.lookAtPick(ctx, t)
		a.lookAtNetwork(ctx, t)
	}
	return textResult(id, marshalResult(a.files.describe(t)), false)
}

// prepareFiles asks the app about the network and the notices.
func (a *App) prepareFiles(ctx context.Context, caller rpcCaller) (map[string]any, *phoneError) {
	out, pe := a.askFiles(ctx, "file_prepare", nil, caller)
	if pe != nil {
		return nil, pe
	}
	if hostOnly(a.fileBase(ctx)) == "" {
		return nil, &phoneError{outcomeNotSent, "relay_unavailable", "The phone has no address yet."}
	}
	return out, nil
}

// fileBase is the address the call came over: never what a client claims.
func (a *App) fileBase(ctx context.Context) string {
	if base := servedBase(ctx); base != "" {
		return base
	}
	return a.publicBase
}

// openFiles adds the transfers, and takes them back when the access they came
// with ended before they were in.
func (a *App) openFiles(ctx context.Context, id any, ts []*transfer, caller rpcCaller) map[string]any {
	if pe := a.files.add(ts); pe != nil {
		if pe.Code == "updating" {
			return textResult(id, marshalResult(map[string]any{"outcome": pe.Outcome, "error_code": pe.Code,
				"error":          pe.Msg,
				"retry_after_ms": (5 * time.Minute).Milliseconds()}), true)
		}
		return errorResult(id, true, pe)
	}
	var no map[string]any
	switch {
	case a.pausedSince(ctx):
		no = errorResult(id, true, &phoneError{outcomeNotSent, "paused", pausedMessage})
	case a.callerRevoked(caller) || ctx.Err() != nil:
		no = errorResult(id, true, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()})
	default:
		return nil
	}
	for _, t := range ts {
		a.files.end(t, fileCancelled, "", "")
	}
	return no
}

func (a *App) sendFiles(ctx context.Context, id any, files []any, caller rpcCaller) map[string]any {
	refuse := func(code, msg string) map[string]any {
		return errorResult(id, true, &phoneError{outcomeNotSent, code, msg})
	}
	var ts []*transfer
	var total int64
	for _, raw := range files {
		one := raw.(map[string]any)
		size, _ := fileSize(one["size"])
		if size > fileMaxSize {
			return refuse("file_too_big", "The file is too big.")
		}
		total += size
		ts = append(ts, &transfer{owner: caller.ClientID, run: caller.runID(), caller: caller, state: fileWaiting,
			name: cleanFileName(one["name"].(string)), size: size, sha: strings.ToLower(one["sha256"].(string))})
	}
	ready, pe := a.prepareFiles(ctx, caller)
	if pe != nil {
		return errorResult(id, true, pe)
	}
	sdk, _ := fileSize(ready["sdk"])
	ip := optString(ready, "wifi_ip")
	wifiOnly, no := a.relayRefuses(ctx, id, ip, total)
	if no != nil {
		return no
	}
	for _, t := range ts {
		t.base, t.sdk, t.wifiIP, t.metered, t.wifiOnly = a.fileBase(ctx), int(sdk), ip, ready["metered"] == true, wifiOnly
	}
	if no := a.openFiles(ctx, id, ts, caller); no != nil {
		return no
	}
	out := map[string]any{"outcome": outcomeSent, "next": "Run each command with your file's path in place of YOUR_FILE, within 10 minutes. Its answer says where the file is; if it fails, call status."}
	var list []map[string]any
	for _, t := range ts {
		d := a.files.describe(t)
		one := map[string]any{"id": t.id, "name": t.name, "command": d["command"]}
		if d["commands"] != nil {
			one["commands"] = d["commands"]
		}
		list = append(list, one)
	}
	out["files"] = list
	wifiOnlyNote(out, wifiOnly)
	meteredNote(out, ready["metered"] == true, total)
	return textResult(id, marshalResult(out), false)
}

// relayRefuses says why files may not pass the relay now, or "". Without a
// door on the Wi-Fi either there is no way at all, which it answers.
func (a *App) relayRefuses(ctx context.Context, id any, ip string, total int64) (string, map[string]any) {
	pe := &phoneError{Outcome: outcomeNotSent}
	switch {
	case a.files.usedToday()+total > fileMaxDay:
		pe.Code, pe.Msg = "transfer_day_full", "Today's amount for files through the relay is used up."
	case !a.files.relayTakesFiles(ctx):
		pe.Code, pe.Msg = "transfers_off", "The relay takes no new files for now."
	default:
		return "", nil
	}
	if a.files.openDoor(ip) == "" {
		return "", errorResult(id, true, pe)
	}
	return pe.Code, nil
}

func wifiOnlyNote(out map[string]any, code string) {
	if code != "" {
		out["note"] = "Files do not go through the relay now (" + code + "). This works only from a computer on the same Wi-Fi as the phone."
	}
}

func meteredNote(out map[string]any, metered bool, size int64) {
	if metered {
		out["metered"] = true
		out["metered_note"] = fmt.Sprintf("The phone is on a network that may charge for data; this uses about %d MB of it. Ask the user first if that is much.", max(size>>20, 1))
	}
}

func (a *App) getFile(ctx context.Context, id any, caller rpcCaller) map[string]any {
	ready, pe := a.prepareFiles(ctx, caller)
	if pe != nil {
		return errorResult(id, true, pe)
	}
	if ready["notices"] == false {
		return errorResult(id, true, &phoneError{outcomeNotSent, "notice_needed", "SecondPhone cannot show notices on this phone, so no file leaves it."})
	}
	ip := optString(ready, "wifi_ip")
	wifiOnly, no := a.relayRefuses(ctx, id, ip, 1)
	if no != nil {
		return no
	}
	t := &transfer{owner: caller.ClientID, run: caller.runID(), caller: caller, out: true, state: filePicking,
		base: a.fileBase(ctx), wifiIP: ip, metered: ready["metered"] == true, wifiOnly: wifiOnly}
	if no := a.openFiles(ctx, id, []*transfer{t}, caller); no != nil {
		return no
	}
	res := a.fileScreen(ctx, id, "file_pick", map[string]any{"file": t.id, "max": t.max}, t, caller,
		"Tap the row with the file's name on the phone's screen with phone_click, then call status with this id until it is ready. The picker closes when you stop using the screen.")
	if failed, _ := res["result"].(map[string]any)["isError"].(bool); failed {
		a.files.end(t, fileCancelled, "", "")
	}
	return res
}

// fileScreen opens one of the app's file windows, which takes the screen.
func (a *App) fileScreen(ctx context.Context, id any, action string, params map[string]any, t *transfer, caller rpcCaller, next string) map[string]any {
	release, ttl, conflict := a.lease.acquire(caller, "phone_file", screenControl)
	if conflict != nil {
		return leaseBusyResult(id, true, conflict)
	}
	defer release()
	a.files.mu.Lock()
	t.turn = a.lease.turnOf(caller.ClientID)
	a.files.mu.Unlock()
	res, err := a.callPhoneRPCWithMeta(ctx, action, params, caller, ttl.Milliseconds())
	if err != nil {
		return errorResult(id, true, err)
	}
	res = injectField(injectField(res, "id", t.id), "next", next)
	text, isError := renderToolResult(res)
	return textResult(id, text, isError)
}

func (a *App) saveOnScreen(ctx context.Context, id any, t *transfer, caller rpcCaller) map[string]any {
	if d := a.files.describe(t); d["state"] != fileArrived {
		return textResult(id, marshalResult(d), false)
	}
	_, mime := fileKind(a.files.path(t), t.name)
	return a.fileScreen(ctx, id, "file_save_as", map[string]any{"file": t.id, "name": t.name, "mime": mime}, t, caller,
		"Tap Save on the phone's screen with phone_click, then call status with this id.")
}

// lookAtNetwork has the command fit the network the phone is on by now.
func (a *App) lookAtNetwork(ctx context.Context, t *transfer) {
	now, pe := a.askFiles(ctx, "file_prepare", nil, t.caller)
	if pe != nil {
		return
	}
	a.files.mu.Lock()
	defer a.files.mu.Unlock()
	t.wifiIP, t.metered = optString(now, "wifi_ip"), now["metered"] == true
}

// lookAtPick asks the app how far the owner's file window is.
func (a *App) lookAtPick(ctx context.Context, t *transfer) {
	f := a.files
	f.mu.Lock()
	open := !t.over && (t.state == filePicking || t.state == fileArrived)
	f.mu.Unlock()
	if !open {
		return
	}
	out, pe := a.askFiles(ctx, "file_picked", map[string]any{"file": t.id}, t.caller)
	if pe != nil {
		return // the next status asks again
	}
	size, _ := fileSize(out["size"])
	f.mu.Lock()
	defer f.mu.Unlock()
	if t.over || t.state != filePicking && t.state != fileArrived {
		return
	}
	switch optString(out, "state") {
	case "refused":
		f.endLocked(t, fileFailed, optString(out, "error_code"), optString(out, "error"))
	case "cancelled":
		if t.out {
			f.endLocked(t, fileFailed, "pick_cancelled", "No file was chosen.")
		} // else the file is still here: save can be called again
	case "saved":
		t.name = cleanFileName(optString(out, "name"))
		f.endLocked(t, fileSaved, "", "")
	case "ready":
		st, err := os.Stat(f.path(t))
		if err != nil || st.Size() != size || size <= 0 || size > fileMaxSize {
			f.endLocked(t, fileFailed, "transfer_ended", "The file could not be read.")
			return
		}
		t.state, t.name, t.size, t.sha = fileReady, cleanFileName(optString(out, "name")), size, optString(out, "sha256")
		t.deadline = a.now().Add(f.limits.start)
	}
}

var safeExt = regexp.MustCompile(`^\.[a-z0-9]{1,8}$`)

// command is what the AI runs on its computer: the Wi-Fi first, when the phone
// has a door there, and the relay when that does not answer. Nothing of the
// file's name from the phone is in it: a name can hold what a shell would run.
// It returns both parts too, for a shell without ||.
func (f *fileStore) command(t *transfer, port string) (string, []string) {
	what := `-T "YOUR_FILE"`
	if t.out {
		ext := strings.ToLower(path.Ext(t.name))
		if !safeExt.MatchString(ext) {
			ext = ""
		}
		what = `-C - -o "phone-` + t.id + ext + `"`
	} else if t.done > 0 {
		what = fmt.Sprintf("-C %d %s", t.done, what)
	}
	relay := "curl -fsS " + what + ` "` + t.base + filePrefix + t.secret + `"`
	if port == "" {
		return relay, nil
	}
	host := hostOnly(t.base)
	wifi := fmt.Sprintf(`curl -fsS --connect-timeout 3 --resolve %s:%s:%s %s "https://%s:%s%s%s"`,
		host, port, t.wifiIP, what, host, port, filePrefix, t.secret)
	if t.wifiOnly != "" {
		return wifi, nil
	}
	return wifi + " || " + relay, []string{wifi, relay}
}

func (f *fileStore) describe(t *transfer) map[string]any {
	f.mu.Lock()
	ip := t.wifiIP
	open := !t.over && ip != "" && hostOnly(t.base) == f.host
	f.mu.Unlock()
	port := ""
	if open {
		port = f.openDoor(ip)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]any{"id": t.id, "state": t.state}
	if t.name != "" {
		out["name"], out["size"] = t.name, t.size
	}
	if t.out && t.sha != "" {
		out["sha256"] = t.sha
	}
	if t.folder != "" {
		out["folder"] = t.folder
	}
	if !t.out && !t.over {
		out["received"] = t.done
	}
	if t.over {
		if t.code != "" {
			out["error_code"], out["error"] = t.code, t.msg
			addHint(out, t.code)
		}
		return out
	}
	switch t.state {
	case fileArrived:
		out["next"] = fileSaveNext
	case fileReady, fileWaiting, fileInterrupted, fileMoving:
		if port == "" && t.wifiOnly != "" {
			out["next"] = "The phone has left the Wi-Fi, and this file may not pass the relay. Call status again when it is back."
			return out
		}
		one, parts := f.command(t, port)
		out["command"] = one
		if parts != nil {
			out["commands"] = parts
		}
		wifiOnlyNote(out, t.wifiOnly)
		out["expires_in_s"] = int(min(t.deadline.Sub(f.app.now()), t.lifeEnd.Sub(f.app.now())).Seconds())
		if t.out {
			meteredNote(out, t.metered, t.size)
		}
	}
	return out
}
