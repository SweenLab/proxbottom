package hosts

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestResolveStackFile(t *testing.T) {
	c := ComposeContext{WorkingDir: "/opt/demo", ConfigFiles: []string{"/opt/demo/compose.yaml", "/opt/overrides/override.yaml"}, EnvFiles: []string{"/opt/demo/custom.env"}}
	for _, tc := range []struct{ in, want string }{
		{"/opt/demo/compose.yaml", "/opt/demo/compose.yaml"},
		{"/opt/overrides/override.yaml", "/opt/overrides/override.yaml"},
		{"/opt/demo/.env", "/opt/demo/.env"},
		{"config/settings.yml", "/opt/demo/config/settings.yml"},
		{"config/it's a file.txt", "/opt/demo/config/it's a file.txt"},
		{"/etc/passwd", ""}, {"../outside", ""}, {"config/../../outside", ""}, {"config/../compose.yaml", ""},
		{"config/.proxbottom-backup.foo", ""}, {"\n/opt/demo/compose.yaml", ""}, {"", ""},
	} {
		got, err := ResolveStackFile(c, tc.in)
		if tc.want == "" {
			if err == nil {
				t.Errorf("accepted invalid path %q", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("resolve %q = %q, %v", tc.in, got, err)
		}
	}
	c.WorkingDir = "/"
	if _, err := ResolveStackFile(c, "etc/passwd"); err == nil {
		t.Fatal("allowed whole-host relative path")
	}
	if validText("binary\x00") || validText(string([]byte{0xff})) {
		t.Fatal("accepted non-text")
	}
}

// On Linux this executes the actual production shell scripts over a real SSH
// transport against disposable files. No Docker command or real host is touched.
func TestStackFilesSSH(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("production file commands target Linux hosts")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "compose.yaml")
	original := "services:\n  web:\n    image: alpine:3\n"
	if err := os.WriteFile(f, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, ".env")
	if err := os.WriteFile(env, []byte("SECRET=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	key := randomSigner(t)
	h, _, commands := sshStreamFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string, stdin io.Reader) ([]byte, uint32) {
		if !strings.HasPrefix(cmd, "f='"+dir+"/") {
			return nil, 99
		}
		if !strings.Contains(cmd, fileGuard) {
			return nil, 99
		}
		p := exec.Command("sh", "-c", cmd)
		p.Stdin = stdin
		out, err := p.Output()
		if err == nil {
			return out, 0
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if exit.ExitCode() != 40 && exit.ExitCode() != 41 && exit.ExitCode() != 42 {
				t.Logf("fixture command failed: %s", exit.Stderr)
			}
			return out, uint32(exit.ExitCode())
		}
		return nil, 99
	})
	ctx := context.Background()
	auth := ssh.PublicKeys(key)
	c := ComposeContext{Source: "discovered", WorkingDir: dir, ConfigFiles: []string{f}}
	r, err := ReadStackFile(ctx, h, auth, c, f)
	if err != nil || r.Content != original || r.Revision != revision(original) {
		t.Fatalf("read: %v", err)
	}
	replacement := original + "# literal: $(touch " + filepath.Join(dir, "SHOULD_NOT_EXIST") + ") ' \n"
	saved, err := SaveStackFile(ctx, h, auth, c, f, r.Revision, replacement)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(f)
	if err != nil || string(actual) != replacement {
		t.Fatal("saved contents incorrect")
	}
	backup, err := os.ReadFile(saved.BackupPath)
	if err != nil || string(backup) != original {
		t.Fatal("backup contents incorrect")
	}
	for name, mode := range map[string]os.FileMode{f: 0640, saved.BackupPath: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("mode not preserved/private: %s", name)
		}
	}
	if _, err := SaveStackFile(ctx, h, auth, c, f, r.Revision, "stale edit"); !errors.Is(err, ErrFileConflict) {
		t.Fatalf("expected conflict: %v", err)
	}
	if r, err := ReadStackFile(ctx, h, auth, c, ".env"); err != nil || r.Content != "SECRET=fixture\n" {
		t.Fatal("could not read env")
	}
	if err := os.Symlink(f, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStackFile(ctx, h, auth, c, "linked"); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Link(f, filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStackFile(ctx, h, auth, c, f); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("hardlink: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "large"), make([]byte, MaxEditableFile+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStackFile(ctx, h, auth, c, "large"); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	before := commands.Load()
	if _, err := ReadStackFile(ctx, h, auth, c, "../outside"); err == nil || commands.Load() != before {
		t.Fatal("unsafe path used SSH")
	}
	if _, err := os.Stat(filepath.Join(dir, "SHOULD_NOT_EXIST")); !os.IsNotExist(err) {
		t.Fatal("unexpected command execution")
	}
}

func TestCreateProjectSSH(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("production file commands target Linux hosts")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "new-stack")
	key := randomSigner(t)
	h, _, _ := sshStreamFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string, stdin io.Reader) ([]byte, uint32) {
		if !strings.HasPrefix(cmd, "dir='"+dir+"'") && !strings.HasPrefix(cmd, "f='"+dir+"/") {
			return nil, 99
		}
		p := exec.Command("sh", "-c", cmd)
		p.Stdin = stdin
		out, e := p.Output()
		if e == nil {
			return out, 0
		}
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			return out, uint32(exit.ExitCode())
		}
		return nil, 99
	})
	ctx := context.Background()
	auth := ssh.PublicKeys(key)
	compose := "services:\n  demo:\n    image: alpine:3\n"
	c, e := CreateProject(ctx, h, auth, "demo", dir, compose, "TEST=1\n", true)
	if e != nil {
		t.Fatal(e)
	}
	if !c.Valid() || !c.EnvContextKnown {
		t.Fatalf("unexpected context %+v", c)
	}
	for _, f := range []string{"compose.yaml", ".env"} {
		info, e := os.Stat(filepath.Join(dir, f))
		if e != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("file %s not private: %v", f, e)
		}
	}
	if e := CreateStackFile(ctx, h, auth, c, "settings.yml", "hello: world"); e != nil {
		t.Fatal(e)
	}
	if e := CreateStackFile(ctx, h, auth, c, "settings.yml", "overwritten"); !errors.Is(e, ErrFileConflict) {
		t.Fatalf("overwrite accepted: %v", e)
	}
	if _, e := CreateProject(ctx, h, auth, "demo", dir, "overwrite", "", false); e == nil {
		t.Fatal("existing directory accepted")
	}
	content, _ := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if string(content) != compose {
		t.Fatal("original changed")
	}
}
