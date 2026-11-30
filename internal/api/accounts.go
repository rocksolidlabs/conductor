package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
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
	// same is SameDirectory's answer (Server.sameDirectory, under the add's
	// request); nil tells nothing, and an add asked without it is refused.
	same func(folder string, others []string) (int, error)
}

// errUntold is SameDirectory's answer when it cannot tell.
var errUntold = errors.New("the folders' identity could not be told in time")

// SameDirectory is the add's look at the folders (Server.sameDirectory).
func (f capacityFacts) SameDirectory(folder string, others []string) (int, error) {
	if f.same == nil {
		return -1, errUntold
	}
	return f.same(folder, others)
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

// foundCheckWait bounds one listing's looks at folders (the found
// folders' checks and the accounts' folders beside them), all of them
// together: a folder on a mount that does not answer leaves the reply
// waiting no longer than this.
const foundCheckWait = 2 * time.Second

// maxFoundChecks bounds the folders a listing checks: twice the folders
// it may list, so that some may fail.
const maxFoundChecks = 2 * maxFoundFolders

// foundChecks is how a listing looks at the folders it needs: its bound
// (foundCheckWait, or a test's, set at New), a test's seams, and the looks
// under way, one a folder as spelt. A look under way is one shared answer:
// every listing, and every candidate of every adapter in one, that needs
// that folder waits for that same answer within its own bound, and none
// starts a second look meanwhile. An answer once given is not kept: the
// look leaves the map as it answers, and the next listing looks again.
// A folder on a mount that does not answer so holds one goroutine,
// however often the accounts are read.
type foundChecks struct {
	wait time.Duration
	seam func(dir string) // told as a look starts, on its goroutine
	join func(dir string) // told as a listing joins a look under way
	mu   sync.Mutex
	// under is the looks under way, by folder as spelt.
	under map[string]*folderLook
}

// folderLook is one look at a folder: whether it passed the account
// folder's check, and what it is (os.Stat, links followed) for its
// identity, or gone when it is plainly not there (fs.ErrNotExist): no
// info and not gone is a folder whose identity cannot be told (a parent
// that cannot be read, any other error). done closes once all are set.
type folderLook struct {
	done chan struct{}
	pass bool
	info os.FileInfo
	gone bool
}

// identity answers what a listing's or an add's looks tell of dir: its
// identity, or none when it is plainly not there (gone); told false when
// it cannot be told (its look did not answer within the bound, or it
// failed otherwise than by the folder not being there).
func identity(looks map[string]*folderLook, dir string) (info os.FileInfo, told bool) {
	l := looks[dir]
	switch {
	case l == nil:
		return nil, false
	case l.info != nil:
		return l.info, true
	default:
		return nil, l.gone
	}
}

// foundCandidate is a folder an entry sets, before its look.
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
// doubled or trailing separator) in an account folder's shape
// (capacity.CheckFolder), never cleaned: what the person adds is the
// folder the entry uses, spelt as it spells it. Left out: a value not so;
// a folder an account of the adapter (a retired one too) holds, by its
// spelling or, from the look, by the file system's identity (a link to
// it); one the account folder's own check refuses
// (capacityFacts.CheckAccountDir); one whose look has not answered within
// the bound. Two candidates of one adapter that are one directory are one
// row: the first spelling by the entries' order, with every entry's name.
// No other value of an entry's environment is read, and a value left out
// is said nowhere: no log line, no error. At most maxFoundFolders, in the
// adapters' order and then the catalog's.
//
// What cannot be told is not offered: when the identity of any folder of
// an account of an adapter (active or retired) cannot be told within the
// bound (its look does not answer, a parent cannot be read, any error but
// its not being there), no found folder of that adapter is offered in
// that listing, for any of them could be that directory under another
// name. A folder that is plainly not there has no identity and excludes
// nothing: no directory a candidate is could be it.
func (s *Server) foundLogins(ctx context.Context, doc capacity.Accounts) map[string][]foundLogin {
	var cands []foundCandidate
	at := map[[2]string]int{} // adapter and value -> its candidate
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
				cands[i].row.addName(entry.Name)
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
	if len(cands) == 0 {
		return map[string][]foundLogin{}
	}
	// The folders to look at: every candidate's, and the folders of the
	// accounts of the adapters that have one, for their identity.
	dirs := []string{}
	of := map[string]bool{}
	need := func(d string) {
		if !of[d] {
			of[d] = true
			dirs = append(dirs, d)
		}
	}
	adapters := map[string]bool{}
	for _, c := range cands {
		need(c.row.Folder)
		adapters[c.adapter] = true
	}
	for _, a := range doc.Accounts {
		if adapters[a.Adapter] {
			need(a.Folder)
		}
	}
	looks := s.lookAt(ctx, dirs)
	out := map[string][]foundLogin{}
	type kept struct {
		adapter string
		info    os.FileInfo
		i       int // its row in out[adapter]
	}
	untold := map[string]bool{} // adapters an account's folder of which cannot be told
	for _, a := range doc.Accounts {
		if _, told := identity(looks, a.Folder); adapters[a.Adapter] && !told {
			untold[a.Adapter] = true
		}
	}
	var rows []kept
	n := 0
	for _, c := range cands {
		l := looks[c.row.Folder]
		if untold[c.adapter] || l == nil || !l.pass || l.info == nil {
			continue
		}
		same := func(folder string) bool {
			o, _ := identity(looks, folder)
			return o != nil && os.SameFile(o, l.info)
		}
		if slices.ContainsFunc(doc.Accounts, func(a capacity.Account) bool { return a.Adapter == c.adapter && same(a.Folder) }) {
			continue
		}
		if k := slices.IndexFunc(rows, func(k kept) bool { return k.adapter == c.adapter && os.SameFile(k.info, l.info) }); k >= 0 {
			r := &out[c.adapter][rows[k].i]
			for _, name := range c.row.Entries {
				r.addName(name)
			}
			r.More += c.row.More
			continue
		}
		if n >= maxFoundFolders {
			continue
		}
		rows = append(rows, kept{adapter: c.adapter, info: l.info, i: len(out[c.adapter])})
		out[c.adapter] = append(out[c.adapter], c.row)
		n++
	}
	return out
}

// addName adds an entry's name to the row, or counts it once the row
// names maxFoundNames.
func (r *foundLogin) addName(name string) {
	if len(r.Entries) < maxFoundNames {
		r.Entries = append(r.Entries, name)
	} else {
		r.More++
	}
}

// lookAt looks at each of dirs, joining a look under way rather than
// starting another (foundChecks), and waits for their answers within the
// listing's one bound or ctx's end, on the calling goroutine: the looks'
// own goroutines are one a folder under way, never one a request. It
// answers the looks that answered in time, by folder; a folder missing is
// one whose look did not answer, or could not start (the server is
// ending: Shutdown and WaitBackground wait for each look within their own
// bound, and none starts once that wait has begun).
func (s *Server) lookAt(ctx context.Context, dirs []string) map[string]*folderLook {
	f := &s.found
	facts := capacityFacts{data: s.store.Dir()}
	pending := make([]*folderLook, len(dirs))
	for i, dir := range dirs {
		f.mu.Lock()
		l, under := f.under[dir]
		if !under {
			l = &folderLook{done: make(chan struct{})}
			f.under[dir] = l
		}
		f.mu.Unlock()
		if under {
			if f.join != nil {
				f.join(dir)
			}
			pending[i] = l
			continue
		}
		started := s.trackWhileOpen(func() {
			if f.seam != nil {
				f.seam(dir)
			}
			pass := facts.CheckAccountDir(dir) == nil
			info, err := os.Stat(dir)
			if err != nil {
				info = nil
			}
			f.mu.Lock()
			delete(f.under, dir)
			l.pass, l.info, l.gone = pass, info, errors.Is(err, fs.ErrNotExist)
			f.mu.Unlock()
			close(l.done)
		})
		if !started {
			f.mu.Lock()
			delete(f.under, dir)
			f.mu.Unlock()
			close(l.done) // answered: no pass, no identity
		}
		pending[i] = l
	}
	out := map[string]*folderLook{}
	timer := time.NewTimer(f.wait)
	defer timer.Stop()
	over := false
	for i, l := range pending {
		if !over {
			select {
			case <-l.done:
			case <-timer.C:
				over = true
			case <-ctx.Done():
				over = true
			}
		}
		select {
		case <-l.done:
			out[dirs[i]] = l
		default:
		}
	}
	return out
}

// sameDirectory answers which of others is the same directory as folder,
// by the file system's identity, for an add (capacity.Facts): the looks
// are the listing's (lookAt: shared with any under way, under the same one
// bound for all of them). A folder plainly not there is no directory; one
// whose identity cannot be told within the bound, the new folder's or an
// account's, is errUntold, and the add is refused.
func (s *Server) sameDirectory(ctx context.Context, folder string, others []string) (int, error) {
	dirs := []string{folder}
	for _, o := range others {
		if !slices.Contains(dirs, o) {
			dirs = append(dirs, o)
		}
	}
	looks := s.lookAt(ctx, dirs)
	info, told := identity(looks, folder)
	if !told {
		return -1, errUntold
	}
	for i, o := range others {
		oi, told := identity(looks, o)
		switch {
		case !told:
			return -1, errUntold
		case info != nil && oi != nil && os.SameFile(info, oi):
			return i, nil
		}
	}
	return -1, nil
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
	same := func(folder string, others []string) (int, error) { return s.sameDirectory(r.Context(), folder, others) }
	a, rev, err := s.capacity.st.Add(capacityFacts{seam: s.capacity.seam, data: s.store.Dir(), same: same}, b.Adapter, b.Label, b.Folder, *b.ExpectedRev)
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
