package main

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/imfiiish/chaoxing/cx"
)

const accountsFile = "accounts.json"

type storedAccount struct {
	Phone    string `json:"phone"`
	Password string `json:"password,omitempty"`
	Cookies  string `json:"cookies,omitempty"`
	// Auth selects the credential used for the next login. Empty keeps the
	// legacy behavior: cookies when present, otherwise the password.
	Auth string `json:"auth,omitempty"`
}

// Account is one Chaoxing login plus its own job queue. All state is isolated
// per account (cookies, courses, jobs), so different accounts can watch videos
// at the same time while one account processes a single task point at a time.
type Account struct {
	Phone    string
	Password string
	Cookies  string
	// Auth is the active credential: "password" or "cookie". Both values can
	// be stored at the same time, so switching one does not erase the other.
	Auth string

	client  *cx.Client
	manager *cx.Manager
	addedAt time.Time

	mu      sync.Mutex
	lastErr string
}

func newAccount(phone, password, cookies, auth string) *Account {
	a := &Account{
		Phone:   phone,
		client:  cx.New(phone, ""),
		manager: cx.NewManager(phone),
		addedAt: time.Now(),
	}
	a.applyAuth(auth, password, cookies)
	return a
}

// normalizeAuth picks a usable auth method. An explicit selection is honored
// only when that credential exists; otherwise cookies win over passwords to
// keep the legacy accounts.json behavior.
func normalizeAuth(auth, password, cookies string) string {
	switch auth {
	case "cookie":
		if cookies != "" {
			return "cookie"
		}
	case "password":
		if password != "" {
			return "password"
		}
	}
	if cookies != "" {
		return "cookie"
	}
	if password != "" {
		return "password"
	}
	return ""
}

// login authenticates the account and remembers the last error for the UI.
func (a *Account) login(force bool) (*cx.Me, error) {
	var me *cx.Me
	var err error
	if force {
		me, err = a.client.Relogin()
	} else {
		me, err = a.client.Login(false)
	}
	a.mu.Lock()
	if err != nil {
		a.lastErr = err.Error()
	} else {
		a.lastErr = ""
	}
	a.mu.Unlock()
	return me, err
}

func (a *Account) logout() {
	a.client.Logout()
	a.mu.Lock()
	a.lastErr = ""
	a.mu.Unlock()
}

func (a *Account) setPassword(password string) {
	a.applyAuth("password", password, "")
}

// applyAuth updates the credentials and selects the active login method.
// Empty arguments keep the existing value, so a cookie login no longer erases
// a saved password (and vice versa).
func (a *Account) applyAuth(auth, password, cookies string) {
	a.mu.Lock()
	if password != "" {
		a.Password = password
	}
	if cookies != "" {
		a.Cookies = cookies
	}
	a.Auth = normalizeAuth(auth, a.Password, a.Cookies)
	active, pass, cook := a.Auth, a.Password, a.Cookies
	a.mu.Unlock()
	a.activate(active, pass, cook)
}

// activate hands the selected credential to the HTTP client. The client keeps
// only one active auth method, while Account keeps both for persistence.
func (a *Account) activate(auth, password, cookies string) {
	switch auth {
	case "cookie":
		// Parsing errors surface again on the first login attempt.
		_ = a.client.SetCookieHeader(cookies)
	case "password":
		a.client.SetCredentials(a.Phone, password)
	}
}

// useCookies switches to cookie auth using an already validated session.
func (a *Account) useCookies(raw string, me *cx.Me) error {
	if err := a.client.AdoptCookies(raw, me); err != nil {
		return err
	}
	header := a.client.CookieHeader()
	a.mu.Lock()
	a.Cookies = header
	a.Auth = "cookie"
	a.lastErr = ""
	a.mu.Unlock()
	return nil
}

func (a *Account) creds() (string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Phone, a.Password
}

func (a *Account) authState() (phone, password, cookies string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Phone, a.Password, a.Cookies
}

func (a *Account) storedAuth() (phone, password, cookies, auth string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Phone, a.Password, a.Cookies, normalizeAuth(a.Auth, a.Password, a.Cookies)
}

func (a *Account) authKind() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return normalizeAuth(a.Auth, a.Password, a.Cookies)
}

func (a *Account) view() AccountView {
	phone, _ := a.creds()
	v := AccountView{
		ID:         phone,
		Phone:      phone,
		Auth:       a.authKind(),
		Added:      a.addedAt,
		ActiveJobs: 0,
	}
	v.ActiveJobs, v.TotalJobs = a.manager.Stats()
	if me, ok := a.client.CachedMe(); ok {
		v.LoggedIn = true
		v.Name = me.Name
		v.School = me.School
		v.Avatar = me.Avatar
		v.UID = me.UID
		if me.Phone != "" {
			v.Phone = me.Phone
		}
	}
	a.mu.Lock()
	v.Error = a.lastErr
	a.mu.Unlock()
	v.Captchas = a.client.Captchas()
	return v
}

// AccountView is the JSON-safe description of an account (no password).
type AccountView struct {
	ID         string    `json:"id"`
	Phone      string    `json:"phone"`
	Auth       string    `json:"auth,omitempty"` // password or cookie
	LoggedIn   bool      `json:"loggedIn"`
	Name       string    `json:"name,omitempty"`
	School     string    `json:"school,omitempty"`
	Avatar     string    `json:"avatar,omitempty"`
	UID        string    `json:"uid,omitempty"`
	Error      string    `json:"error,omitempty"`
	ActiveJobs int       `json:"activeJobs"`
	TotalJobs  int       `json:"totalJobs"`
	Added      time.Time `json:"added"`

	// Captchas lists the pending anti-bot challenges; the dashboard shows the
	// image and posts the answer back for each host.
	Captchas []cx.CaptchaChallenge `json:"captchas,omitempty"`
}

type HubSummary struct {
	Accounts   int   `json:"accounts"`
	LoggedIn   int   `json:"loggedIn"`
	ActiveJobs int   `json:"activeJobs"`
	TotalJobs  int   `json:"totalJobs"`
	Requests   int64 `json:"requests"`
	Captchas   int   `json:"captchas"`
}

// Hub owns every configured account.
type Hub struct {
	mu       sync.RWMutex
	accounts map[string]*Account
	order    []string
}

func NewHub() *Hub {
	h := &Hub{accounts: map[string]*Account{}}
	h.seed()
	return h
}

func (h *Hub) seed() {
	// A valid accounts.json is authoritative, even when it is empty: deleting
	// the last account should not resurrect the .env seed on next restart.
	if data, err := os.ReadFile(accountsFile); err == nil {
		var list []storedAccount
		if err := json.Unmarshal(data, &list); err == nil {
			for _, sa := range list {
				sa.Phone = strings.TrimSpace(sa.Phone)
				sa.Cookies = strings.TrimSpace(sa.Cookies)
				if sa.Phone == "" && sa.Cookies == "" {
					continue
				}
				if sa.Phone == "" {
					sa.Phone = cookieAccountID(sa.Cookies)
				}
				h.addLocked(sa.Phone, sa.Password, sa.Cookies, sa.Auth)
			}
			return
		}
	}
	// First run (or unreadable file): import accounts from the environment.
	for _, sa := range parseAccountsEnv(os.Getenv("CX_ACCOUNTS")) {
		h.addLocked(sa.Phone, sa.Password, "", "password")
	}
	if len(h.accounts) == 0 {
		if phone := strings.TrimSpace(os.Getenv("CX_PHONE")); phone != "" {
			h.addLocked(phone, os.Getenv("CX_PASSWORD"), "", "password")
		}
	}
	if len(h.accounts) > 0 {
		_ = h.save()
	}
}

func parseAccountsEnv(raw string) []storedAccount {
	var out []storedAccount
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	for _, f := range fields {
		phone, password, ok := strings.Cut(strings.TrimSpace(f), ":")
		phone = strings.TrimSpace(phone)
		if !ok || phone == "" || password == "" {
			continue
		}
		out = append(out, storedAccount{Phone: phone, Password: password})
	}
	return out
}

// cookieAccountID derives a stable id for a hand-edited accounts.json entry
// that only has a cookies field. The UI always persists the phone number, so
// this is only a fallback.
func cookieAccountID(raw string) string {
	for _, part := range strings.Split(raw, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "_uid", "uid", "puid":
			if v := strings.TrimSpace(value); v != "" {
				return "cookie-" + v
			}
		}
	}
	sum := sha1.Sum([]byte(raw))
	return "cookie-" + hex.EncodeToString(sum[:])[:10]
}

func (h *Hub) addLocked(phone, password, cookies, auth string) *Account {
	if a, ok := h.accounts[phone]; ok {
		a.applyAuth(auth, password, cookies)
		return a
	}
	a := newAccount(phone, password, cookies, auth)
	h.accounts[phone] = a
	h.order = append(h.order, phone)
	return a
}

// Add inserts (or updates) a password account and persists the list. An
// existing cookie session is kept as a fallback credential.
func (h *Hub) Add(phone, password string) *Account {
	h.mu.Lock()
	a := h.addLocked(phone, password, "", "password")
	h.mu.Unlock()
	_ = h.save()
	return a
}

// AddCookies inserts (or updates) an account that logs in with browser cookies.
// An existing password is kept as a fallback credential.
func (h *Hub) AddCookies(phone, cookies string) *Account {
	h.mu.Lock()
	a := h.addLocked(phone, "", cookies, "cookie")
	h.mu.Unlock()
	_ = h.save()
	return a
}

// Remove deletes an account and stops its jobs.
func (h *Hub) Remove(id string) bool {
	h.mu.Lock()
	a, ok := h.accounts[id]
	if ok {
		delete(h.accounts, id)
		order := h.order[:0]
		for _, phone := range h.order {
			if phone != id {
				order = append(order, phone)
			}
		}
		h.order = order
	}
	h.mu.Unlock()
	if ok {
		a.manager.StopAll()
		_ = h.save()
	}
	return ok
}

func (h *Hub) Get(id string) (*Account, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	a, ok := h.accounts[id]
	return a, ok
}

func (h *Hub) List() []*Account {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Account, 0, len(h.order))
	for _, id := range h.order {
		if a, ok := h.accounts[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

func (h *Hub) Views() []AccountView {
	accounts := h.List()
	out := make([]AccountView, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, a.view())
	}
	return out
}

func (h *Hub) Summary() HubSummary {
	var s HubSummary
	for _, a := range h.List() {
		s.Accounts++
		if _, ok := a.client.CachedMe(); ok {
			s.LoggedIn++
		}
		active, total := a.manager.Stats()
		s.ActiveJobs += active
		s.TotalJobs += total
		s.Requests += a.client.Requests()
		s.Captchas += len(a.client.Captchas())
	}
	return s
}

// Jobs returns snapshots from every account, newest first. Each snapshot
// carries Remaining (estimated active seconds) and EtaAt (when that job is
// expected to finish once the account's earlier jobs are done).
func (h *Hub) Jobs() []cx.JobSnapshot {
	var out []cx.JobSnapshot
	for _, a := range h.List() {
		out = append(out, a.manager.List()...)
	}
	now := time.Now()
	// Estimate the queue per account: running job first, then queued jobs in
	// creation order. EtaAt includes all jobs ahead in that account's queue.
	groups := map[string][]int{}
	for i := range out {
		groups[out[i].AccountID] = append(groups[out[i].AccountID], i)
	}
	for _, idxs := range groups {
		sort.SliceStable(idxs, func(a, b int) bool {
			ja, jb := out[idxs[a]], out[idxs[b]]
			if ja.Running != jb.Running {
				return ja.Running
			}
			if ja.Queued != jb.Queued {
				return ja.Queued
			}
			return ja.Created.Before(jb.Created)
		})
		// Running jobs finish independently (a forced start may run several).
		// The queue resumes only once every running job is done.
		base := now
		for _, i := range idxs {
			j := &out[i]
			if !j.Running {
				continue
			}
			if j.ForceActive {
				j.EtaAt = now.Add(time.Duration(j.Remaining) * time.Second)
			} else {
				j.EtaAt = cx.FinishAfter(now, j.Remaining)
			}
			if j.EtaAt.After(base) {
				base = j.EtaAt
			}
		}
		wait := 0
		for _, i := range idxs {
			j := &out[i]
			if !j.Queued {
				continue
			}
			wait += j.Remaining
			if j.ForceActive {
				j.EtaAt = base.Add(time.Duration(wait) * time.Second)
			} else {
				j.EtaAt = cx.FinishAfter(base, wait)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	const listLogLimit = 120
	for i := range out {
		if len(out[i].Logs) > listLogLimit {
			out[i].Logs = out[i].Logs[len(out[i].Logs)-listLogLimit:]
		}
	}
	return out
}

func (h *Hub) GetJob(id string) (cx.JobSnapshot, bool) {
	for _, a := range h.List() {
		if snap, ok := a.manager.Get(id); ok {
			return snap, true
		}
	}
	return cx.JobSnapshot{}, false
}

func (h *Hub) StopJob(id string) bool {
	for _, a := range h.List() {
		if a.manager.Stop(id) {
			return true
		}
	}
	return false
}

// ForceStartJob starts a queued job immediately, bypassing the account queue.
func (h *Hub) ForceStartJob(id string) error {
	for _, a := range h.List() {
		if _, ok := a.manager.Get(id); ok {
			return a.manager.ForceStart(id)
		}
	}
	return cx.ErrJobNotFound
}

// ForceActiveJob makes an active job ignore the nightly pause window.
func (h *Hub) ForceActiveJob(id string) error {
	for _, a := range h.List() {
		if _, ok := a.manager.Get(id); ok {
			return a.manager.ForceActive(id)
		}
	}
	return cx.ErrJobNotFound
}

// SetJobConcurrency changes a job's worker count (1/2/4/8/16/32/64).
func (h *Hub) SetJobConcurrency(id string, n int) bool {
	for _, a := range h.List() {
		if a.manager.SetConcurrency(id, n) {
			return true
		}
	}
	return false
}

// LoginAll starts a background login for every account. Failures are kept on
// the account and shown in the dashboard instead of blocking startup. Restored
// jobs are kicked only after a successful login; after a failure they stay
// queued until a later login, cookie update or captcha solve kicks them.
func (h *Hub) LoginAll() {
	for _, a := range h.List() {
		go func(a *Account) {
			if _, err := a.login(true); err != nil {
				log.Printf("账号 %s 登录失败: %v（恢复的任务会保持排队，登录成功后继续）", a.Phone, err)
				return
			}
			a.manager.Kick()
		}(a)
	}
}

func (h *Hub) save() error {
	h.mu.RLock()
	list := make([]storedAccount, 0, len(h.order))
	for _, id := range h.order {
		if a, ok := h.accounts[id]; ok {
			phone, password, cookies, auth := a.storedAuth()
			list = append(list, storedAccount{Phone: phone, Password: password, Cookies: cookies, Auth: auth})
		}
	}
	h.mu.RUnlock()
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := accountsFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, accountsFile)
}
