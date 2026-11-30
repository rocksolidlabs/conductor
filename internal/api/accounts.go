package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// The accounts routes (docs/plans/capacity.md, PR-3): the account
// references of capacity/accounts.json, the admin's. Every write names the
// rev it read; only the server that owns capacity/ writes (409
// accounts_not_owner elsewhere). The routes answer the admin alone, and a
// refusal's words never reach a log.

// capacityFacts is what internal/capacity asks of the server: Bound names
// what holds an account (Server.boundTo); a launch's reservation the store
// counts itself.
type capacityFacts struct {
	seam  func()
	data  string // the server's data directory, which no account's folder overlaps
	bound func(a capacity.Account) []string
}

func (capacityFacts) ConfigDirEnv(adapter string) (string, bool) {
	ad, ok := agents.Get(adapter)
	return ad.ConfigDirEnv, ok
}

// CheckAccountDir is Brakeman's check of an account folder, a folder the
// deny list given it refuses (config.Refuses), and the folder neither inside
// the data directory nor holding it, compared both ways as the deny list
// compares (session.DeniedBy: by identity, links resolved).
func (f capacityFacts) CheckAccountDir(dir string) error {
	if f.seam != nil {
		f.seam()
	}
	if err := checkAccountDir(dir); err != nil || !config.Refuses(dir) {
		return cmp.Or(err, errors.New("not a folder the server registers as it is spelt: give the folder's own path"))
	}
	if f.data == "" {
		return nil
	}
	real, err := filepath.EvalSymlinks(dir)
	data, derr := filepath.EvalSymlinks(f.data)
	if err != nil || derr != nil || session.DeniedBy(real, []string{data}) || session.DeniedBy(data, []string{real}) {
		return errors.New("a folder inside the server's data directory, or one that holds it: an account's folder is kept apart from it")
	}
	return nil
}

func (f capacityFacts) Bound(a capacity.Account) []string {
	if f.bound == nil {
		return nil
	}
	return f.bound(a)
}

// accountsAdapter is an adapter with a ConfigDirEnv as GET /api/accounts
// gives it: its implicit default login, its default account and that
// login's last reading.
type accountsAdapter struct {
	Adapter string          `json:"adapter"`
	Name    string          `json:"name"`
	Default string          `json:"default"`
	Reading *accountReading `json:"reading,omitempty"`
	Found   []foundLogin    `json:"found,omitempty"`
}

// foundLogin is a login folder a catalog entry of the adapter sets in its
// own environment, as the adapter's ConfigDirEnv, that no account holds
// yet and that an add would take: the folder, cleaned, and the names of
// the entries that set it (at most maxFoundNames, then how many more).
// The page offers it to be added through the add route, as any add is.
type foundLogin struct {
	Folder  string   `json:"folder"`
	Entries []string `json:"entries"`
	More    int      `json:"more,omitempty"`
}

// The found folders' bounds: folders in the whole reply, and entry names a
// folder. A name is the catalog's (at most 60 characters), a folder an
// account's (capacity.MaxFolder bytes); the reply stays inside
// maxAccountsReply, whatever the document beside them holds.
const (
	maxFoundFolders = 32
	maxFoundNames   = 8
)

// foundCheckWait bounds one listing's checks of the found folders, all of
// them together: a folder on a mount that does not answer leaves the
// reply waiting no longer than this.
const foundCheckWait = 2 * time.Second

// maxFoundChecks bounds the folders a listing checks: twice the folders
// it may list, so that some may fail.
const maxFoundChecks = 2 * maxFoundFolders

// foundChecks is how a listing checks the folders the entries set: its
// bound (foundCheckWait, set at New), a test's seam told each
// folder as its check starts, and the folders whose check is still under
// way, which no listing checks again until it has answered: a folder on a
// mount that does not answer holds one goroutine, however often the
// accounts are read.
type foundChecks struct {
	wait  time.Duration
	seam  func(dir string)
	mu    sync.Mutex
	under map[string]bool
}

// foundCandidate is a folder an entry sets, before its check.
type foundCandidate struct {
	adapter string
	row     foundLogin
}

// foundLogins answers, by adapter, the login folders the catalog's entries
// set that an add would take, each exactly as its entry sets it: for each
// entry of an adapter with a ConfigDirEnv, the value its own environment
// (agent.Env alone: not the server's, not a passthrough, not a launch's)
// gives that one variable, offered only when it is already a plain
// absolute path (equal to its own cleaned form: no . or .. segment, no
// doubled or trailing separator), never cleaned: what the person adds is
// the folder the entry uses, spelt as it spells it. Left out when it is
// not so, not an account folder's shape (capacity.CheckFolder), held by an account of the adapter (retired ones
// too: the add refuses those, folder by folder as spelt) or refused by the
// account folder's own check (capacityFacts.CheckAccountDir). No other
// value of an entry's environment is read, and a value left out is said
// nowhere: no log line, no error. At most maxFoundFolders, in the
// adapters' order and then the catalog's.
//
// The checks (a stat, and the links resolved) run at once, each on a
// goroutine the server's Shutdown and WaitBackground wait for within their
// own bound (trackWhileOpen; none starts once that wait has begun), all
// under one bound, s.found.wait, or ctx's end: a folder whose check has not
// answered by then is left out, as one the check refuses is, and the
// reply goes out without it. A check that never answers (a mount that
// does not) ends when its stat returns, or with the process; until it
// does, that folder is not checked again.
func (s *Server) foundLogins(ctx context.Context, doc capacity.Accounts) map[string][]foundLogin {
	var cands []foundCandidate
	at := map[[2]string]int{} // adapter and folder -> its candidate
	seen := map[[2]string]bool{}
	entries := s.Catalog().List()
	for _, ad := range agents.All() {
		if ad.ConfigDirEnv == "" {
			continue
		}
		for _, entry := range entries {
			if entry.Adapter != ad.ID {
				continue
			}
			folder := entry.Env[ad.ConfigDirEnv]
			if folder == "" {
				continue
			}
			key := [2]string{ad.ID, folder}
			if i, ok := at[key]; ok {
				if r := &cands[i].row; len(r.Entries) < maxFoundNames {
					r.Entries = append(r.Entries, entry.Name)
				} else {
					r.More++
				}
				continue
			}
			if seen[key] || len(cands) >= maxFoundChecks {
				continue
			}
			seen[key] = true
			held := slices.ContainsFunc(doc.Accounts, func(a capacity.Account) bool { return a.Adapter == ad.ID && a.Folder == folder })
			if held || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || capacity.CheckFolder(folder) != nil {
				continue
			}
			at[key] = len(cands)
			cands = append(cands, foundCandidate{adapter: ad.ID, row: foundLogin{Folder: folder, Entries: []string{entry.Name}}})
		}
	}
	passed := s.checkFound(ctx, cands)
	out := map[string][]foundLogin{}
	n := 0
	for i, c := range cands {
		if passed[i] && n < maxFoundFolders {
			out[c.adapter] = append(out[c.adapter], c.row)
			n++
		}
	}
	return out
}

// checkFound checks each candidate's folder as an account's folder is
// checked, all at once and under one bound (foundLogins): true for those
// that answered within it and passed.
func (s *Server) checkFound(ctx context.Context, cands []foundCandidate) []bool {
	passed := make([]bool, len(cands))
	if len(cands) == 0 {
		return passed
	}
	f := &s.found
	facts := capacityFacts{data: s.store.Dir()}
	type answer struct {
		i  int
		ok bool
	}
	answers := make(chan answer, len(cands)) // never blocks a check whose listing has gone
	asked := 0
	for i, c := range cands {
		dir := c.row.Folder
		f.mu.Lock()
		under := f.under[dir]
		if !under {
			f.under[dir] = true
		}
		f.mu.Unlock()
		if under {
			continue
		}
		started := s.trackWhileOpen(func() {
			if f.seam != nil {
				f.seam(dir)
			}
			ok := facts.CheckAccountDir(dir) == nil
			f.mu.Lock()
			delete(f.under, dir)
			f.mu.Unlock()
			answers <- answer{i, ok}
		})
		if !started {
			f.mu.Lock()
			delete(f.under, dir)
			f.mu.Unlock()
			continue
		}
		asked++
	}
	timer := time.NewTimer(f.wait)
	defer timer.Stop()
	for range asked {
		select {
		case a := <-answers:
			passed[a.i] = a.ok
		case <-timer.C:
			return passed
		case <-ctx.Done():
			return passed
		}
	}
	return passed
}

// fitFound gives each adapter of out the found folders of found, in order,
// while the reply stays inside bound: a folder that would pass it, and
// every one after it, is left out.
func fitFound(out *accountsReply, found map[string][]foundLogin, bound int) {
	// Measured as writeCapacityJSON encodes: the reply without them, then
	// each folder's own encoding and what holds it (`,"found":[` and `]`
	// for an adapter's first, a comma for the next).
	size := func(v any) int {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) != nil {
			return bound + 1
		}
		return buf.Len() - 1 // the encoder's newline, once a reply's
	}
	total := size(out) + 1
	for i := range out.Adapters {
		for j, f := range found[out.Adapters[i].Adapter] {
			cost := size(f) + 1
			if j == 0 {
				cost = size(f) + len(`,"found":[]`)
			}
			if total+cost > bound {
				return
			}
			total += cost
			out.Adapters[i].Found = append(out.Adapters[i].Found, f)
		}
	}
}

// listedAccount is an account with its last reading.
type listedAccount struct {
	capacity.Account
	Reading *accountReading `json:"reading,omitempty"`
}

// accountsReply is GET /api/accounts: the document (its removed ids
// left out: they only keep ids from being minted again), the adapters
// with their defaults, and whether this server owns capacity/, and why
// not (at most 300 bytes).
type accountsReply struct {
	Owner    bool              `json:"owner"`
	Why      string            `json:"why,omitempty"`
	Rev      int64             `json:"rev"`
	Accounts []listedAccount   `json:"accounts"`
	Adapters []accountsAdapter `json:"adapters"`
}

// ownerWhy holds a reason shown beside the document to 300 bytes, cut on
// a character's boundary.
func ownerWhy(s string) string {
	for len(s) > 300 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.capacityAvailable(w) {
		return
	}
	d := s.capacity
	doc, err := d.st.Accounts()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "capacity_unavailable", err.Error())
		return
	}
	owned, why := d.ownership()
	out := accountsReply{Owner: owned, Why: ownerWhy(why), Rev: doc.Rev, Accounts: []listedAccount{}, Adapters: []accountsAdapter{}}
	// The folders the entries set, offered only where an add is: a server
	// that does not own the accounts lists none.
	var found map[string][]foundLogin
	if owned {
		found = s.foundLogins(r.Context(), doc)
	}
	d.mu.Lock()
	reading := func(key string) *accountReading {
		if r, ok := d.lastRead[key]; ok {
			return &r
		}
		return nil
	}
	for _, a := range doc.Accounts {
		out.Accounts = append(out.Accounts, listedAccount{Account: a, Reading: reading(a.ID)})
	}
	for _, ad := range agents.All() {
		if ad.ConfigDirEnv != "" {
			out.Adapters = append(out.Adapters, accountsAdapter{Adapter: ad.ID, Name: ad.Name, Default: capacity.DefaultOf(doc, ad.ID), Reading: reading(ad.ID + ":" + capacity.DefaultID)})
		}
	}
	d.mu.Unlock()
	fitFound(&out, found, maxAccountsReply)
	writeCapacityJSON(w, http.StatusOK, out, maxAccountsReply)
}

// writeCapacityError answers a refusal of internal/capacity with its code,
// its field and what holds the account; anything else is the store's,
// logged without its words (they may name a folder).
func (s *Server) writeCapacityError(w http.ResponseWriter, err error) {
	var ce *capacity.Error
	if !errors.As(err, &ce) {
		s.log.Warn("capacity/accounts.json could not be read or written")
		refuse(w, http.StatusInternalServerError, "store_failed", "capacity/accounts.json could not be read or written")
		return
	}
	status := http.StatusConflict
	switch ce.Code {
	case capacity.CodeInvalidAccount:
		status = http.StatusBadRequest
	case capacity.CodeNotKept:
		status = http.StatusServiceUnavailable
	}
	writeAccountError(w, status, ce.Code, ce.Field, ce.Words, ce.Names)
}

// accountError is the error envelope of the accounts' routes: the API's,
// with the field a refusal is about and what holds the account.
type accountError struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Field   string   `json:"field,omitempty"`
	Names   []string `json:"names,omitempty"`
}

// writeAccountError answers every refusal of the accounts' and capacity's
// routes, measured as their replies are, under the least of their bounds.
func writeAccountError(w http.ResponseWriter, status int, code, field, words string, names []string) {
	writeCapacityJSON(w, status, map[string]accountError{"error": {Code: code, Message: words, Field: field, Names: names}}, maxCapacityView)
}

// refuse is writeAccountError with no field and no names.
func refuse(w http.ResponseWriter, status int, code, words string) {
	writeAccountError(w, status, code, "", words, nil)
}

// pathAccount is the path's account id, false having refused one that is
// not a minted id's form, in words that do not repeat it.
func pathAccount(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if id == capacity.DefaultID || !capacity.ValidID(id) {
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "id", "an account's id: a- and 12 of a-z 2-7", nil)
		return "", false
	}
	return id, true
}

// The bodies of the accounts' writes. A write names the rev it read.
type (
	addAccountBody struct {
		Adapter     string `json:"adapter"`
		Label       string `json:"label"`
		Folder      string `json:"folder"`
		ExpectedRev *int64 `json:"expectedRev"`
	}
	renameAccountBody struct {
		Label       string `json:"label"`
		ExpectedRev *int64 `json:"expectedRev"`
	}
	accountRevBody struct {
		ExpectedRev *int64 `json:"expectedRev"`
	}
	accountDefaultBody struct {
		Account     string `json:"account"`
		ExpectedRev *int64 `json:"expectedRev"`
	}
)

// decodeAccountWrite decodes a write's body into v, whose expectedRev
// rev points to, answering false having answered the request: an id (the
// server mints one) and a folder where the route takes none (an
// account's folder never changes) are refused with their words. The body
// is bounded by its route's largest valid spelling: an add's, which holds a
// folder, or maxAccountEditBody.
func (s *Server) decodeAccountWrite(w http.ResponseWriter, r *http.Request, v any, rev func() *int64) bool {
	if !s.capacityAvailable(w) {
		return false
	}
	bound := maxAccountEditBody
	if _, add := v.(*addAccountBody); add {
		bound = maxAccountBody
	}
	if err := decodeJSONLimit(w, r, v, int64(bound)); err != nil {
		switch msg := err.Error(); {
		case strings.Contains(msg, `unknown field "id"`):
			writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "id", "the server mints an account's id", nil)
		case strings.Contains(msg, `unknown field "folder"`):
			writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "folder", "an account's folder never changes: add another account for another folder", nil)
		default:
			writeBodyError(w, err)
		}
		return false
	}
	if rev() == nil {
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "expectedRev", "the rev of the accounts as read", nil)
		return false
	}
	return true
}

func (s *Server) handleAddAccount(w http.ResponseWriter, r *http.Request) {
	var b addAccountBody
	if !s.decodeAccountWrite(w, r, &b, func() *int64 { return b.ExpectedRev }) {
		return
	}
	a, rev, err := s.capacity.st.Add(capacityFacts{seam: s.capacity.seam, data: s.store.Dir()}, b.Adapter, b.Label, b.Folder, *b.ExpectedRev)
	if err != nil {
		s.writeCapacityError(w, err)
		return
	}
	// The deny list is built once with the account saved, so that its folder
	// is named, and so kept refused after a remove, even should no file
	// request come between (config.Config.FileDenyFunc).
	s.fileDeny()
	writeCapacityJSON(w, http.StatusCreated, map[string]any{"account": a, "rev": rev}, maxAccountsReply)
}

func (s *Server) handleRenameAccount(w http.ResponseWriter, r *http.Request) {
	var b renameAccountBody
	if !s.decodeAccountWrite(w, r, &b, func() *int64 { return b.ExpectedRev }) {
		return
	}
	id, ok := pathAccount(w, r)
	if !ok {
		return
	}
	a, rev, err := s.capacity.st.Rename(id, b.Label, *b.ExpectedRev)
	if err != nil {
		s.writeCapacityError(w, err)
		return
	}
	writeCapacityJSON(w, http.StatusOK, map[string]any{"account": a, "rev": rev}, maxAccountsReply)
}

func (s *Server) handleRetireAccount(w http.ResponseWriter, r *http.Request) {
	var b accountRevBody
	if !s.decodeAccountWrite(w, r, &b, func() *int64 { return b.ExpectedRev }) {
		return
	}
	id, ok := pathAccount(w, r)
	if !ok {
		return
	}
	a, rev, err := s.capacity.st.Retire(id, *b.ExpectedRev)
	if err != nil {
		s.writeCapacityError(w, err)
		return
	}
	writeCapacityJSON(w, http.StatusOK, map[string]any{"account": a, "rev": rev}, maxAccountsReply)
}

func (s *Server) handleRemoveAccount(w http.ResponseWriter, r *http.Request) {
	if !s.capacityAvailable(w) {
		return
	}
	q, ok := capacityQueryOf(w, r)
	if !ok {
		return
	}
	rev, err := strconv.ParseInt(q.Get("expectedRev"), 10, 64)
	if err != nil {
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "expectedRev", "?expectedRev= the rev of the accounts as read", nil)
		return
	}
	id, ok := pathAccount(w, r)
	if !ok {
		return
	}
	if _, err := s.capacity.st.Remove(capacityFacts{bound: s.boundTo}, id, rev); err != nil {
		s.writeCapacityError(w, err)
		return
	}
	s.capacity.mu.Lock()
	delete(s.capacity.lastRead, id)
	s.capacity.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAccountDefault(w http.ResponseWriter, r *http.Request) {
	var b accountDefaultBody
	if !s.decodeAccountWrite(w, r, &b, func() *int64 { return b.ExpectedRev }) {
		return
	}
	adapter := r.PathValue("adapter")
	switch {
	case !catalog.ValidID(adapter):
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "adapter", "an adapter's name: 1 to 32 of a-z 0-9 -", nil)
		return
	case !capacity.ValidID(b.Account):
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "account", "an account: default or a- and 12 of a-z 2-7", nil)
		return
	}
	if env, _ := (capacityFacts{}).ConfigDirEnv(adapter); env == "" {
		writeAccountError(w, http.StatusBadRequest, capacity.CodeInvalidAccount, "adapter", "an adapter that can move its login folder: "+adapter+" has its default login only", nil)
		return
	}
	defaults, rev, err := s.capacity.st.SetDefault(adapter, b.Account, *b.ExpectedRev)
	if err != nil {
		s.writeCapacityError(w, err)
		return
	}
	if defaults == nil {
		defaults = map[string]string{}
	}
	writeCapacityJSON(w, http.StatusOK, map[string]any{"defaults": defaults, "rev": rev}, maxAccountsReply)
}
