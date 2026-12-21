package hosts

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"
)

func TestContainerLogsAndStats(t *testing.T) {
	id := strings.Repeat("b", 64)
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		switch cmd {
		case "docker logs --tail 200 --timestamps " + id:
			return []byte("test log\n"), nil
		case `docker stats --no-stream --format '{{json .}}' ` + id:
			return []byte(`{"CPUPerc":"1.2%","MemUsage":"10MiB / 2GiB","MemPerc":"0.5%"}`), nil
		default:
			return nil, errors.New("unexpected command")
		}
	})
	auth := ssh.PublicKeys(key)
	logs, err := ContainerLogs(context.Background(), h, auth, id)
	if err != nil || logs != "test log\n" {
		t.Fatalf("logs: %q %v", logs, err)
	}
	stats, err := ReadContainerStats(context.Background(), h, auth, id)
	if err != nil || stats.CPU != "1.2%" || stats.MemoryPercent != "0.5%" {
		t.Fatalf("stats: %#v %v", stats, err)
	}
	if _, err := ContainerLogs(context.Background(), h, auth, "x; echo injected"); err == nil {
		t.Fatal("invalid ID accepted")
	}
	if calls.Load() != 2 {
		t.Fatal("invalid request reached remote host")
	}
}
