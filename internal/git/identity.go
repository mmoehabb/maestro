package git

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type identityKey struct{}

// SSHIdentity only accepts a private key directly inside the host user's .ssh.
func SSHIdentity(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	invalid := errors.New("select an available private key from ~/.ssh")
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\r\n") {
		return "", invalid
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, ".ssh", name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return "", invalid
	}
	defer f.Close()
	line, err := bufio.NewReaderSize(f, 128).ReadSlice('\n')
	if err != nil {
		return "", invalid
	}
	switch strings.TrimSpace(string(line)) {
	case "-----BEGIN OPENSSH PRIVATE KEY-----", "-----BEGIN RSA PRIVATE KEY-----", "-----BEGIN EC PRIVATE KEY-----", "-----BEGIN DSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----", "-----BEGIN ENCRYPTED PRIVATE KEY-----":
		return path, nil
	}
	return "", invalid
}

func SSHIdentities() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".ssh"))
	var keys []string
	for _, entry := range entries {
		if _, err := SSHIdentity(entry.Name()); err == nil {
			keys = append(keys, entry.Name())
		}
	}
	return keys
}

func WithIdentity(ctx context.Context, name string) (context.Context, error) {
	path, err := SSHIdentity(name)
	if err != nil || path == "" {
		return ctx, err
	}
	return context.WithValue(ctx, identityKey{}, path), nil
}

func TestConnection(ctx context.Context, dir string) error {
	_, err := run(ctx, dir, "ls-remote", "origin", "HEAD")
	if err != nil {
		return errors.New("cannot read origin. Check the remote, SSH host verification and Git credentials")
	}
	return nil
}
