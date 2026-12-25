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

// updateOutput keeps only the most recent 32 KiB of a single output stream.
// It always accepts writes so verbose pulls cannot interrupt an update. Raw output
// is used only to classify a failure and is never persisted or sent to the UI.
type updateOutput struct{ tail []byte }

func (b *updateOutput) Write(p []byte) (int, error) {
	const limit = 32 << 10
	n := len(p)
	if n >= limit {
		b.tail = append(b.tail[:0], p[n-limit:]...)
	} else {
		if excess := len(b.tail) + n - limit; excess > 0 {
			copy(b.tail, b.tail[excess:])
			b.tail = b.tail[:len(b.tail)-excess]
		}
		b.tail = append(b.tail, p...)
	}
	return n, nil
}

// updateFailure reports only fixed diagnostic messages and a numeric exit code.
// Docker output can include registry credentials, URLs and expanded environment
// variables; do not return output excerpts or the raw SSH error.
func updateFailure(err error, output string) string {
	output = strings.ToLower(output)
	var cause string
	for _, category := range []struct {
		patterns []string
		message  string
	}{
		{[]string{"no space left on device", "disk quota exceeded"}, "Docker reported insufficient disk space"},
		{[]string{"toomanyrequests", "rate limit", "too many requests", "429 too many"}, "the registry reported a rate limit"},
		{[]string{"manifest unknown", "manifest not found", "no such manifest"}, "the requested image tag or manifest was not found"},
		{[]string{"no matching manifest", "no match for platform", "no image found in manifest list"}, "the image is not available for this host platform"},
		{[]string{"pull access denied", "unauthorized", "authentication required", "denied: requested access", "403 forbidden", "401 unauthorized", "failed to authorize", "no basic auth credentials"}, "the registry denied access; check the image name and registry credentials"},
		{[]string{"x509:", "certificate signed by unknown authority", "tls certificate"}, "Docker reported a TLS certificate error"},
		{[]string{"no such host", "temporary failure in name resolution", "server misbehaving"}, "Docker reported a DNS resolution failure"},
		{[]string{"i/o timeout", "context deadline exceeded", "connection timed out", "tls handshake timeout", "client.timeout"}, "a network or registry request timed out"},
		{[]string{"connection refused", "network is unreachable", "connection reset by peer", "no route to host"}, "Docker reported a network connection failure"},
		{[]string{"cannot connect to the docker daemon", "is the docker daemon running"}, "the Docker daemon is unavailable"},
		{[]string{"permission denied while trying to connect", "permission denied while connecting"}, "the SSH user does not have Docker socket access"},
		{[]string{"address already in use", "port is already allocated", "bind: address"}, "a published port is already in use"},
		{[]string{"container name", "is already in use by container"}, "Docker reported a container name conflict"},
		{[]string{"unknown flag", "unknown shorthand flag", "unknown command"}, "Docker reported an unsupported command or option"},
		{[]string{"no configuration file provided", "yaml:", "invalid compose", "invalid interpolation", "required variable", "no such file or directory"}, "Docker reported a Compose configuration or file error"},
	} {
		for _, pattern := range category.patterns {
			if strings.Contains(output, pattern) {
				cause = category.message
				break
			}
		}
		if cause != "" {
			break
		}
	}
	if cause == "" {
		cause = "Docker returned an unclassified error; run the failed command in the stack directory for exact output"
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return fmt.Sprintf("%s (exit code %d)", cause, exit.ExitStatus())
	}
	return cause
}

// Update runs only a confirmed project context, never down, prune, or remove-orphans.
// It stops if pull fails. Compose validates its own configuration as needed.
// A failed apply may have partially changed services; a successful detached up
// does not guarantee application health.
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
		{"pull", "Pulling images", "image pull failed; containers were not recreated"},
		{"up -d", "Starting or recreating containers", "apply failed; inspect the target stack before retrying"},
	} {
		progress(UpdateStage{Label: step.stage, Command: "docker compose " + step.command})
		session, err := client.NewSession()
		if err != nil {
			return fmt.Errorf("%s: could not open SSH session", step.stage)
		}
		var stdout, stderr updateOutput
		session.Stdout, session.Stderr = &stdout, &stderr
		err = session.Run(prefix + " " + step.command)
		_ = session.Close()
		if err != nil {
			if ctx.Err() != nil {
				return errors.New("connection interrupted or timed out; remote outcome may be uncertain")
			}
			return fmt.Errorf("%s: %s", step.failed, updateFailure(err, string(stderr.tail)+"\n"+string(stdout.tail)))
		}
	}
	return nil
}
