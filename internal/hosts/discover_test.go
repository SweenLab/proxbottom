package hosts

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"text/template"

	"github.com/SweenLab/proxbottom/internal/database"
	"golang.org/x/crypto/ssh"
)

func randomSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// The fixture is a real SSH server on loopback. It accepts either authentication
// method, but handles only an explicitly allowed discovery command.
func sshFixture(t *testing.T, serverKey ssh.Signer, userKey ssh.PublicKey, password []byte, respond func(string) ([]byte, error)) (Host, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	return sshStreamFixture(t, serverKey, userKey, password, func(cmd string, _ io.Reader) ([]byte, uint32) {
		out, err := respond(cmd)
		if err != nil {
			return out, 1
		}
		return out, 0
	})
}

func sshStreamFixture(t *testing.T, serverKey ssh.Signer, userKey ssh.PublicKey, password []byte, respond func(string, io.Reader) ([]byte, uint32)) (Host, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	connections, commands := &atomic.Int32{}, &atomic.Int32{}
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			connections.Add(1)
			if m.User() == "tester" && userKey != nil && bytes.Equal(k.Marshal(), userKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			connections.Add(1)
			if m.User() == "tester" && len(password) > 0 && bytes.Equal(p, password) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	config.AddHostKey(serverKey)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				conn, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					if channel.ChannelType() != "session" {
						_ = channel.Reject(ssh.UnknownChannelType, "not allowed")
						continue
					}
					ch, reqs, err := channel.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range reqs {
							var payload struct{ Command string }
							if req.Type != "exec" || ssh.Unmarshal(req.Payload, &payload) != nil {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							commands.Add(1)
							out, status := respond(payload.Command, ch)
							_, _ = ch.Write(out)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
							return
						}
					}()
				}
			}()
		}
	}()
	return Host{Name: "fixture", Address: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "tester", Fingerprint: ssh.FingerprintSHA256(serverKey.PublicKey()), Auth: "key"}, connections, commands
}

func TestSSHDiscovery(t *testing.T) {
	ctx := context.Background()
	id1, id2, id3 := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	key := randomSigner(t)
	serverKey := randomSigner(t)
	response := func(cmd string) ([]byte, error) {
		if cmd == listCommand {
			return []byte(id1 + "\n" + id2 + "\n" + id3 + "\n"), nil
		}
		if cmd != inspectCommand+" "+id1+" "+id2+" "+id3 {
			return nil, errors.New("unexpected remote command")
		}
		var out bytes.Buffer
		for i, id := range []string{id1, id2, id3} {
			row := map[string]any{"id": id, "name": fmt.Sprintf("/container%d", i), "image": "example:latest", "state": "running", "health": "healthy"}
			if i < 2 {
				row["project"] = "example"
				row["service"] = fmt.Sprintf("service%d", i)
				row["working_dir"] = "/opt/example"
				row["config_files"] = "/opt/example/compose.yaml,/opt/example/override.yaml"
				row["environment_file"] = "/opt/example/custom.env"
			}
			if err := json.NewEncoder(&out).Encode(row); err != nil {
				return nil, err
			}
		}
		return out.Bytes(), nil
	}
	password := []byte("fixture-only-password")
	h, auths, commands := sshFixture(t, serverKey, key.PublicKey(), password, response)
	inv, err := Discover(ctx, h, ssh.PublicKeys(key), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Stacks) != 1 || len(inv.Stacks[0].Containers) != 2 || len(inv.Standalone) != 1 {
		t.Fatalf("wrong grouping: %+v", inv)
	}
	stack := inv.Stacks[0]
	if stack.Context == nil || len(stack.Context.ConfigFiles) != 2 || stack.Context.ConfigFiles[1] != "/opt/example/override.yaml" || !stack.Context.EnvContextKnown || stack.Context.EnvFiles[0] != "/opt/example/custom.env" {
		t.Fatalf("compose context lost: %+v", stack)
	}
	if commands.Load() != 2 {
		t.Fatalf("expected exactly two inspection commands; got %d", commands.Load())
	}
	h.Auth = "password"
	if _, err := Discover(ctx, h, ssh.Password(string(password)), nil); err != nil {
		t.Fatal(err)
	}
	if commands.Load() != 4 {
		t.Fatal("password connection didn't discover")
	}
	before := auths.Load()
	h.Fingerprint = ssh.FingerprintSHA256(randomSigner(t).PublicKey())
	if _, err := Discover(ctx, h, ssh.Password(string(password)), nil); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("pin error: %v", err)
	}
	if auths.Load() != before || commands.Load() != 4 {
		t.Fatal("wrong pin reached authentication or issued a command")
	}
	h.Fingerprint = ssh.FingerprintSHA256(serverKey.PublicKey())
	if _, err := Discover(ctx, h, ssh.Password("wrong"), nil); err == nil || commands.Load() != 4 {
		t.Fatal("wrong password reached commands")
	}
}

func TestInspectTemplateWithoutHealthOrLabels(t *testing.T) {
	raw := strings.TrimSuffix(strings.TrimPrefix(inspectCommand, "docker inspect --type container --format '"), "'")
	tmpl, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}}).Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = tmpl.Execute(&out, map[string]any{
		"Id": strings.Repeat("a", 64), "Name": "/test", "NetworkSettings": map[string]any{"Ports": map[string]any{"80/tcp": []map[string]string{{"HostIp": "0.0.0.0", "HostPort": "8080"}}}}, "Config": map[string]any{"Image": "alpine:3.23", "Labels": nil}, "State": map[string]any{"Status": "running"},
	}); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) {
		t.Fatal("template did not produce valid JSON")
	}
}

func TestRejectUntrustedContainerID(t *testing.T) {
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if cmd == listCommand {
			return []byte("abc; echo nope"), nil
		}
		return nil, errors.New("unexpected command")
	})
	if _, err := Discover(context.Background(), h, ssh.PublicKeys(key), nil); err == nil || calls.Load() != 1 {
		t.Fatal("invalid ID was not rejected before inspect")
	}
}

func TestAmbiguousContextsAndManualFallback(t *testing.T) {
	c1 := Container{Project: "managed", Service: "web", WorkingDir: "/opt/app", ConfigFiles: "/opt/app/compose.yaml"}
	c2 := Container{Project: "managed", Service: "db", WorkingDir: "/opt/other", ConfigFiles: "/opt/other/compose.yaml"}
	inv := group("fixture", []Container{c1, c2}, nil)
	if inv.Stacks[0].Context != nil || inv.Stacks[0].Warning == "" {
		t.Fatal("inconsistent contexts should require manual selection")
	}
	manual := ComposeContext{Source: "manual", WorkingDir: "/opt/app", ConfigFiles: []string{"/opt/app/compose.yaml", "/opt/app/compose.override.yaml"}, EnvContextKnown: true}
	inv = group("fixture", []Container{c1, c2}, map[string]ComposeContext{"managed": manual, "stopped": manual})
	if len(inv.Stacks) != 2 || inv.Stacks[0].Context.Source != "manual" || len(inv.Stacks[1].Containers) != 0 {
		t.Fatal("manual project context not retained")
	}
	inv = group("fixture", []Container{c1}, nil)
	if inv.Stacks[0].Context == nil || inv.Stacks[0].Context.EnvContextKnown {
		t.Fatal("must not infer missing environment context")
	}
}

func TestCredentialPersistence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := Store{DB: db, DataDir: dir}
	h := Host{Name: "key-host", Address: "example.invalid", Port: 22, Username: "tester", Fingerprint: ssh.FingerprintSHA256(randomSigner(t).PublicKey()), Auth: "key"}
	pub, err := s.Add(ctx, h, nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err = s.Get(ctx, h.Name)
	if err != nil {
		t.Fatal(err)
	}
	passwordHost := h
	passwordHost.Name = "password-host"
	passwordHost.Port = 2222
	passwordHost.Auth = "password"
	password := []byte("fixture-password-not-a-real-secret")
	if _, err = s.Add(ctx, passwordHost, password); err != nil {
		t.Fatal(err)
	}
	passwordHost, err = s.Get(ctx, passwordHost.Name)
	if err != nil {
		t.Fatal(err)
	}
	cfg := ComposeContext{WorkingDir: "/opt/test", ConfigFiles: []string{"/opt/test/compose.yaml"}}
	if err = s.SetOverride(ctx, h, "test", cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Add(ctx, h, nil); err == nil {
		t.Fatal("duplicate enrollment accepted")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = database.Open(ctx, filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.DB = db
	signer, err := s.Signer(h)
	if err != nil || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) != pub {
		t.Fatal("key didn't persist")
	}
	got, err := s.readSecret(passwordHost)
	if err != nil || !bytes.Equal(got, password) {
		t.Fatal("password didn't persist")
	}
	for _, id := range []string{h.ID, passwordHost.ID} {
		file := filepath.Join(dir, "ssh", id+".enc")
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("credential is not private")
		}
		content, err := os.ReadFile(file)
		if err != nil || bytes.Contains(content, password) || bytes.Contains(content, []byte("PRIVATE KEY")) {
			t.Fatal("credential is not encrypted")
		}
	}
	entry, err := s.Overrides(ctx, h)
	if err != nil || entry["test"].Source != "manual" {
		t.Fatal("override not retained")
	}
	file := filepath.Join(dir, "ssh", passwordHost.ID+".enc")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	content[len(content)-1] ^= 1
	if err = os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.readSecret(passwordHost); err == nil {
		t.Fatal("tampered credential was accepted")
	}
}

// Opt-in integration check only on an isolated CI Docker engine. This runs the
// exact Docker inspection templates against actual Compose-generated labels.
// It never uses the developer's or user's Docker engine by default.
func TestRealDockerComposeLabels(t *testing.T) {
	if os.Getenv("PROXBOTTOM_TEST_DOCKER") != "1" {
		t.Skip("isolated CI engine only")
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "compose.yaml")
	second := filepath.Join(dir, "override.yaml")
	envfile := filepath.Join(dir, "test.env")
	for file, content := range map[string]string{
		first:   "services:\n  demo:\n    image: alpine:3.23\n    command: [\"sleep\", \"300\"]\n",
		second:  "services:\n  demo:\n    labels:\n      test.fixture: \"yes\"\n",
		envfile: "FIXTURE=1\n",
	} {
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	project := "proxbottom-ci-fixture"
	args := []string{"compose", "--project-name", project, "--env-file", envfile, "-f", first, "-f", second}
	t.Cleanup(func() {
		_ = exec.Command("docker", append(append([]string{}, args...), "down")...).Run()
	})
	cmd := exec.Command("docker", append(append([]string{}, args...), "up", "-d")...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture setup: %v: %s", err, out)
	}
	c := ComposeContext{WorkingDir: dir, ConfigFiles: []string{first, second}, EnvFiles: []string{envfile}, EnvContextKnown: true, Source: "manual"}
	prefix, err := composePrefix(project, c)
	if err != nil {
		t.Fatal(err)
	}
	key := randomSigner(t)
	h, _, _ := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(command string) ([]byte, error) {
		if command != listCommand && !strings.HasPrefix(command, inspectCommand+" ") && command != prefix+" config --quiet" && command != prefix+" pull --policy always" && command != prefix+" up -d --no-build --pull never --wait --wait-timeout 120" && command != prefix+" up -d --wait --wait-timeout 120" && command != prefix+" stop" && command != prefix+" start" && command != prefix+" restart" && command != prefix+" down" {
			return nil, errors.New("not permitted")
		}
		out, err := exec.Command("sh", "-c", command).Output()
		if e, ok := err.(*exec.ExitError); ok {
			t.Logf("isolated fixture command failed: %s", e.Stderr)
		}
		return out, err
	})
	inv, err := Discover(context.Background(), h, ssh.PublicKeys(key), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, stack := range inv.Stacks {
		if stack.Project == project {
			if stack.Context == nil || len(stack.Context.ConfigFiles) != 2 || stack.Context.ConfigFiles[0] != first || stack.Context.ConfigFiles[1] != second || stack.Context.WorkingDir != dir {
				t.Fatalf("actual Compose metadata wrong: %+v", stack)
			}
			old := stack.Containers[0].ID
			if err := os.WriteFile(second, []byte("services:\n  demo:\n    labels:\n      test.fixture: updated\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := Update(context.Background(), h, ssh.PublicKeys(key), project, c, func(stage UpdateStage) { t.Log(stage.Label) }); err != nil {
				t.Fatal(err)
			}
			after, err := Discover(context.Background(), h, ssh.PublicKeys(key), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, current := range after.Stacks {
				if current.Project == project && len(current.Containers) == 1 {
					if current.Containers[0].ID == old || current.Containers[0].State != "running" {
						t.Fatal("expected a recreated running container")
					}
					id := current.Containers[0].ID
					out, err := exec.Command("docker", "inspect", "--format", "{{index .Config.Labels \"test.fixture\"}}", id).Output()
					if err != nil || strings.TrimSpace(string(out)) != "updated" {
						t.Fatalf("expected changed label: %s %v", out, err)
					}
					for _, action := range []string{"stop", "start", "restart", "down", "up"} {
						if err := Operate(context.Background(), h, ssh.PublicKeys(key), project, c, Operation{Action: action}, func(stage UpdateStage) { t.Log(stage.Label) }); err != nil {
							t.Fatalf("real Compose %s: %v", action, err)
						}
					}
					return
				}
			}
			t.Fatal("updated fixture not discovered")
		}
	}
	t.Fatal("actual Compose project not discovered")
}
