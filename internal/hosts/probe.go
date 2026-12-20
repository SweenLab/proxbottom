package hosts

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"net"
	"strconv"
	"time"
)

// ObserveFingerprint aborts the SSH handshake before authentication. Its result
// is unverified until independently compared by the operator.
func ObserveFingerprint(ctx context.Context, address string, port int) (string, string, error) {
	if !validAddress(address) || port < 1 || port > 65535 {
		return "", "", errors.New("invalid SSH address or port")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := net.JoinHostPort(address, strconv.Itoa(port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
	if err != nil {
		return "", "", errors.New("could not reach SSH server")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var fingerprint, keyType string
	c, _, _, _ := ssh.NewClientConn(conn, target, &ssh.ClientConfig{User: "proxbottom-probe", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint, keyType = ssh.FingerprintSHA256(key), key.Type()
		return errors.New("stop before authentication")
	}})
	if c != nil {
		_ = c.Close()
	}
	if fingerprint == "" {
		return "", "", errors.New("could not observe SSH fingerprint")
	}
	return fingerprint, keyType, nil
}
