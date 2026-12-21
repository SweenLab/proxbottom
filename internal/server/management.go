package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/manager"
	"golang.org/x/crypto/ssh"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type authState struct {
	mu           sync.Mutex
	configured   bool
	minimum      int
	hash         [32]byte
	tokens       map[[32]byte]time.Time
	failures     int
	blockedUntil time.Time
}

// MinAdminPasswordLength preserves the production default unless the operator
// explicitly enables short passwords for isolated testing.
func MinAdminPasswordLength(allowShort bool) int {
	if allowShort {
		return 6
	}
	return 12
}

func newAuth(password string, allowShort bool) *authState {
	minimum := MinAdminPasswordLength(allowShort)
	return &authState{configured: len(password) >= minimum, minimum: minimum, hash: sha256.Sum256([]byte(password)), tokens: map[[32]byte]time.Time{}}
}
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	return decodeLimit(w, r, out, 64<<10)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, out any, limit int64) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "use application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		fail(w, 400, "invalid request")
		return false
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		fail(w, 400, "invalid request")
		return false
	}
	return true
}
func tokenHash(r *http.Request) [32]byte {
	return sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
}
func (a *authState) login(w http.ResponseWriter, r *http.Request) {
	if !a.configured {
		fail(w, 503, fmt.Sprintf("Set PROXBOTTOM_ADMIN_PASSWORD (minimum %d characters) and restart ProxBottom.", a.minimum))
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.Before(a.blockedUntil) {
		fail(w, 429, "Too many failed logins. Wait one minute.")
		return
	}
	h := sha256.Sum256([]byte(input.Password))
	if subtle.ConstantTimeCompare(h[:], a.hash[:]) != 1 {
		a.failures++
		if a.failures >= 5 {
			a.blockedUntil = now.Add(time.Minute)
			a.failures = 0
		}
		fail(w, 401, "Incorrect password")
		return
	}
	a.failures = 0
	for k, v := range a.tokens {
		if now.After(v) {
			delete(a.tokens, k)
		}
	}
	if len(a.tokens) >= 64 {
		fail(w, 429, "Too many active sessions")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		fail(w, 500, "could not create session")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	a.tokens[sha256.Sum256([]byte(token))] = now.Add(12 * time.Hour)
	writeJSON(w, 200, map[string]string{"token": token})
}
func (a *authState) require(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.configured {
			fail(w, 503, "ProxBottom admin password is not configured")
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			fail(w, 401, "Sign in required")
			return
		}
		a.mu.Lock()
		expiry, ok := a.tokens[tokenHash(r)]
		a.mu.Unlock()
		if !ok || time.Now().After(expiry) {
			fail(w, 401, "Sign in required")
			return
		}
		handler(w, r)
	}
}

func registerManagement(mux *http.ServeMux, m manager.Manager, password string, allowShort bool) {
	a := newAuth(password, allowShort)
	register := func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, a.require(handler)) }
	registerPVE(register, m.Store)
	mux.HandleFunc("POST /api/login", a.login)
	register("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		delete(a.tokens, tokenHash(r))
		a.mu.Unlock()
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	register("GET /api/hosts", func(w http.ResponseWriter, r *http.Request) {
		all, err := m.Store.List(r.Context())
		if err != nil {
			fail(w, 500, "could not load hosts")
			return
		}
		writeJSON(w, 200, all)
	})
	register("POST /api/hosts/probe", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address string `json:"address"`
			Port    int    `json:"port"`
		}
		if !decode(w, r, &in) {
			return
		}
		fp, kind, err := hosts.ObserveFingerprint(r.Context(), in.Address, in.Port)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"fingerprint": fp, "key_type": kind})
	})
	register("POST /api/hosts", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			hosts.Host
			Password string `json:"password"`
			Verified bool   `json:"verified"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Verified {
			fail(w, 400, "Verify the SSH fingerprint before connecting")
			return
		}
		pw := []byte(in.Password)
		defer clear(pw)
		public, err := m.Store.Add(r.Context(), in.Host, pw)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 201, map[string]string{"public_key": public})
	})
	withHost := func(handler func(http.ResponseWriter, *http.Request, hosts.Host)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h, err := m.Store.Get(r.Context(), r.PathValue("name"))
			if err != nil {
				fail(w, 404, "host not found")
				return
			}
			handler(w, r, h)
		}
	}
	registerStackFiles(register, withHost, m.Store)
	register("GET /api/hosts/{name}/containers/{id}/logs", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		auth, err := m.Store.AuthMethod(h)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		logs, err := hosts.ContainerLogs(r.Context(), h, auth, r.PathValue("id"))
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]string{"logs": logs})
	}))
	register("GET /api/hosts/{name}/containers/{id}/stats", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		auth, err := m.Store.AuthMethod(h)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		stats, err := hosts.ReadContainerStats(r.Context(), h, auth, r.PathValue("id"))
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, stats)
	}))
	register("GET /api/hosts/{name}/public-key", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		signer, err := m.Store.Signer(h)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"public_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))})
	}))
	register("DELETE /api/hosts/{name}", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		if err := m.Store.Remove(r.Context(), h); err != nil {
			fail(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	register("GET /api/hosts/{name}/inventory", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		auth, err := m.Store.AuthMethod(h)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		overrides, err := m.Store.Overrides(r.Context(), h)
		if err != nil {
			fail(w, 500, "could not read saved configuration")
			return
		}
		inv, err := hosts.Discover(r.Context(), h, auth, overrides)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, inv)
	}))
	register("PUT /api/hosts/{name}/projects/{project}/context", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		var c hosts.ComposeContext
		if !decode(w, r, &c) {
			return
		}
		if !c.EnvContextKnown {
			fail(w, 400, "Confirm the complete Compose invocation, including environment and profiles")
			return
		}
		if err := m.Store.SetOverride(r.Context(), h, r.PathValue("project"), c); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	register("POST /api/hosts/{name}/projects/{project}/update", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		var in struct {
			Confirmed bool `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "Confirm the update first")
			return
		}
		id, err := m.Queue(r.Context(), h, r.PathValue("project"))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		writeJSON(w, 202, map[string]int64{"job_id": id})
	}))
	register("POST /api/hosts/{name}/operations", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		var in struct {
			hosts.Operation
			Project   string `json:"project"`
			Confirmed bool   `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "Confirm the operation first")
			return
		}
		id, err := m.QueueOperation(r.Context(), h, in.Project, in.Operation)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		writeJSON(w, 202, map[string]int64{"job_id": id})
	}))
	register("PUT /api/hosts/{name}/projects/{project}/schedule", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		var in struct {
			Enabled   *bool    `json:"enabled"`
			Mode      string   `json:"mode"`
			Weekdays  []int    `json:"weekdays"`
			Times     []string `json:"times"`
			Confirmed bool     `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			fail(w, 400, "Choose whether to enable the calendar schedule; refresh the page if needed")
			return
		}
		var rule *manager.CalendarRule
		if *in.Enabled {
			if !in.Confirmed {
				fail(w, 400, "Confirm scheduled updates first")
				return
			}
			rule = &manager.CalendarRule{Mode: in.Mode, Weekdays: in.Weekdays, Times: in.Times}
		}
		if err := m.SetSchedule(r.Context(), h, r.PathValue("project"), rule); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	register("GET /api/schedule-timezone", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"timezone": m.ScheduleTimezone()})
	})
	register("GET /api/schedules", func(w http.ResponseWriter, r *http.Request) {
		rows, err := m.Schedules(r.Context())
		if err != nil {
			fail(w, 500, "could not load schedules")
			return
		}
		writeJSON(w, 200, rows)
	})
	register("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		rows, err := m.Jobs(r.Context())
		if err != nil {
			fail(w, 500, "could not load activity")
			return
		}
		writeJSON(w, 200, rows)
	})
}
