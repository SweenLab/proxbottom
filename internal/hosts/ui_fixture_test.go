package hosts

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBrowserFixture(t *testing.T) {
	if os.Getenv("PROXBOTTOM_UI_FIXTURE") != "1" {
		t.Skip("manual isolated browser fixture")
	}
	password := []byte("fixture-only-password")
	id := strings.Repeat("a", 64)
	c := ComposeContext{Source: "manual", WorkingDir: "/opt/demo", ConfigFiles: []string{"/opt/demo/compose.yaml"}, EnvContextKnown: true}
	prefix, err := composePrefix("demo", c)
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := sshFixture(t, randomSigner(t), nil, password, func(cmd string) ([]byte, error) {
		switch cmd {
		case listCommand:
			return []byte(id + "\n"), nil
		case inspectCommand + " " + id:
			return []byte(fmt.Sprintf(`{"id":"%s","name":"/demo-web","image":"alpine:3.23","state":"running","health":"healthy","project":"demo","service":"web","working_dir":"/opt/demo","config_files":"/opt/demo/compose.yaml","environment_file":null}`+"\n", id)), nil
		case prefix + " config --quiet", prefix + " pull --policy always", prefix + " up -d --no-build --pull never --wait --wait-timeout 120":
			t.Logf("allowed fixture action: %s", cmd)
			if os.Getenv("PROXBOTTOM_UI_ACTIVITY") == "1" {
				time.Sleep(8 * time.Second)
			}
			return nil, nil
		}
		return nil, errors.New("unexpected fixture command")
	})
	fmt.Printf("FIXTURE port=%d fingerprint=%s\n", h.Port, h.Fingerprint)
	time.Sleep(10 * time.Minute)
}
