package sshpool

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/ltjjsyl/moni/internal/model"
)

// KnownHostsStore manages <dataDir>/known_hosts (0600) with TOFU and Strict verification.
type KnownHostsStore struct {
	mu      sync.Mutex
	path    string
	entries map[string]string // hostKeyLabel -> "keytype base64"
}

func NewKnownHostsStore(path string) *KnownHostsStore {
	s := &KnownHostsStore{
		path:    path,
		entries: make(map[string]string),
	}
	_ = s.loadLocked()
	return s
}

func (s *KnownHostsStore) loadLocked() error {
	if s.path == "" {
		return nil
	}
	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		hosts := strings.Split(fields[0], ",")
		keyVal := fields[1] + " " + fields[2]
		for _, h := range hosts {
			s.entries[h] = keyVal
		}
	}
	return scanner.Err()
}

func (s *KnownHostsStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	for h, kv := range s.entries {
		fmt.Fprintf(&buf, "%s %s\n", h, kv)
	}
	tmp, err := os.CreateTemp(dir, ".known_hosts.tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	renamed = true
	return nil
}

func canonicalHostLabel(host string, port int) string {
	if port == 0 || port == 22 {
		return host
	}
	return fmt.Sprintf("[%s]:%d", host, port)
}

func marshalKeyValue(key ssh.PublicKey) string {
	return key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal())
}

// Callback returns an ssh.HostKeyCallback enforcing policy and capturing the seen fingerprint.
func (s *KnownHostsStore) Callback(host string, port int, policy model.HostKeyPolicy, captureFP *string) ssh.HostKeyCallback {
	label := canonicalHostLabel(host, port)
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if captureFP != nil {
			*captureFP = fp
		}
		kv := marshalKeyValue(key)

		s.mu.Lock()
		defer s.mu.Unlock()

		existing, ok := s.entries[label]
		if ok {
			if existing != kv {
				return model.NewHostKeyMismatchError(label, fmt.Sprintf("received fingerprint %s", fp))
			}
			return nil
		}

		if policy == model.HostKeyPolicyStrict {
			return model.NewHostKeyUnknownError(label)
		}

		// TOFU: record on first connection
		s.entries[label] = kv
		_ = s.saveLocked()
		return nil
	}
}

// Forget removes a saved host key so a user can explicitly re-trust a rebuilt server.
func (s *KnownHostsStore) Forget(host string, port int) {
	label := canonicalHostLabel(host, port)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, label)
	_ = s.saveLocked()
}
