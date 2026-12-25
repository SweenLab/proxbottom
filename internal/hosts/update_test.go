package hosts

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"
)

func TestUpdateStopsOnFailure(t *testing.T) {
	c := ComposeContext{WorkingDir: "/opt/test's", ConfigFiles: []string{"/opt/test's/compose.yaml"}, EnvContextKnown: true, Source: "manual"}
	prefix, err := composePrefix("demo", c)
	if err != nil || !strings.Contains(prefix, "'\"'\"'") {
		t.Fatalf("invalid shell escaping: %v %s", err, prefix)
	}
	for _, fail := range []string{"pull", "up -d", ""} {
		t.Run(fail, func(t *testing.T) {
			key := randomSigner(t)
			h, _, commands := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(command string) ([]byte, error) {
				if command == prefix+" "+fail {
					return []byte("manifest unknown: private-registry.example/secret-image?token=fixture-secret"), errors.New("fixture failure")
				}
				if command != prefix+" pull" && command != prefix+" up -d" {
					return nil, errors.New("unexpected command")
				}
				return nil, nil
			})
			var stages []UpdateStage
			err := Update(context.Background(), h, ssh.PublicKeys(key), "demo", c, func(stage UpdateStage) { stages = append(stages, stage) })
			want := int32(2)
			if fail == "pull" {
				want = 1
			}
			if len(stages) != int(want) {
				t.Fatalf("unexpected stages: %+v", stages)
			}
			commandsExpected := []string{"docker compose pull", "docker compose up -d"}
			for i, stage := range stages {
				if stage.Command != commandsExpected[i] || stage.Label == "" {
					t.Fatalf("unexpected stage: %+v", stage)
				}
			}
			if (err != nil) != (fail != "") || commands.Load() != want {
				t.Fatalf("failure %q: %v, received %d commands; expected %d", fail, err, commands.Load(), want)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "image tag or manifest was not found") || !strings.Contains(err.Error(), "exit code 1") || strings.Contains(err.Error(), "fixture-secret") || strings.Contains(err.Error(), "private-registry") {
					t.Fatalf("expected a classified, secret-free failure: %v", err)
				}
			}
		})
	}
}

func TestUpdateOutputBounded(t *testing.T) {
	var output updateOutput
	for _, part := range []string{strings.Repeat("x", 100000), strings.Repeat("y", 10000), "no space left on device"} {
		if n, err := output.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("write interrupted: %d %v", n, err)
		}
	}
	if len(output.tail) != 32<<10 || !strings.HasSuffix(string(output.tail), "no space left on device") {
		t.Fatal("expected bounded output with the latest diagnostic")
	}
	if got := updateFailure(errors.New("fixture"), string(output.tail)); got != "Docker reported insufficient disk space" {
		t.Fatalf("unexpected classification: %s", got)
	}
}
