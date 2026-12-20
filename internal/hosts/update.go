package hosts

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"regexp"
	"strings"
	"time"
)

var profilePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// quote is a POSIX shell single-quoted literal; remote input never becomes shell code.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func composePrefix(project string, c ComposeContext) (string, error) {
	if !projectPattern.MatchString(project) || !c.Valid() || !c.EnvContextKnown || c.Source != "manual" {
		return "", errors.New("confirm the complete Compose configuration before updating")
	}
	args := []string{"docker", "compose", "--project-name", project, "--project-directory", c.WorkingDir}
	for _, f := range c.ConfigFiles {
		args = append(args, "-f", f)
	}
	for _, f := range c.EnvFiles {
		args = append(args, "--env-file", f)
	}
	for _, p := range c.Profiles {
		if !profilePattern.MatchString(p) {
			return "", errors.New("invalid profile")
		}
		args = append(args, "--profile", p)
	}
	for i := range args {
		args[i] = quote(args[i])
	}
	return "cd " + quote(c.WorkingDir) + " && " + strings.Join(args, " "), nil
}

// UpdateStage is a fixed, secret-free description of a command actually attempted.
type UpdateStage struct {
	Label   string
	Command string
}

// Update runs only a confirmed project context, never down, prune, or remove-orphans.
// It stops if validation or pull fails. No remote stdout/stderr is persisted because
// Compose may emit interpolated secrets. A failed apply may have partially changed services.
func Update(ctx context.Context, h Host, auth ssh.AuthMethod, project string, c ComposeContext, progress func(UpdateStage)) error {
	prefix, err := composePrefix(project, c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	client, closeClient, err := connect(ctx, h, auth)
	if err != nil {
		return err
	}
	defer closeClient()
	for _, step := range []struct{ command, stage, failed string }{
		{"config --quiet", "Validating Compose configuration", "validation failed; no update attempted"},
		{"pull --policy always", "Pulling images", "image pull failed; containers were not recreated"},
		{"up -d --no-build --pull never --wait --wait-timeout 120", "Applying and waiting for services", "apply failed or timed out; inspect the target stack before retrying"},
	} {
		progress(UpdateStage{Label: step.stage, Command: "docker compose " + step.command})
		session, err := client.NewSession()
		if err != nil {
			return fmt.Errorf("%s: could not open SSH session", step.stage)
		}
		// Discard output rather than capture interpolated secrets or unbounded logs.
		err = session.Run(prefix + " " + step.command)
		_ = session.Close()
		if err != nil {
			if ctx.Err() != nil {
				return errors.New("connection interrupted or timed out; remote outcome may be uncertain")
			}
			return errors.New(step.failed)
		}
	}
	return nil
}
