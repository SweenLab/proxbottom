package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/SweenLab/proxbottom/internal/hosts"
	"golang.org/x/crypto/ssh"
)

func editableContext(ctx context.Context, store hosts.Store, h hosts.Host, project string) (hosts.ComposeContext, ssh.AuthMethod, error) {
	auth, err := store.AuthMethod(h)
	if err != nil {
		return hosts.ComposeContext{}, nil, err
	}
	overrides, err := store.Overrides(ctx, h)
	if err != nil {
		return hosts.ComposeContext{}, nil, errors.New("could not read stored configuration")
	}
	inv, err := hosts.Discover(ctx, h, auth, overrides)
	if err != nil {
		return hosts.ComposeContext{}, nil, err
	}
	for _, s := range inv.Stacks {
		if s.Project == project && s.Context != nil && s.Context.Valid() {
			return *s.Context, auth, nil
		}
	}
	return hosts.ComposeContext{}, nil, errors.New("no consistent Compose path found; configure the stack first")
}

// SQLite uses a single connection. Hold it only during a bounded write to
// serialize against job/schedule mutations and context changes. Refuse writes
// during any active host job or configured host schedule (files can be shared).
func saveGuard(ctx context.Context, tx *sql.Tx, h hosts.Host, project string, c hosts.ComposeContext) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM hosts WHERE id=?", h.ID).Scan(&count); err != nil || count != 1 {
		return errors.New("host enrollment changed; reload the stack")
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM update_jobs WHERE host_id=? AND status IN ('queued','running')", h.ID).Scan(&count); err != nil {
		return errors.New("could not check pending updates")
	}
	if count != 0 {
		return errors.New("wait for active updates on this host to finish before saving")
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM schedules WHERE host_id=?", h.ID).Scan(&count); err != nil {
		return errors.New("could not check update schedules")
	}
	if count != 0 {
		return errors.New("disable automatic update schedules on this host before saving; files may be shared across stacks")
	}
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT config FROM compose_overrides WHERE host_id=? AND project=?", h.ID, project).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) && c.Source == "discovered" {
		return nil
	}
	if err != nil {
		return errors.New("Compose context changed; reload the stack")
	}
	data, err := json.Marshal(c)
	if err != nil || raw != string(data) {
		return errors.New("Compose context changed; reload the stack")
	}
	return nil
}

func registerStackFiles(register func(string, http.HandlerFunc), withHost func(func(http.ResponseWriter, *http.Request, hosts.Host)) http.HandlerFunc, store hosts.Store) {
	base := "/api/hosts/{name}/projects/{project}"
	register("GET "+base+"/files", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		c, _, err := editableContext(r.Context(), store, h, r.PathValue("project"))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"files": hosts.StackFiles(c), "working_dir": c.WorkingDir})
	}))
	register("GET "+base+"/file", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		c, auth, err := editableContext(r.Context(), store, h, r.PathValue("project"))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		file, err := hosts.ReadStackFile(r.Context(), h, auth, c, r.URL.Query().Get("path"))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, file)
	}))
	register("PUT "+base+"/file", withHost(func(w http.ResponseWriter, r *http.Request, h hosts.Host) {
		var in struct {
			Path      string `json:"path"`
			Content   string `json:"content"`
			Revision  string `json:"revision"`
			Confirmed bool   `json:"confirmed"`
		}
		if !decodeLimit(w, r, &in, 2<<20) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "confirm the file save first")
			return
		}
		project := r.PathValue("project")
		c, auth, err := editableContext(r.Context(), store, h, project)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		// The bounded context includes the transaction and remote save.
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		tx, err := store.DB.BeginTx(ctx, nil)
		if err != nil {
			fail(w, 503, "could not acquire file editing lock")
			return
		}
		defer tx.Rollback()
		if err := saveGuard(ctx, tx, h, project, c); err != nil {
			fail(w, 409, err.Error())
			return
		}
		file, err := hosts.SaveStackFile(ctx, h, auth, c, in.Path, in.Revision, in.Content)
		if err != nil {
			status := 400
			if errors.Is(err, hosts.ErrFileConflict) {
				status = 409
			}
			fail(w, status, err.Error())
			return
		}
		writeJSON(w, 200, file)
	}))
}
