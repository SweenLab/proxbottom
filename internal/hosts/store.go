// Package hosts stores enrollment metadata and performs read-only Docker discovery.
package hosts

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

type Host struct {
	ID          string `json:"-"`
	Name        string `json:"name"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Fingerprint string `json:"fingerprint"`
	Auth        string `json:"auth"`
}

type Store struct {
	DB      *sql.DB
	DataDir string
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
var keyIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validAddress(address string) bool {
	if net.ParseIP(address) != nil {
		return true
	}
	if len(address) == 0 || len(address) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(address, "."), ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (h Host) Validate() error {
	if !namePattern.MatchString(h.Name) || !namePattern.MatchString(h.Username) || !validAddress(h.Address) || h.Port < 1 || h.Port > 65535 {
		return errors.New("invalid host name, SSH address, port or username")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(h.Fingerprint, "SHA256:"))
	if !strings.HasPrefix(h.Fingerprint, "SHA256:") || err != nil || len(raw) != 32 || h.Fingerprint != "SHA256:"+base64.RawStdEncoding.EncodeToString(raw) {
		return errors.New("a trusted OpenSSH SHA256 host key fingerprint is required")
	}
	return nil
}

// Add generates an independent Ed25519 credential or stores a supplied password.
// No network connection is made.
func (s Store) Add(ctx context.Context, h Host, password []byte) (string, error) {
	if err := h.Validate(); err != nil {
		return "", err
	}
	if h.Auth != "key" && h.Auth != "password" {
		return "", errors.New("choose key or password authentication")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	h.ID = hex.EncodeToString(id[:])
	var secret []byte
	var public string
	if h.Auth == "key" {
		if len(password) != 0 {
			return "", errors.New("password is not used for key authentication")
		}
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		block, err := ssh.MarshalPrivateKey(private, "proxbottom")
		if err != nil {
			return "", err
		}
		secret = pem.EncodeToMemory(block)
		defer clear(secret)
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			return "", err
		}
		public = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	} else {
		if len(password) == 0 || len(password) > 4096 {
			return "", errors.New("provide a non-empty SSH password (maximum 4096 bytes)")
		}
		secret = password
	}
	filename, err := s.writeSecret(h, secret)
	if err != nil {
		return "", err
	}
	if _, err := s.DB.ExecContext(ctx, "INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES (?,?,?,?,?,?,?)", h.ID, h.Name, h.Address, h.Port, h.Username, h.Fingerprint, h.Auth); err != nil {
		_ = os.Remove(filename)
		return "", errors.New("could not enroll host (name or connection may already exist)")
	}
	return public, nil
}

func (s Store) Get(ctx context.Context, name string) (Host, error) {
	var h Host
	err := s.DB.QueryRowContext(ctx, "SELECT id,name,address,port,username,fingerprint,auth FROM hosts WHERE name=?", name).Scan(&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.Fingerprint, &h.Auth)
	if errors.Is(err, sql.ErrNoRows) {
		return h, errors.New("host not found")
	}
	return h, err
}

func (s Store) List(ctx context.Context) ([]Host, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,name,address,port,username,fingerprint,auth FROM hosts ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Host{}
	for rows.Next() {
		var h Host
		if err = rows.Scan(&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.Fingerprint, &h.Auth); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s Store) Signer(h Host) (ssh.Signer, error) {
	if h.Auth != "key" {
		return nil, errors.New("host uses password authentication")
	}
	key, err := s.readSecret(h)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, errors.New("could not parse SSH credential")
	}
	return signer, nil
}

func (s Store) AuthMethod(h Host) (ssh.AuthMethod, error) {
	switch h.Auth {
	case "key":
		signer, err := s.Signer(h)
		if err != nil {
			return nil, err
		}
		return ssh.PublicKeys(signer), nil
	case "password":
		secret, err := s.readSecret(h)
		if err != nil {
			return nil, err
		}
		defer clear(secret)
		return ssh.Password(string(secret)), nil
	default:
		return nil, errors.New("unsupported SSH authentication method")
	}
}

func (s Store) secretDir(create bool) (string, error) {
	dir := filepath.Join(s.DataDir, "ssh")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("SSH credential directory is unavailable or not private (0700)")
	}
	return dir, nil
}

func readPrivateFile(filename string, max int64) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > max {
		return nil, errors.New("credential file must be private and regular")
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, errors.New("could not safely read credential file")
	}
	return b, nil
}

func (s Store) SetOverride(ctx context.Context, h Host, project string, config ComposeContext) error {
	if !projectPattern.MatchString(project) || !config.Valid() {
		return errors.New("provide a valid Compose project name, absolute working directory and ordered absolute file paths")
	}
	config.Source = "manual"
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM update_jobs WHERE host_id=? AND project=? AND status IN ('queued','running')", h.ID, project).Scan(&active); err != nil {
		return err
	}
	if active != 0 {
		return errors.New("wait for the active update to finish before editing the context")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO compose_overrides(host_id,project,config) VALUES (?,?,?) ON CONFLICT(host_id,project) DO UPDATE SET config=excluded.config", h.ID, project, string(data)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM schedules WHERE host_id=? AND project=?", h.ID, project); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) Overrides(ctx context.Context, h Host) (map[string]ComposeContext, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT project,config FROM compose_overrides WHERE host_id=?", h.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ComposeContext{}
	for rows.Next() {
		var name, raw string
		var config ComposeContext
		if err = rows.Scan(&name, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &config); err != nil || !config.Valid() {
			return nil, fmt.Errorf("invalid stored Compose override for %s", name)
		}
		out[name] = config
	}
	return out, rows.Err()
}

func (s Store) ByID(ctx context.Context, id string) (Host, error) {
	var h Host
	err := s.DB.QueryRowContext(ctx, "SELECT id,name,address,port,username,fingerprint,auth FROM hosts WHERE id=?", id).Scan(&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.Fingerprint, &h.Auth)
	return h, err
}

// Remove deletes the local enrollment, including completed activity and
// dependent schedules, overrides and links. Never interrupt an active job.
// A single transaction serializes this with the scheduler and file saves.
func (s Store) Remove(ctx context.Context, h Host) error {
	if !keyIDPattern.MatchString(h.ID) {
		return errors.New("invalid host enrollment")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("could not remove host")
	}
	defer tx.Rollback()
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM update_jobs WHERE host_id=? AND status IN ('queued','running'))", h.ID).Scan(&active); err != nil {
		return errors.New("could not check active updates")
	}
	if active != 0 {
		return errors.New("Wait for queued or running updates to finish before removing this host.")
	}
	// The foreign key on update_jobs intentionally restricts host deletion.
	// Only the selected enrollment's completed history is removed.
	if _, err = tx.ExecContext(ctx, "DELETE FROM update_jobs WHERE host_id=?", h.ID); err != nil {
		return errors.New("could not remove update history")
	}
	r, err := tx.ExecContext(ctx, "DELETE FROM hosts WHERE id=?", h.ID)
	if err != nil {
		return errors.New("could not remove host")
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.New("host enrollment changed; refresh and try again")
	}
	if err = tx.Commit(); err != nil {
		return errors.New("could not save host removal")
	}
	// Deleting the enrollment makes its independently encrypted credential
	// unusable by the app. Remove the corresponding secret file afterward.
	_ = os.Remove(filepath.Join(s.DataDir, "ssh", h.ID+".enc"))
	return nil
}
