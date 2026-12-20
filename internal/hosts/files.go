package hosts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

const MaxEditableFile = 256 << 10

type StackFile struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type FileContent struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Revision string `json:"revision"`
}

type FileSaveResult struct {
	BackupPath string `json:"backup_path"`
	Revision   string `json:"revision"`
}

var ErrFileConflict = errors.New("file changed on the host; reload it before saving")
var ErrUnsafeFile = errors.New("file is missing, inaccessible, linked, or not a regular file")
var ErrFileTooLarge = errors.New("only text files up to 256 KiB can be edited")
var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// File choices are derived from the selected stack, never a general host filesystem.
func StackFiles(c ComposeContext) []StackFile {
	out := []StackFile{}
	seen := map[string]bool{}
	add := func(p, kind string) {
		p = path.Clean(p)
		if !seen[p] && validPath(p) && p != "/" && !privateEditorPath(p) {
			seen[p] = true
			out = append(out, StackFile{Path: p, Kind: kind})
		}
	}
	if !c.Valid() {
		return out
	}
	for _, p := range c.ConfigFiles {
		add(p, "Compose")
	}
	for _, p := range c.EnvFiles {
		add(p, "Environment")
	}
	add(path.Join(c.WorkingDir, ".env"), "Environment (if present)")
	return out
}

func privateEditorPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".proxbottom-") {
			return true
		}
	}
	return false
}

// Resolve a known absolute file or a canonical relative path within the working
// directory. The remote script separately rejects symlinks and hard links.
func ResolveStackFile(c ComposeContext, requested string) (string, error) {
	if !c.Valid() || requested == "" || len(requested) > 4096 || strings.ContainsFunc(requested, unicode.IsControl) || privateEditorPath(requested) {
		return "", errors.New("invalid stack file path")
	}
	if path.IsAbs(requested) {
		for _, f := range StackFiles(c) {
			if requested == f.Path {
				return f.Path, nil
			}
		}
	} else {
		dir := path.Clean(c.WorkingDir)
		if dir != "/" && requested == path.Clean(requested) && requested != "." && requested != ".." && !strings.HasPrefix(requested, "../") {
			f := path.Join(dir, requested)
			if validPath(f) && strings.HasPrefix(f, dir+"/") {
				return f, nil
			}
		}
	}
	return "", errors.New("select a known file or enter a path relative to the stack directory")
}

func validText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	})
}
func revision(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// The target is a Linux Docker host. Path and hashes are shell literals; the
// replacement bytes travel exclusively on stdin, never in a command or log.
const fileGuard = `
set -eu
check_file() {
  [ -f "$f" ] && [ ! -L "$f" ] && [ "$(realpath -e -- "$f")" = "$f" ] &&
  [ "$(stat -c %h -- "$f")" = 1 ] || exit 40
  [ "$(stat -c %s -- "$f")" -le 262144 ] || exit 42
}
check_file
`
const fileRead = `head -c 262145 -- "$f"`
const fileWrite = `
umask 077
digest() { sha256sum < "$1" | cut -d ' ' -f 1; }
[ "$(digest "$f")" = "$expected" ] || exit 41
dir=${f%/*}
tmp=''
backup=''
keep=0
trap 'if [ -n "$tmp" ]; then rm -f -- "$tmp"; fi; if [ "$keep" = 0 ] && [ -n "$backup" ]; then rm -f -- "$backup"; fi' EXIT
tmp=$(mktemp -- "$dir/.proxbottom-edit.XXXXXXXX")
cat > "$tmp"
[ "$(digest "$tmp")" = "$replacement" ] || exit 43
backup=$(mktemp -- "$dir/.proxbottom-backup.XXXXXXXX")
head -c 262145 -- "$f" > "$backup"
[ "$(digest "$backup")" = "$expected" ] || exit 41
# Preserve ownership and mode (including POSIX ACLs where supported).
cp --attributes-only --preserve=mode,ownership -- "$f" "$tmp"
check_file
[ "$(digest "$f")" = "$expected" ] || exit 41
keep=1
mv -T -- "$tmp" "$f"
printf '%s\n' "$backup"
`

func runFileCommand(ctx context.Context, h Host, auth ssh.AuthMethod, command, input string, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, cleanup, err := connect(ctx, h, auth)
	if err != nil {
		return "", err
	}
	defer cleanup()
	s, err := client.NewSession()
	if err != nil {
		return "", errors.New("could not open SSH file session")
	}
	defer s.Close()
	out := &cappedBuffer{limit: limit}
	s.Stdout = out
	s.Stdin = strings.NewReader(input)
	if err := s.Run(command); err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			switch exit.ExitStatus() {
			case 40:
				return "", ErrUnsafeFile
			case 41:
				return "", ErrFileConflict
			case 42:
				return "", ErrFileTooLarge
			}
		}
		return "", errors.New("remote file operation failed; reload the file to verify its current contents")
	}
	return out.String(), nil
}

func ReadStackFile(ctx context.Context, h Host, auth ssh.AuthMethod, c ComposeContext, requested string) (FileContent, error) {
	f, err := ResolveStackFile(c, requested)
	if err != nil {
		return FileContent{}, err
	}
	content, err := runFileCommand(ctx, h, auth, "f="+quote(f)+"\n"+fileGuard+fileRead, "", MaxEditableFile+1)
	if err != nil {
		return FileContent{}, err
	}
	if len(content) > MaxEditableFile {
		return FileContent{}, ErrFileTooLarge
	}
	if !validText(content) {
		return FileContent{}, errors.New("only UTF-8 text files can be edited")
	}
	return FileContent{Path: f, Content: content, Revision: revision(content)}, nil
}

func SaveStackFile(ctx context.Context, h Host, auth ssh.AuthMethod, c ComposeContext, requested, expected, content string) (FileSaveResult, error) {
	f, err := ResolveStackFile(c, requested)
	if err != nil {
		return FileSaveResult{}, err
	}
	if !hashPattern.MatchString(expected) {
		return FileSaveResult{}, errors.New("reload the file before saving")
	}
	if len(content) > MaxEditableFile {
		return FileSaveResult{}, ErrFileTooLarge
	}
	if !validText(content) {
		return FileSaveResult{}, errors.New("only UTF-8 text files can be edited")
	}
	next := revision(content)
	// A no-op does not need to create a backup.
	if next == expected {
		return FileSaveResult{}, errors.New("no changes to save")
	}
	command := "f=" + quote(f) + "\nexpected=" + quote(expected) + "\nreplacement=" + quote(next) + "\n" + fileGuard + fileWrite
	out, err := runFileCommand(ctx, h, auth, command, content, 8192)
	if err != nil {
		return FileSaveResult{}, err
	}
	backup := strings.TrimSuffix(out, "\n")
	if !validPath(backup) || path.Dir(backup) != path.Dir(f) || !strings.HasPrefix(path.Base(backup), ".proxbottom-backup.") {
		return FileSaveResult{}, fmt.Errorf("unexpected save response; reload the file to verify its contents")
	}
	return FileSaveResult{BackupPath: backup, Revision: next}, nil
}
