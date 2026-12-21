package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/ssh"
	"strings"
	"time"
)

// ContainerLogs accesses only a validated full container ID on the selected SSH host.
// Output is transient and bounded; no log contents are persisted.
func ContainerLogs(ctx context.Context, h Host, auth ssh.AuthMethod, id string) (string, error) {
	if !containerID.MatchString(id) {
		return "", errors.New("invalid container ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, cleanup, err := connect(ctx, h, auth)
	if err != nil {
		return "", err
	}
	defer cleanup()
	session, err := client.NewSession()
	if err != nil {
		return "", errors.New("could not open SSH session")
	}
	defer session.Close()
	out, stderr := &cappedBuffer{limit: 512 << 10}, &cappedBuffer{limit: 512 << 10}
	session.Stdout, session.Stderr = out, stderr
	if err := session.Run("docker logs --tail 200 --timestamps " + id); err != nil {
		return "", errors.New("could not read container logs; logs may be unavailable or exceed the size limit")
	}
	if stderr.Len() > 0 {
		return out.String() + "\n" + stderr.String(), nil
	}
	return out.String(), nil
}

type ContainerStats struct {
	CPU           string `json:"cpu"`
	Memory        string `json:"memory"`
	MemoryPercent string `json:"memory_percent"`
}

func ReadContainerStats(ctx context.Context, h Host, auth ssh.AuthMethod, id string) (ContainerStats, error) {
	var result ContainerStats
	if !containerID.MatchString(id) {
		return result, errors.New("invalid container ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, cleanup, err := connect(ctx, h, auth)
	if err != nil {
		return result, err
	}
	defer cleanup()
	session, err := client.NewSession()
	if err != nil {
		return result, errors.New("could not open SSH session")
	}
	defer session.Close()
	out, stderr := &cappedBuffer{limit: 16 << 10}, &cappedBuffer{limit: 16 << 10}
	session.Stdout, session.Stderr = out, stderr
	if err := session.Run(`docker stats --no-stream --format '{{json .}}' ` + id); err != nil {
		return result, errors.New("container statistics unavailable")
	}
	var wire struct {
		CPUPerc  string
		MemUsage string
		MemPerc  string
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &wire); err != nil {
		return result, errors.New("container statistics unavailable")
	}
	return ContainerStats{CPU: wire.CPUPerc, Memory: wire.MemUsage, MemoryPercent: wire.MemPerc}, nil
}
