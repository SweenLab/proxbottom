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
	for _, fail := range []string{"config --quiet", "pull --policy always", ""} {
		t.Run(fail, func(t *testing.T) {
			key := randomSigner(t)
			h, _, commands := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(command string) ([]byte, error) {
				if command == prefix+" "+fail {
					return nil, errors.New("fixture failure")
				}
				if command != prefix+" config --quiet" && command != prefix+" pull --policy always" && command != prefix+" up -d --no-build --pull never --wait --wait-timeout 120" {
					return nil, errors.New("unexpected command")
				}
				return nil, nil
			})
			err := Update(context.Background(), h, ssh.PublicKeys(key), "demo", c, func(string) {})
			want := int32(3)
			if fail == "config --quiet" {
				want = 1
			}
			if fail == "pull --policy always" {
				want = 2
			}
			if (err != nil) != (fail != "") || commands.Load() != want {
				t.Fatalf("failure %q: %v, received %d commands; expected %d", fail, err, commands.Load(), want)
			}
		})
	}
}
