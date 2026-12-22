package sshpool

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/vault"
)

const (
	DefaultDialTimeout    = 8 * time.Second
	DefaultCommandTimeout = 12 * time.Second
)

type ExecResult struct {
	Stdout       string
	Stderr       string
	ExitCode     int
	Duration     time.Duration
	TimedOut     bool
	Truncated    bool
	DroppedBytes int64
}

type TestResult struct {
	Latency     time.Duration
	Fingerprint string
}

type pooledConn struct {
	mu          sync.Mutex
	client      *ssh.Client
	signature   string
	fingerprint string
	lastUsed    time.Time
}

// Pool maintains a single persistent multiplexed *ssh.Client per host ID so polls open
// lightweight channels (`NewSession()`) without repeated SSH auth handshakes (NFR2).
type Pool struct {
	mu          sync.Mutex
	conns       map[string]*pooledConn
	knownHosts  *KnownHostsStore
	dialTimeout time.Duration
}

func NewPool(knownHostsPath string) *Pool {
	return &Pool{
		conns:       make(map[string]*pooledConn),
		knownHosts:  NewKnownHostsStore(knownHostsPath),
		dialTimeout: DefaultDialTimeout,
	}
}

func (p *Pool) KnownHosts() *KnownHostsStore {
	return p.knownHosts
}

func (p *Pool) SetDialTimeout(d time.Duration) {
	if d > 0 {
		p.mu.Lock()
		p.dialTimeout = d
		p.mu.Unlock()
	}
}

func (p *Pool) getDialTimeout() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dialTimeout
}

func (p *Pool) getOrCreateEntry(hostID string) *pooledConn {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.conns[hostID]
	if !ok {
		entry = &pooledConn{}
		p.conns[hostID] = entry
	}
	return entry
}

// Invalidate closes and drops any pooled SSH transport for hostID.
func (p *Pool) Invalidate(hostID string) {
	p.mu.Lock()
	entry, ok := p.conns[hostID]
	if ok {
		delete(p.conns, hostID)
	}
	p.mu.Unlock()
	if ok && entry != nil {
		entry.mu.Lock()
		if entry.client != nil {
			_ = entry.client.Close()
			entry.client = nil
		}
		entry.mu.Unlock()
	}
}

// CloseAll closes all pooled SSH connections cleanly.
func (p *Pool) CloseAll() {
	p.mu.Lock()
	all := p.conns
	p.conns = make(map[string]*pooledConn)
	p.mu.Unlock()
	for _, entry := range all {
		entry.mu.Lock()
		if entry.client != nil {
			_ = entry.client.Close()
			entry.client = nil
		}
		entry.mu.Unlock()
	}
}

func hostConnSignature(host model.HostConfig, cred *vault.CredentialEntry) string {
	var hasPass, hasKey, hasPhrase bool
	if cred != nil {
		hasPass = cred.Password != ""
		hasKey = cred.PrivateKey != ""
		hasPhrase = cred.Passphrase != ""
	}
	return fmt.Sprintf("%s:%d|%s|%s|%s|%s|%t|%t|%t",
		host.Hostname, host.Port, host.Username, host.AuthMethod, host.KeyPath, host.HostKeyPolicy,
		hasPass, hasKey, hasPhrase)
}

// Exec runs cmd on host using the pooled multiplexed SSH transport, redialing once if stale.
func (p *Pool) Exec(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, cmd string, timeout time.Duration, maxBytes int) (ExecResult, error) {
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxProbeBytes
	}
	entry := p.getOrCreateEntry(host.ID)
	sig := hostConnSignature(host, cred)

	client, err := p.ensureClient(ctx, entry, sig, host, cred)
	if err != nil {
		return ExecResult{}, err
	}

	res, err := execOnClient(ctx, client, cmd, timeout, maxBytes)
	if err != nil && isTransportDeadError(err) {
		// Stale multiplexed connection — close and redial once.
		entry.mu.Lock()
		if entry.client == client {
			_ = entry.client.Close()
			entry.client = nil
		}
		entry.mu.Unlock()

		client2, dialErr := p.ensureClient(ctx, entry, sig, host, cred)
		if dialErr != nil {
			return ExecResult{}, dialErr
		}
		return execOnClient(ctx, client2, cmd, timeout, maxBytes)
	}
	return res, err
}

// TestConnection performs an ephemeral SSH handshake and returns latency + host fingerprint.
// Caller receives a cleanup-managed *ssh.Client if they also want to run capability probes.
func (p *Pool) TestConnection(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry) (*ssh.Client, TestResult, error) {
	start := time.Now()
	client, fp, err := p.dial(ctx, host, cred)
	if err != nil {
		return nil, TestResult{}, err
	}
	return client, TestResult{
		Latency:     time.Since(start),
		Fingerprint: fp,
	}, nil
}

// ExecOnClient runs a command on an already-established *ssh.Client (e.g. during TestConnection).
func ExecOnClient(ctx context.Context, client *ssh.Client, cmd string, timeout time.Duration, maxBytes int) (ExecResult, error) {
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxProbeBytes
	}
	return execOnClient(ctx, client, cmd, timeout, maxBytes)
}

func (p *Pool) ensureClient(ctx context.Context, entry *pooledConn, sig string, host model.HostConfig, cred *vault.CredentialEntry) (*ssh.Client, error) {
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.client != nil && entry.signature == sig {
		entry.lastUsed = time.Now()
		return entry.client, nil
	}
	if entry.client != nil {
		_ = entry.client.Close()
		entry.client = nil
	}

	client, fp, err := p.dial(ctx, host, cred)
	if err != nil {
		return nil, err
	}
	entry.client = client
	entry.signature = sig
	entry.fingerprint = fp
	entry.lastUsed = time.Now()
	return client, nil
}

func (p *Pool) dial(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry) (*ssh.Client, string, error) {
	authMethods, authErr := buildAuthMethods(host, cred)
	if authErr != nil {
		return nil, "", authErr
	}
	if len(authMethods) == 0 {
		return nil, "", model.NewAuthFailedError("no usable SSH authentication method configured")
	}

	port := host.Port
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(host.Hostname, fmt.Sprintf("%d", port))
	dialTimeout := p.getDialTimeout()
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem > 0 && rem < dialTimeout {
			dialTimeout = rem
		}
	}

	var capturedFP string
	policy := host.HostKeyPolicy
	if !policy.Valid() {
		policy = model.HostKeyPolicyTOFU
	}

	cfg := &ssh.ClientConfig{
		User:            host.Username,
		Auth:            authMethods,
		HostKeyCallback: p.knownHosts.Callback(host.Hostname, port, policy, &capturedFP),
		Timeout:         dialTimeout,
	}

	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", classifyDialError(host.Hostname, port, dialTimeout, err)
	}

	// Enforce deadline for SSH handshake too
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, "", classifyHandshakeError(host.Hostname, port, dialTimeout, err)
	}
	_ = conn.SetDeadline(time.Time{})

	client := ssh.NewClient(c, chans, reqs)
	return client, capturedFP, nil
}

func execOnClient(ctx context.Context, client *ssh.Client, cmd string, timeout time.Duration, maxBytes int) (ExecResult, error) {
	start := time.Now()
	session, err := client.NewSession()
	if err != nil {
		return ExecResult{}, err
	}
	defer session.Close()

	stdoutBuf := NewLimitedTailBuffer(maxBytes)
	stderrBuf := NewLimitedTailBuffer(maxBytes)
	session.Stdout = stdoutBuf
	session.Stderr = stderrBuf

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- session.Run(cmd)
	}()

	var runErr error
	timedOut := false
	select {
	case runErr = <-done:
	case <-execCtx.Done():
		timedOut = true
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		select {
		case runErr = <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}

	dur := time.Since(start)
	exitCode := 0
	if timedOut {
		return ExecResult{
			Stdout:       stdoutBuf.String(),
			Stderr:       stderrBuf.String(),
			ExitCode:     -1,
			Duration:     dur,
			TimedOut:     true,
			Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
			DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
		}, model.NewCommandTimeoutError(int(timeout.Seconds()))
	}

	if runErr != nil {
		var exitErr *ssh.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitStatus()
		} else {
			return ExecResult{
				Stdout:       stdoutBuf.String(),
				Stderr:       stderrBuf.String(),
				ExitCode:     -1,
				Duration:     dur,
				Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
				DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
			}, runErr
		}
	}

	return ExecResult{
		Stdout:       stdoutBuf.String(),
		Stderr:       stderrBuf.String(),
		ExitCode:     exitCode,
		Duration:     dur,
		Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
		DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
	}, nil
}

func buildAuthMethods(host model.HostConfig, cred *vault.CredentialEntry) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	passphrase := ""
	password := ""
	inlineKey := ""
	if cred != nil {
		passphrase = cred.Passphrase
		password = cred.Password
		inlineKey = cred.PrivateKey
	}

	switch host.AuthMethod {
	case model.AuthMethodPassword:
		if password == "" {
			return nil, model.NewAuthFailedError("password authentication selected but no password is stored")
		}
		methods = append(methods, ssh.Password(password), keyboardInteractivePassword(password))
		return methods, nil

	case model.AuthMethodKeyFile:
		signer, err := loadKeyFile(host.KeyPath, passphrase)
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
		return methods, nil

	case model.AuthMethodKeyInline:
		if inlineKey == "" {
			return nil, model.NewKeyInvalidError("inline private key is empty")
		}
		signer, err := parsePrivateKey([]byte(inlineKey), passphrase)
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
		return methods, nil

	case model.AuthMethodAgent:
		am, err := dialSSHAgent()
		if err != nil {
			return nil, err
		}
		methods = append(methods, am)
		return methods, nil

	default: // AuthMethodAuto
		// 1. Key file if explicitly configured (still enforce permission check!)
		if strings.TrimSpace(host.KeyPath) != "" {
			signer, err := loadKeyFile(host.KeyPath, passphrase)
			if err != nil {
				return nil, err
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
		// 2. Inline private key from vault
		if inlineKey != "" {
			signer, err := parsePrivateKey([]byte(inlineKey), passphrase)
			if err != nil {
				return nil, err
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
		// 3. System SSH agent (best-effort in auto mode)
		if am, err := dialSSHAgent(); err == nil {
			methods = append(methods, am)
		}
		// 4. Default ~/.ssh keys (best-effort in auto mode)
		if strings.TrimSpace(host.KeyPath) == "" && inlineKey == "" {
			if home, err := os.UserHomeDir(); err == nil {
				for _, name := range []string{"id_ed25519", "id_rsa", "id_ecdsa"} {
					p := filepath.Join(home, ".ssh", name)
					if signer, err := loadKeyFile(p, passphrase); err == nil {
						methods = append(methods, ssh.PublicKeys(signer))
					}
				}
			}
		}
		// 5. Password from vault
		if password != "" {
			methods = append(methods, ssh.Password(password), keyboardInteractivePassword(password))
		}
		return methods, nil
	}
}

func keyboardInteractivePassword(password string) ssh.AuthMethod {
	return ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			answers[i] = password
		}
		return answers, nil
	})
}

func loadKeyFile(rawPath, passphrase string) (ssh.Signer, error) {
	p := expandHome(strings.TrimSpace(rawPath))
	if p == "" {
		return nil, model.NewKeyInvalidError("key_path is empty")
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, model.NewKeyInvalidError(err.Error())
	}
	// Check overly permissive key file mode (group/other read/write/exec bits) -> H3 ERR_KEY_PERMISSIONS
	perm := info.Mode().Perm()
	if perm&0o077 != 0 {
		return nil, model.NewKeyPermissionsError(p, fmt.Sprintf("%04o", perm))
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, model.NewKeyInvalidError(err.Error())
	}
	return parsePrivateKey(data, passphrase)
}

func parsePrivateKey(pemBytes []byte, passphrase string) (ssh.Signer, error) {
	if passphrase != "" {
		signer, err := ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
		if err != nil {
			return nil, model.NewKeyInvalidError(err.Error())
		}
		return signer, nil
	}
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		return nil, model.NewKeyInvalidError(err.Error())
	}
	return signer, nil
}

func dialSSHAgent() (ssh.AuthMethod, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, model.NewAgentUnavailableError("SSH_AUTH_SOCK is not set")
	}
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return nil, model.NewAgentUnavailableError(err.Error())
	}
	agentClient := agent.NewClient(conn)
	signers, err := agentClient.Signers()
	_ = conn.Close()
	if err != nil || len(signers) == 0 {
		detail := "no identities loaded in ssh-agent"
		if err != nil {
			detail = err.Error()
		}
		return nil, model.NewAgentUnavailableError(detail)
	}
	return ssh.PublicKeys(signers...), nil
}

func classifyDialError(host string, port int, timeout time.Duration, err error) error {
	if err == nil {
		return nil
	}
	var te *model.TypedError
	if errors.As(err, &te) {
		return te
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return model.NewConnectionTimeoutError(host, max(1, int(timeout.Seconds())))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return model.NewConnectionTimeoutError(host, max(1, int(timeout.Seconds())))
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection refused") {
		return model.NewConnectionRefusedError(host, port)
	}
	return model.NewHostUnreachableError(host, err.Error())
}

func classifyHandshakeError(host string, port int, timeout time.Duration, err error) error {
	if err == nil {
		return nil
	}
	var te *model.TypedError
	if errors.As(err, &te) {
		return te
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unable to authenticate") || strings.Contains(msg, "no supported methods remain") || strings.Contains(msg, "permission denied") {
		return model.NewAuthFailedError(err.Error())
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return model.NewConnectionTimeoutError(host, max(1, int(timeout.Seconds())))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return model.NewConnectionTimeoutError(host, max(1, int(timeout.Seconds())))
	}
	if strings.Contains(msg, "connection refused") {
		return model.NewConnectionRefusedError(host, port)
	}
	return model.NewHostUnreachableError(host, err.Error())
}

func isTransportDeadError(err error) bool {
	if err == nil {
		return false
	}
	var te *model.TypedError
	if errors.As(err, &te) {
		return false
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") ||
		strings.Contains(msg, "closed") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "reset by peer")
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
