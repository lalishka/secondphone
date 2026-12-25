package main

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strings"
)

// What phone_file answers. A phone gives facts: numbers, a state, an address.
// The command and the advice are made of them by the phone the AI is connected
// to. A hub does that too for the phones behind it, after it has looked at each
// fact, so no phone can put words of its own into what an AI is told to run.

var (
	fileID     = regexp.MustCompile(`^f[0-9a-f]{16}$`)
	fileSecret = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	fileCode   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)
	safeExt    = regexp.MustCompile(`^\.[a-z0-9]{1,8}$`)

	fileStates = []string{filePicking, fileReady, fileWaiting, fileMoving, fileInterrupted, fileSaving, fileArrived,
		fileSaved, fileTaken, fileFailed, fileCancelled}
	fileFolders = []string{"Pictures/SecondPhone", "Movies/SecondPhone", "Download/SecondPhone"}
)

// facts is what this phone knows of t. "way" is there while a computer may
// come: its address, the phone's door on the Wi-Fi if there is one, and
// relay_off, why the relay may not be used.
func (f *fileStore) facts(t *transfer) map[string]any {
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
	if t.over {
		if t.code != "" {
			out["error_code"], out["error"] = t.code, t.msg
		}
		return out
	}
	if !t.out {
		out["received"] = t.done
	}
	if t.metered {
		out["metered"] = true
	}
	switch t.state {
	case fileReady, fileWaiting, fileInterrupted, fileMoving:
		way := map[string]any{"address": t.base + filePrefix + t.secret, "out": t.out}
		if port != "" {
			way["wifi"] = ip + ":" + port
		}
		if t.wifiOnly != "" {
			way["relay_off"] = t.wifiOnly
		}
		out["way"] = way
		out["expires_in_s"] = int(min(t.deadline.Sub(f.app.now()), t.lifeEnd.Sub(f.app.now())).Seconds())
	}
	return out
}

// describe answers for one transfer: a hub gets the facts, an AI the command.
func (f *fileStore) describe(t *transfer, caller rpcCaller) map[string]any {
	facts := f.facts(t)
	if caller.viaHub() {
		return facts
	}
	return fileAnswer(facts)
}

// fileAnswer turns the facts of one transfer into what the AI reads.
func fileAnswer(facts map[string]any) map[string]any {
	way, _ := facts["way"].(map[string]any)
	delete(facts, "way")
	if code := optString(facts, "error_code"); code != "" {
		addHint(facts, code)
	}
	if facts["state"] == fileArrived {
		facts["next"] = fileSaveNext
	}
	if way == nil {
		delete(facts, "metered")
		return facts
	}
	size, _ := fileSize(facts["size"])
	out := way["out"] == true
	if out {
		meteredNote(facts, facts["metered"] == true, size)
	}
	wifi, off := optString(way, "wifi"), optString(way, "relay_off")
	if wifi == "" && off != "" {
		facts["next"] = "The phone has left the Wi-Fi, and this file may not pass the relay. Call status again when it is back."
		return facts
	}
	done, _ := fileSize(facts["received"])
	what := "-T 'YOUR_FILE'"
	if out {
		what = `-C - -o "phone-` + optString(facts, "id") + fileExt(optString(facts, "name")) + `"`
	} else if done > 0 {
		what = fmt.Sprintf("-C %d %s", done, what)
	}
	one, parts := fileCommand(optString(way, "address"), wifi, off, what)
	facts["command"] = one
	if parts != nil {
		facts["commands"] = parts
	}
	wifiOnlyNote(facts, off)
	return facts
}

// fileExt is all that a command takes of the file's name from the phone: a
// name can hold what a shell would run.
func fileExt(name string) string {
	if ext := strings.ToLower(path.Ext(name)); safeExt.MatchString(ext) {
		return ext
	}
	return ""
}

// fileCommand is what the AI runs on its computer: the Wi-Fi first, when the
// phone has a door there, and the relay when that does not answer. It returns
// both parts too, for a shell without ||. -g: brackets in a path are a name.
func fileCommand(address, wifi, relayOff, what string) (string, []string) {
	relay := "curl -g -fsS " + what + ` "` + address + `"`
	ip, port, ok := strings.Cut(wifi, ":")
	if !ok {
		return relay, nil
	}
	host := hostOnly(address)
	secret := address[strings.LastIndex(address, "/")+1:]
	direct := fmt.Sprintf(`curl -g -fsS --connect-timeout 3 --resolve %s:%s:%s %s "https://%s:%s%s%s"`,
		host, port, ip, what, host, port, filePrefix, secret)
	if relayOff != "" {
		return direct, nil
	}
	return direct + " || " + relay, []string{direct, relay}
}

// sentAnswer is the answer to send, of the facts of each file.
func sentAnswer(files []map[string]any) map[string]any {
	out := map[string]any{"outcome": outcomeSent, "next": "Run each command within 10 minutes with your file's path in place of YOUR_FILE. Keep the single quotes around it; in sh, bash and zsh write a ' inside the path as '\\''. The answer says where the file is. If a command fails, the file may still have arrived: call status before you send again."}
	var list []map[string]any
	var total int64
	metered := false
	for _, facts := range files {
		size, _ := fileSize(facts["size"])
		total += size
		metered = metered || facts["metered"] == true
		if way, _ := facts["way"].(map[string]any); way != nil {
			wifiOnlyNote(out, optString(way, "relay_off"))
		}
		one := fileAnswer(facts)
		short := map[string]any{}
		for _, k := range []string{"id", "name", "command", "commands", "next"} {
			if one[k] != nil {
				short[k] = one[k]
			}
		}
		list = append(list, short)
	}
	out["files"] = list
	meteredNote(out, metered, total)
	return out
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

// remoteFileAnswer makes the answer for a phone behind this hub. Only facts of
// the right shape go into it; anything else refuses the whole answer.
func remoteFileAnswer(answer, args map[string]any, r hubRemote) (map[string]any, *phoneError) {
	bad := &phoneError{outcomeUnknown, "device_error", r.Name + " gave no usable answer about the file."}
	if answer["error"] != nil {
		return answer, nil
	}
	result, _ := answer["result"].(map[string]any)
	blocks, _ := result["content"].([]map[string]any)
	if len(blocks) == 0 {
		return nil, bad
	}
	// The facts come first; after them may come what is on the screen.
	dec := json.NewDecoder(strings.NewReader(optString(blocks[0], "text")))
	var said map[string]any
	if dec.Decode(&said) != nil || said == nil {
		return nil, bad
	}
	screen := strings.TrimSpace(optString(blocks[0], "text")[dec.InputOffset():])
	action := optString(args, "action")
	failed, _ := result["isError"].(bool)

	var out map[string]any
	switch {
	case failed:
		// Refused before there was a transfer: told as for every other tool.
		if !fileCode.MatchString(optString(said, "error_code")) {
			return nil, bad
		}
		out = keep(said, "outcome", "error_code", "error", "busy_by", "in_flight", "retry_after_ms")
		addHint(out, optString(out, "error_code"))
	case action == "send":
		asked, _ := args["files"].([]any)
		list, _ := said["files"].([]any)
		if len(list) == 0 || len(list) != len(asked) {
			return nil, bad
		}
		var files []map[string]any
		for _, raw := range list {
			one, _ := raw.(map[string]any)
			facts := checkFacts(one, r.Host)
			if facts == nil {
				return nil, bad
			}
			if way, _ := facts["way"].(map[string]any); way != nil && way["out"] == true {
				return nil, bad // asked to take a file, it offers one
			}
			files = append(files, facts)
		}
		out = sentAnswer(files)
	case said["state"] == nil && (action == "get" || action == "save"):
		if !fileID.MatchString(optString(said, "id")) || action == "save" && said["id"] != args["id"] {
			return nil, bad
		}
		out = map[string]any{"outcome": outcomeSent, "id": said["id"], "next": filePickNext}
		if action == "save" {
			out["next"] = fileTapSaveNext
		}
	default:
		facts := checkFacts(said, r.Host)
		if facts == nil || facts["id"] != args["id"] {
			return nil, bad
		}
		out = fileAnswer(facts)
		screen = ""
	}
	text := marshalResult(out)
	if screen != "" {
		text += "\n" + screen
	}
	return textResult(nil, text, failed), nil
}

func keep(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if m[k] != nil {
			out[k] = m[k]
		}
	}
	return out
}

// checkFacts copies the facts another phone gave, or returns nil when one has
// not the shape it must have. host is where the hub reaches that phone.
func checkFacts(m map[string]any, host string) map[string]any {
	out := keep(m, "id", "state")
	if !fileID.MatchString(optString(m, "id")) || !slices.Contains(fileStates, optString(m, "state")) {
		return nil
	}
	if m["name"] != nil {
		name, ok := m["name"].(string)
		if !ok {
			return nil
		}
		out["name"] = cleanFileName(name)
	}
	for key, most := range map[string]int64{"size": fileMaxSize, "received": fileMaxSize, "expires_in_s": 3600} {
		if m[key] == nil {
			continue
		}
		n, ok := fileSize(m[key])
		if !ok || n < 0 || n > most {
			return nil
		}
		out[key] = n
	}
	size, _ := out["size"].(int64)
	if done, _ := out["received"].(int64); done > size {
		return nil
	}
	for key, fits := range map[string]func(string) bool{
		"sha256":     fileSHA.MatchString,
		"folder":     func(s string) bool { return slices.Contains(fileFolders, s) },
		"error_code": fileCode.MatchString,
	} {
		if m[key] == nil {
			continue
		}
		if !fits(optString(m, key)) {
			return nil
		}
		out[key] = m[key]
	}
	if out["error_code"] != nil {
		out["error"] = "The transfer ended on that phone."
	}
	if m["metered"] == true {
		out["metered"] = true
	}
	if m["way"] == nil {
		return out
	}
	way, _ := m["way"].(map[string]any)
	secret, ok := strings.CutPrefix(optString(way, "address"), "https://"+host+filePrefix)
	if !ok || !fileSecret.MatchString(secret) {
		return nil
	}
	clean := map[string]any{"address": way["address"], "out": way["out"] == true}
	if way["wifi"] != nil {
		at, err := netip.ParseAddrPort(optString(way, "wifi"))
		if err != nil || !at.Addr().Is4() || !at.Addr().IsPrivate() || at.Port() == 0 || at.String() != way["wifi"] {
			return nil
		}
		clean["wifi"] = way["wifi"]
	}
	if way["relay_off"] != nil {
		if !fileCode.MatchString(optString(way, "relay_off")) {
			return nil
		}
		clean["relay_off"] = way["relay_off"]
	}
	out["way"] = clean
	return out
}
