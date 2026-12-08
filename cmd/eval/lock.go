package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/filelock"
)

// Lock the server address independently of the results folder or API path.
func lockBackend(directory, endpoint string, force bool) (func(), error) {
	if force {
		return func() {}, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid backend URL")
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if host == "localhost" || ip != nil && ip.IsLoopback() {
		host = "localhost"
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	sum := sha256.Sum256([]byte(net.JoinHostPort(host, port)))
	err = os.MkdirAll(directory, 0700)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(directory, fmt.Sprintf("%x.lock", sum))
	file, err := filelock.Try(path)
	if errors.Is(err, filelock.ErrLocked) {
		return nil, fmt.Errorf("another eval is using this backend; wait for it or pass -force to allow overlap")
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = file.Close() }, nil // A closed handle cannot release another owner's lock.
}
