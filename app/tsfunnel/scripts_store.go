package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Saved scripts live in <stateDir>/scripts.json, next to the OAuth state and
// inside the app's private storage, which is never backed up. The file holds
// scripts, owner decisions and usage timestamps. Never store credentials
// or script arguments here.
const (
	maxSavedScripts       = 100
	maxScriptCodeBytes    = 32 << 10
	maxScriptDescRunes    = 500
	scriptsFileName       = "scripts.json"
	scriptStoreVersion    = 1
	maxScriptCreatorRunes = 64
)

var scriptNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// SavedScript is one reusable script.
type SavedScript struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Code        string `json:"code"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	LastRunAt   int64  `json:"last_run_at,omitempty"`
	RunCount    int64  `json:"run_count"`
	Approved    bool   `json:"approved"`
	Enabled     bool   `json:"enabled"`
	// KakaoOptIn and OwnerOff are read only from copies of recipes saved by
	// 0.4.5 and earlier, to carry the owner's switch (clearSavedRecipes).
	KakaoOptIn bool `json:"kakao_opt_in,omitempty"`
	OwnerOff   bool `json:"owner_off,omitempty"`
	// SavedBy is the client that saved this version. Through a hub it is the
	// hub's id and the AI's (rpcCaller.ClientID), so AIs behind one hub are
	// told apart; Revoke knows it by saverID. Empty for the owner's, and for those saved up to 0.4.10,
	// where it was not kept. Replaced is the version of someone else it was
	// saved over: it comes back when SavedBy is revoked. Neither leaves the
	// store (copyScript).
	SavedBy  string       `json:"saved_by,omitempty"`
	Replaced *SavedScript `json:"replaced,omitempty"`
}

// scriptSummary is a saved script without its code, for lists.
type scriptSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	LastRunAt   int64  `json:"last_run_at,omitempty"`
	RunCount    int64  `json:"run_count"`
	Approved    bool   `json:"approved"`
	Enabled     bool   `json:"enabled"`
	// CodeHash names the version: an owner who approves, switches or deletes
	// a script from a list sends it back, and the change applies only to
	// that version (errScriptChanged otherwise).
	CodeHash string `json:"code_hash"`
	// Recipe: a built-in recipe. The owner can only switch it on or off.
	Recipe bool `json:"recipe,omitempty"`
}

func (s *SavedScript) summary() scriptSummary {
	return scriptSummary{
		Name: s.Name, Description: s.Description, CreatedBy: s.CreatedBy,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, LastRunAt: s.LastRunAt,
		RunCount: s.RunCount, Approved: s.Approved, Enabled: s.Enabled,
		CodeHash: codeHash(s.Code),
	}
}

type scriptFile struct {
	Version int            `json:"version"`
	Scripts []*SavedScript `json:"scripts"`
	// Recipes: the owner's switch for each built-in recipe they have used it on.
	Recipes map[string]bool `json:"recipes,omitempty"`
}

// scriptStore keeps the saved scripts in memory and writes every change
// through to disk.
type scriptStore struct {
	mu       sync.Mutex
	path     string
	now      func() time.Time
	scripts  map[string]*SavedScript
	switches map[string]bool
	readOnly bool
	// dirty: scripts dropped by a revoke are still on disk.
	dirty bool
}

var (
	errScriptNotFound  = errors.New("no saved script has that name")
	errScriptStoreFull = fmt.Errorf("at most %d scripts can be saved; delete one first", maxSavedScripts)
	errScriptReadOnly  = errors.New("the script file is unreadable and was left untouched")
	// errScriptChanged refuses a change bound to a version of a script that
	// is no longer the one saved.
	errScriptChanged = errors.New("the saved script changed after it was shown; review it again")
)

func newScriptStore(path string, now func() time.Time) *scriptStore {
	st := &scriptStore{path: path, now: now, scripts: map[string]*SavedScript{}, switches: map[string]bool{}}
	st.load()
	return st
}

// load reads the file. One that is there but cannot be used is moved aside,
// like the state file, so nothing in it is lost and the store starts empty.
func (st *scriptStore) load() {
	st.mu.Lock()
	defer st.mu.Unlock()
	raw, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		if len(bytes.TrimSpace(raw)) == 0 {
			return
		}
		var f scriptFile
		if err = json.Unmarshal(raw, &f); err == nil {
			loaded, vErr := validScriptFile(f)
			if vErr == nil {
				st.scripts = loaded
				for name, on := range f.Recipes {
					if validateScriptName(name) == nil {
						st.switches[name] = on
					}
				}
				return
			}
			err = vErr
		}
	}
	aside := fmt.Sprintf("%s.unreadable-%d", st.path, st.now().UnixMilli())
	if mvErr := os.Rename(st.path, aside); mvErr != nil {
		st.readOnly = true
		log.Printf("[Scripts] The script file cannot be read or moved aside; saved scripts are not loaded and nothing will be saved")
		return
	}
	log.Printf("[Scripts] The script file could not be read and was kept aside; saved scripts start empty")
}

// validScriptFile checks a loaded file against the limits a save enforces:
// a file that breaks them was not written by this store, and is treated as
// damaged rather than partly trusted.
func validScriptFile(f scriptFile) (map[string]*SavedScript, error) {
	if len(f.Scripts) > maxSavedScripts {
		return nil, errScriptStoreFull
	}
	out := make(map[string]*SavedScript, len(f.Scripts))
	for _, s := range f.Scripts {
		if s == nil {
			return nil, errors.New("empty script entry")
		}
		if err := validateScriptName(s.Name); err != nil {
			return nil, err
		}
		if err := validateScriptCode(s.Code); err != nil {
			return nil, err
		}
		if _, dup := out[s.Name]; dup {
			return nil, errors.New("duplicate script name")
		}
		if r := s.Replaced; r != nil {
			if err := validateScriptCode(r.Code); err != nil {
				return nil, err
			}
			r.Name, r.Replaced = s.Name, nil
		}
		s.Description = clipRunes(s.Description, maxScriptDescRunes)
		s.CreatedBy = clipRunes(s.CreatedBy, maxScriptCreatorRunes)
		out[s.Name] = s
	}
	return out, nil
}

// saveLocked writes the store; the caller holds st.mu.
func (st *scriptStore) saveLocked() error {
	if st.readOnly {
		return errScriptReadOnly
	}
	f := scriptFile{Version: scriptStoreVersion, Scripts: st.sortedLocked(), Recipes: st.switches}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(st.path, b); err != nil {
		return err
	}
	st.dirty = false
	return nil
}

// saverID is what a script's SavedBy is revoked by: the client, or for an AI
// behind a hub the hub's pin.
func saverID(savedBy string) string {
	if strings.HasPrefix(savedBy, "hub-") && len(savedBy) > hubIDLen {
		return savedBy[:hubIDLen]
	}
	return savedBy
}

// savers are the clients and hubs that have a version of a script here.
func (st *scriptStore) savers() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []string
	for _, s := range st.scripts {
		for v := s; v != nil; v = v.Replaced {
			if v.SavedBy != "" {
				out = append(out, saverID(v.SavedBy))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// dropSavedBy takes back what the client saved ("" for every client; a hub's
// id for every AI behind it; with only, just that name): its scripts go, and
// one saved over someone else's gives way to that version. The owner's switch
// on the name stays as it is. It is not on disk before flush.
func (st *scriptStore) dropSavedBy(client, only string) (changed bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	theirs := func(s *SavedScript) bool {
		return s != nil && s.SavedBy != "" && (client == "" || s.SavedBy == client || saverID(s.SavedBy) == client)
	}
	for name, s := range st.scripts {
		if only != "" && name != only || !theirs(s) && !theirs(s.Replaced) {
			continue
		}
		changed = true
		next := *s
		if theirs(s.Replaced) {
			next.Replaced = nil
		}
		st.dirty = true
		if !theirs(s) {
			st.scripts[name] = &next
			continue
		}
		if next.Replaced == nil {
			delete(st.scripts, name)
			continue
		}
		back := *next.Replaced
		back.Name, back.Enabled = name, s.Enabled
		st.scripts[name] = &back
	}
	return changed
}

// flush writes what dropSavedBy changed, if that is not on disk yet.
func (st *scriptStore) flush() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.dirty {
		return nil
	}
	return st.saveLocked()
}

func (st *scriptStore) sortedLocked() []*SavedScript {
	out := make([]*SavedScript, 0, len(st.scripts))
	for _, s := range st.scripts {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func validateScriptName(name string) error {
	if !scriptNamePattern.MatchString(name) {
		return errors.New("name must match ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	return nil
}

func validateScriptCode(code string) error {
	if strings.TrimSpace(code) == "" {
		return errors.New("code is required")
	}
	if len(code) > maxScriptCodeBytes {
		return fmt.Errorf("code is larger than %d bytes", maxScriptCodeBytes)
	}
	if !utf8.ValidString(code) {
		return errors.New("code is not valid UTF-8")
	}
	return nil
}

// scriptDescription returns the description to store: the given one, or the
// first // comment line of the code, cut to maxScriptDescRunes.
func scriptDescription(desc, code string) string {
	desc = strings.TrimSpace(desc)
	if desc == "" {
		for _, line := range strings.Split(code, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "//") {
				desc = strings.TrimSpace(strings.TrimPrefix(line, "//"))
			}
			break
		}
	}
	if r := []rune(desc); len(r) > maxScriptDescRunes {
		desc = string(r[:maxScriptDescRunes])
	}
	return desc
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func copyScript(s *SavedScript) *SavedScript {
	if s == nil {
		return nil
	}
	cp := *s
	cp.SavedBy, cp.Replaced = "", nil
	return &cp
}

func (st *scriptStore) list() []scriptSummary {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]scriptSummary, 0, len(st.scripts))
	for _, s := range st.sortedLocked() {
		out = append(out, s.summary())
	}
	return out
}

func (st *scriptStore) count() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.scripts)
}

func (st *scriptStore) get(name string) (*SavedScript, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, ok := st.scripts[name]
	return copyScript(s), ok
}

// getUnmarked returns the script if there is no note of the client that saved
// it: the owner's, or one saved up to 0.4.10.
func (st *scriptStore) getUnmarked(name string) *SavedScript {
	st.mu.Lock()
	defer st.mu.Unlock()
	if s := st.scripts[name]; s != nil && s.SavedBy == "" {
		return copyScript(s)
	}
	return nil
}

// put creates or replaces a script as the owner's.
func (st *scriptStore) put(name, desc, code, createdBy string, approved, enabled bool) (*SavedScript, error) {
	return st.putFor("", name, desc, code, createdBy, approved, enabled)
}

// putFor creates or replaces a script as savedBy's. A replaced script keeps
// its creation time and run history, and what someone else saved under the
// name is kept for when savedBy is revoked: the owner's version if there is
// one, or else the last one.
func (st *scriptStore) putFor(savedBy, name, desc, code, createdBy string, approved, enabled bool) (*SavedScript, error) {
	if err := validateScriptName(name); err != nil {
		return nil, err
	}
	if err := validateScriptCode(code); err != nil {
		return nil, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now().UnixMilli()
	prev, exists := st.scripts[name]
	if !exists && len(st.scripts) >= maxSavedScripts {
		return nil, errScriptStoreFull
	}
	s := &SavedScript{
		Name:        name,
		Description: scriptDescription(desc, code),
		Code:        code,
		CreatedBy:   clipRunes(strings.TrimSpace(createdBy), maxScriptCreatorRunes),
		CreatedAt:   now,
		UpdatedAt:   now,
		Approved:    approved,
		Enabled:     enabled && !isKakaoRecipe(name),
		SavedBy:     savedBy,
	}
	if exists && savedBy != "" {
		s.Replaced = prev.Replaced
		if prev.SavedBy != savedBy && (s.Replaced == nil || s.Replaced.SavedBy != "") {
			under := *prev
			under.Replaced = nil
			s.Replaced = &under
		}
	}
	if exists {
		s.CreatedAt = prev.CreatedAt
		s.LastRunAt = prev.LastRunAt
		s.RunCount = prev.RunCount
	}
	st.scripts[name] = s
	if err := st.saveLocked(); err != nil {
		if exists {
			st.scripts[name] = prev
		} else {
			delete(st.scripts, name)
		}
		return nil, err
	}
	return copyScript(s), nil
}

// recipeSwitch is the owner's switch for a built-in recipe, or def.
func (st *scriptStore) recipeSwitch(name string, def bool) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if on, ok := st.switches[name]; ok {
		return on
	}
	return def
}

func (st *scriptStore) setRecipeSwitch(name string, on bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev, had := st.switches[name]
	st.switches[name] = on
	if err := st.saveLocked(); err != nil {
		if had {
			st.switches[name] = prev
		} else {
			delete(st.switches, name)
		}
		return err
	}
	return nil
}

func (st *scriptStore) remove(name string) error {
	return st.deleteIfHash(name, "")
}

// deleteIfHash deletes name if its code still hashes to expectedHash ("" to
// skip the check). The check and the delete happen under one lock.
func (st *scriptStore) deleteIfHash(name, expectedHash string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev, ok := st.scripts[name]
	if !ok {
		return errScriptNotFound
	}
	if expectedHash != "" && codeHash(prev.Code) != expectedHash {
		return errScriptChanged
	}
	delete(st.scripts, name)
	if err := st.saveLocked(); err != nil {
		st.scripts[name] = prev
		return err
	}
	return nil
}

// setFlags changes approved and/or enabled; nil leaves a flag as it is.
func (st *scriptStore) setFlags(name string, approved, enabled *bool) (*SavedScript, error) {
	return st.setFlagsIfHash(name, "", approved, enabled)
}

// setFlagsIfHash is setFlags for the version whose code hashes to
// expectedHash ("" to skip the check), checked under the same lock.
func (st *scriptStore) setFlagsIfHash(name, expectedHash string, approved, enabled *bool) (*SavedScript, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev, ok := st.scripts[name]
	if !ok {
		return nil, errScriptNotFound
	}
	if expectedHash != "" && codeHash(prev.Code) != expectedHash {
		return nil, errScriptChanged
	}
	next := *prev
	if approved != nil {
		next.Approved = *approved
	}
	if enabled != nil {
		next.Enabled = *enabled
	}
	next.UpdatedAt = st.now().UnixMilli()
	st.scripts[name] = &next
	if err := st.saveLocked(); err != nil {
		st.scripts[name] = prev
		return nil, err
	}
	return copyScript(&next), nil
}

// recordRun notes a run. Losing it to a failed write costs only statistics.
func (st *scriptStore) recordRun(name string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if s := st.scripts[name]; s != nil {
		st.recordRunLocked(s)
	}
}

func (st *scriptStore) recordRunLocked(s *SavedScript) {
	name := s.Name
	next := *s
	next.LastRunAt = st.now().UnixMilli()
	next.RunCount++
	st.scripts[name] = &next
	_ = st.saveLocked()
}

// clearAll exists for tests.
func (st *scriptStore) clearAll() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.scripts = map[string]*SavedScript{}
	_ = st.saveLocked()
}
