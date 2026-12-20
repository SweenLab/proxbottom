package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/manager"
)

func TestFoundationRoutes(t *testing.T) {
	tmp := t.TempDir()
	web := filepath.Join(tmp, "web")
	if err := os.Mkdir(web, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("ProxBottom"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(context.Background(), filepath.Join(tmp, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := New(db, web, manager.Manager{Store: hosts.Store{DB: db, DataDir: tmp}}, "fixture-admin-password", false)
	cases := []struct {
		method, path string
		code         int
		contains     string
	}{
		{"GET", "/api/health", http.StatusOK, `"database":"ready"`},
		{"GET", "/", http.StatusOK, "ProxBottom"},
		{"POST", "/", http.StatusMethodNotAllowed, "method not allowed"},
		{"GET", "/api/hosts", http.StatusUnauthorized, "Sign in required"},
		{"POST", "/api/health", http.StatusNotFound, "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("got %d %q", w.Code, w.Body.String())
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing security header")
			}
		})
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"database":"unavailable"`) {
		t.Fatalf("expected degraded health, got %d %q", w.Code, w.Body.String())
	}
}

func TestAdminPasswordMinimum(t *testing.T) {
	for _, test := range []struct {
		name       string
		password   string
		allowShort bool
		status     int
		message    string
	}{
		{"default rejects six", "abc123", false, http.StatusServiceUnavailable, "minimum 12 characters"},
		{"default allows twelve", "abc123def456", false, http.StatusOK, `"token"`},
		{"test rejects five", "abc12", true, http.StatusServiceUnavailable, "minimum 6 characters"},
		{"test allows six", "abc123", true, http.StatusOK, `"token"`},
		{"test rejects blank", "", true, http.StatusServiceUnavailable, "minimum 6 characters"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newAuth(test.password, test.allowShort)
			r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"`+test.password+`"}`))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			a.login(w, r)
			if w.Code != test.status || !strings.Contains(w.Body.String(), test.message) {
				t.Fatalf("got %d %q", w.Code, w.Body.String())
			}
		})
	}
}
