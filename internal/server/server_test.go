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
	handler := New(db, web, manager.Manager{Store: hosts.Store{DB: db, DataDir: tmp}}, "fixture-admin-password")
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
