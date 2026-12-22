package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/scrypt"
)

// KeyProvider supplies a 32-byte AES-256 master key for the vault.
type KeyProvider interface {
	// Type returns "keyfile", "passphrase", or "keychain".
	Type() ProviderType
	// NewKDFParams generates fresh KDF parameters (32-byte random salt) for passphrase mode,
	// or returns (nil, nil) for direct-key providers.
	NewKDFParams() (*KDFParams, error)
	// DeriveKey returns a freshly allocated 32-byte master key.
	// Callers MUST call ZeroBytes on the returned slice when finished.
	DeriveKey(params *KDFParams) ([]byte, error)
}

// KeyFileProvider manages a random 32-byte key stored in a 0600 sibling file (e.g. vault.key).
type KeyFileProvider struct {
	keyPath string
}

func NewKeyFileProvider(keyPath string) (*KeyFileProvider, error) {
	if strings.TrimSpace(keyPath) == "" {
		return nil, ErrInvalidKey
	}
	return &KeyFileProvider{keyPath: keyPath}, nil
}

func (p *KeyFileProvider) Type() ProviderType {
	return ProviderKeyFile
}

func (p *KeyFileProvider) NewKDFParams() (*KDFParams, error) {
	return nil, nil
}

func (p *KeyFileProvider) Path() string {
	return p.keyPath
}

func (p *KeyFileProvider) DeriveKey(_ *KDFParams) ([]byte, error) {
	raw, err := os.ReadFile(p.keyPath)
	if err == nil {
		if len(raw) != KeySize {
			ZeroBytes(raw)
			return nil, ErrInvalidKey
		}
		return raw, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("vault: read keyfile: %w", err)
	}

	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		ZeroBytes(key)
		return nil, fmt.Errorf("vault: generate master key: %w", err)
	}

	if err := WriteFileExclusive0600(p.keyPath, key); err != nil {
		ZeroBytes(key)
		if errors.Is(err, os.ErrExist) {
			existing, rErr := os.ReadFile(p.keyPath)
			if rErr != nil {
				return nil, fmt.Errorf("vault: read concurrently created keyfile: %w", rErr)
			}
			if len(existing) != KeySize {
				ZeroBytes(existing)
				return nil, ErrInvalidKey
			}
			return existing, nil
		}
		return nil, fmt.Errorf("vault: write keyfile: %w", err)
	}
	return key, nil
}

// PassphraseProvider derives a 32-byte AES-256 master key using scrypt(N=32768, r=8, p=1).
type PassphraseProvider struct {
	mu         sync.RWMutex
	passphrase []byte
	n, r, p    int
}

func NewPassphraseProvider(passphrase string) (*PassphraseProvider, error) {
	if len(passphrase) == 0 {
		return nil, ErrInvalidKey
	}
	return NewPassphraseProviderBytes([]byte(passphrase))
}

func NewPassphraseProviderBytes(passphrase []byte) (*PassphraseProvider, error) {
	if len(passphrase) == 0 {
		return nil, ErrInvalidKey
	}
	cp := make([]byte, len(passphrase))
	copy(cp, passphrase)
	return &PassphraseProvider{
		passphrase: cp,
		n:          ScryptN,
		r:          ScryptR,
		p:          ScryptP,
	}, nil
}

func (p *PassphraseProvider) Type() ProviderType {
	return ProviderPassphrase
}

func (p *PassphraseProvider) NewKDFParams() (*KDFParams, error) {
	salt := make([]byte, SaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("vault: generate scrypt salt: %w", err)
	}
	return &KDFParams{
		N:       p.n,
		R:       p.r,
		P:       p.p,
		SaltB64: base64.StdEncoding.EncodeToString(salt),
	}, nil
}

func (p *PassphraseProvider) DeriveKey(params *KDFParams) ([]byte, error) {
	salt, err := validateKDFParams(params)
	if err != nil {
		return nil, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.passphrase) == 0 {
		return nil, ErrClosed
	}

	derived, err := scrypt.Key(p.passphrase, salt, params.N, params.R, params.P, KeySize)
	if err != nil {
		return nil, ErrInvalidKey
	}
	return derived, nil
}

// Close zeroes the stored passphrase bytes in memory.
func (p *PassphraseProvider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	ZeroBytes(p.passphrase)
	p.passphrase = nil
}

// KeychainStore abstracts macOS Keychain (or an in-memory test implementation).
type KeychainStore interface {
	GetMasterKey() ([]byte, error)
	SetMasterKey(key []byte) error
}

// KeychainProvider retrieves or initializes a 32-byte master key in a KeychainStore.
type KeychainProvider struct {
	store KeychainStore
}

func NewKeychainProvider(store KeychainStore) (*KeychainProvider, error) {
	if store == nil {
		return nil, ErrInvalidKey
	}
	return &KeychainProvider{store: store}, nil
}

func (p *KeychainProvider) Type() ProviderType {
	return ProviderKeychain
}

func (p *KeychainProvider) NewKDFParams() (*KDFParams, error) {
	return nil, nil
}

func (p *KeychainProvider) DeriveKey(_ *KDFParams) ([]byte, error) {
	key, err := p.store.GetMasterKey()
	if err == nil {
		if len(key) != KeySize {
			ZeroBytes(key)
			return nil, ErrInvalidKey
		}
		cp := make([]byte, KeySize)
		copy(cp, key)
		ZeroBytes(key)
		return cp, nil
	}
	if !errors.Is(err, ErrKeyNotFound) {
		return nil, fmt.Errorf("vault: keychain get: %w", err)
	}

	generated := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, generated); err != nil {
		ZeroBytes(generated)
		return nil, fmt.Errorf("vault: generate keychain master key: %w", err)
	}
	toStore := make([]byte, KeySize)
	copy(toStore, generated)
	if err := p.store.SetMasterKey(toStore); err != nil {
		ZeroBytes(generated)
		ZeroBytes(toStore)
		return nil, fmt.Errorf("vault: keychain set: %w", err)
	}
	return generated, nil
}

// StaticKeyProvider uses a pre-injected 32-byte master key (e.g., bridged over an unnamed stdin pipe by macOS Swift).
type StaticKeyProvider struct {
	mu  sync.RWMutex
	key []byte
}

func NewStaticKeyProvider(key []byte) (*StaticKeyProvider, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	cp := make([]byte, KeySize)
	copy(cp, key)
	return &StaticKeyProvider{key: cp}, nil
}

func NewStaticKeyProviderFromReader(r io.Reader) (*StaticKeyProvider, error) {
	key, err := ReadKeyFromReader(r)
	if err != nil {
		return nil, err
	}
	defer ZeroBytes(key)
	return NewStaticKeyProvider(key)
}

func (p *StaticKeyProvider) Type() ProviderType {
	return ProviderKeychain
}

func (p *StaticKeyProvider) NewKDFParams() (*KDFParams, error) {
	return nil, nil
}

func (p *StaticKeyProvider) DeriveKey(_ *KDFParams) ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.key) != KeySize {
		return nil, ErrClosed
	}
	cp := make([]byte, KeySize)
	copy(cp, p.key)
	return cp, nil
}

// Close zeroes the stored key bytes in memory.
func (p *StaticKeyProvider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	ZeroBytes(p.key)
	p.key = nil
}

// ReadKeyFromReader reads a 32-byte master key from r (bounded to 4096 bytes) accepting:
//  1. Exact 32 raw bytes (checked FIRST before whitespace trimming so keys starting/ending with whitespace bytes are preserved)
//  2. 64-character hex string (whitespace trimmed)
//  3. Standard / RawStandard / URL / RawURL base64 decoding to exactly 32 bytes (whitespace trimmed)
func ReadKeyFromReader(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, ErrInvalidKey
	}
	raw, err := io.ReadAll(io.LimitReader(r, 4097))
	if err != nil {
		ZeroBytes(raw)
		return nil, ErrInvalidKey
	}
	defer ZeroBytes(raw)

	if len(raw) == 0 || len(raw) > 4096 {
		return nil, ErrInvalidKey
	}

	// 1. Exact 32 raw bytes before any trimming.
	if len(raw) == KeySize {
		out := make([]byte, KeySize)
		copy(out, raw)
		return out, nil
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, ErrInvalidKey
	}

	// 2. 64-char hex.
	if len(trimmed) == KeySize*2 {
		if decoded, err := hex.DecodeString(string(trimmed)); err == nil && len(decoded) == KeySize {
			return decoded, nil
		}
	}

	// 3. Base64 variants.
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	encodedStr := string(trimmed)
	for _, enc := range encodings {
		if decoded, err := enc.DecodeString(encodedStr); err == nil && len(decoded) == KeySize {
			return decoded, nil
		}
	}

	return nil, ErrInvalidKey
}
