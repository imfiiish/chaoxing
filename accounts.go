package main

import (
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
	Password string `json:"password"`
}

// Account is one Chaoxing login plus its own job queue. All state is isolated
// per account (cookies, courses, jobs, concurrency), so accounts can watch
// videos at the same time.
type Account struct {
	Phone    string
	Password string

	client  *cx.Client
	manager *cx.Manager
	addedAt time.Time

	mu      sync.Mutex
	lastErr string
}

func newAccount(phone, password string) *Account {
	return &Account{
		Phone:    phone,
		Password: password,
		client:   cx.New(phone, password),
		manager:  cx.NewManager(phone),
		addedAt:  time.Now(),
	}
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
	a.mu.Lock()
	a.Password = password
	a.mu.Unlock()
	a.client.SetCredentials(a.Phone, password)
}

func (a *Account) creds() (string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Phone, a.Password
}

func (a *Account) view() AccountView {
	phone, _ := a.creds()
	v := AccountView{
		ID:         phone,
		Phone:      phone,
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
	}
	a.mu.Lock()
	v.Error = a.lastErr
	a.mu.Unlock()
	return v
}

// AccountView is the JSON-safe description of an account (no password).
type AccountView struct {
	ID         string    `json:"id"`
	Phone      string    `json:"phone"`
	LoggedIn   bool      `json:"loggedIn"`
	Name       string    `json:"name,omitempty"`
	School     string    `json:"school,omitempty"`
	Avatar     string    `json:"avatar,omitempty"`
	UID        string    `json:"uid,omitempty"`
	Error      string    `json:"error,omitempty"`
	ActiveJobs int       `json:"activeJobs"`
	TotalJobs  int       `json:"totalJobs"`
	Added      time.Time `json:"added"`
}

type HubSummary struct {
	Accounts   int   `json:"accounts"`
	LoggedIn   int   `json:"loggedIn"`
	ActiveJobs int   `json:"activeJobs"`
	TotalJobs  int   `json:"totalJobs"`
	Requests   int64 `json:"requests"`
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
				if sa.Phone != "" {
					h.addLocked(sa.Phone, sa.Password)
				}
			}
			return
		}
	}
	// First run (or unreadable file): import accounts from the environment.
	for _, sa := range parseAccountsEnv(os.Getenv("CX_ACCOUNTS")) {
		h.addLocked(sa.Phone, sa.Password)
	}
	if len(h.accounts) == 0 {
		if phone := strings.TrimSpace(os.Getenv("CX_PHONE")); phone != "" {
			h.addLocked(phone, os.Getenv("CX_PASSWORD"))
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

func (h *Hub) addLocked(phone, password string) *Account {
	if a, ok := h.accounts[phone]; ok {
		a.setPassword(password)
		return a
	}
	a := newAccount(phone, password)
	h.accounts[phone] = a
	h.order = append(h.order, phone)
	return a
}

// Add inserts (or updates) an account and persists the list.
func (h *Hub) Add(phone, password string) *Account {
	h.mu.Lock()
	a := h.addLocked(phone, password)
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
	}
	return s
}

// Jobs returns snapshots from every account, newest first. The list endpoint
// only carries the most recent log lines; the per-job endpoint returns the
// full log. This keeps a 1.5s poll small even after long runs.
func (h *Hub) Jobs() []cx.JobSnapshot {
	var out []cx.JobSnapshot
	for _, a := range h.List() {
		out = append(out, a.manager.List()...)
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

// LoginAll starts a background login for every account. Failures are kept on
// the account and shown in the dashboard instead of blocking startup.
func (h *Hub) LoginAll() {
	for _, a := range h.List() {
		go func(a *Account) {
			if _, err := a.login(true); err != nil {
				log.Printf("账号 %s 登录失败: %v", a.Phone, err)
			}
		}(a)
	}
}

func (h *Hub) save() error {
	h.mu.RLock()
	list := make([]storedAccount, 0, len(h.order))
	for _, id := range h.order {
		if a, ok := h.accounts[id]; ok {
			phone, password := a.creds()
			list = append(list, storedAccount{Phone: phone, Password: password})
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
