package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SweenLab/dockbottom/internal/database"
	"github.com/SweenLab/dockbottom/internal/hosts"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

const hostUsage = `DockBottom host administration (local operator only):
  host add --name NAME --address HOST --user USER --fingerprint SHA256:... [--port 22] [--auth key|password]
  host list
  host public-key --name NAME
  host discover --name NAME
  host set-compose --name NAME --project PROJECT --working-dir /path --file /path/compose.yaml [--file /path/override.yaml] [--env-file /path/.env] [--env-context-known]

Password authentication prompts privately. Key authentication prints only the public key.
Verify the SSH host fingerprint independently before enrollment. Discovery never updates containers.
`

type repeatFlag []string

func (r *repeatFlag) String() string         { return strings.Join(*r, ",") }
func (r *repeatFlag) Set(value string) error { *r = append(*r, value); return nil }

func runHosts(ctx context.Context, dataDir string, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Print(hostUsage)
		return nil
	}
	if !map[string]bool{"add": true, "list": true, "public-key": true, "discover": true, "set-compose": true}[args[0]] {
		return errors.New("unknown host command; run 'host --help'")
	}
	db, err := database.Open(ctx, filepath.Join(dataDir, "dockbottom.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	store := hosts.Store{DB: db, DataDir: dataDir}
	f := flag.NewFlagSet("host "+args[0], flag.ContinueOnError)
	f.Usage = func() { fmt.Fprint(os.Stderr, hostUsage) }
	name := f.String("name", "", "host name")
	writeJSON := func(v any) error {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	parse := func() error {
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 {
			return errors.New("unexpected positional argument")
		}
		return nil
	}
	switch args[0] {
	case "add":
		address := f.String("address", "", "SSH address")
		port := f.Int("port", 22, "SSH port")
		user := f.String("user", "", "SSH username")
		pin := f.String("fingerprint", "", "trusted SSH SHA256 host fingerprint")
		auth := f.String("auth", "key", "key or password")
		if err := parse(); err != nil {
			return err
		}
		h := hosts.Host{Name: *name, Address: *address, Port: *port, Username: *user, Fingerprint: *pin, Auth: *auth}
		if err := h.Validate(); err != nil {
			return err
		}
		var password []byte
		if h.Auth == "password" {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return errors.New("password enrollment requires an interactive terminal; do not pass passwords as arguments")
			}
			fmt.Fprint(os.Stderr, "SSH password (hidden): ")
			password, err = term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return errors.New("could not read password")
			}
			defer clear(password)
		}
		public, err := store.Add(ctx, h, password)
		if err != nil {
			return err
		}
		if public != "" {
			fmt.Println("Install this public key on the approved SSH account:")
			fmt.Println(public)
		} else {
			fmt.Println("Password credential enrolled. No remote connection has been made.")
		}
		return nil
	case "list":
		if err := parse(); err != nil {
			return err
		}
		all, err := store.List(ctx)
		if err != nil {
			return err
		}
		return writeJSON(all)
	case "set-compose":
		project := f.String("project", "", "Compose project name")
		dir := f.String("working-dir", "", "absolute working directory")
		known := f.Bool("env-context-known", false, "operator confirms the complete environment-file context")
		var files, envFiles repeatFlag
		f.Var(&files, "file", "absolute Compose file (repeat in order)")
		f.Var(&envFiles, "env-file", "absolute environment file (repeat in order)")
		if err := parse(); err != nil {
			return err
		}
		h, err := store.Get(ctx, *name)
		if err != nil {
			return err
		}
		config := hosts.ComposeContext{WorkingDir: *dir, ConfigFiles: files, EnvFiles: envFiles, EnvContextKnown: *known}
		if err := store.SetOverride(ctx, h, *project, config); err != nil {
			return err
		}
		fmt.Println("Manual Compose path saved; remote files have not been changed or verified.")
		return nil
	case "public-key", "discover":
		if err := parse(); err != nil {
			return err
		}
		h, err := store.Get(ctx, *name)
		if err != nil {
			return err
		}
		if args[0] == "public-key" {
			signer, err := store.Signer(h)
			if err != nil {
				return err
			}
			fmt.Print(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			return nil
		}
		auth, err := store.AuthMethod(h)
		if err != nil {
			return err
		}
		overrides, err := store.Overrides(ctx, h)
		if err != nil {
			return err
		}
		inventory, err := hosts.Discover(ctx, h, auth, overrides)
		if err != nil {
			return err
		}
		return writeJSON(inventory)
	}
	return errors.New("unknown host command")
}
