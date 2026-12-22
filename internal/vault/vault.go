package vault

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var validCredentialIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,127}$`)

// CredentialEntry holds sensitive material stored exclusively inside AES-256-GCM vault.enc.
type CredentialEntry struct {
	Password      string    `json:"password,omitempty"`
	Passphrase    string    `json:"passphrase,omitempty"`
	PrivateKey    string    `json:"private_key,omitempty"`
	WebhookSecret string    `json:"webhook_secret,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// CredentialFlags exposes non-secret presence indicators for API views.
type CredentialFlags struct {
	HasPassword      bool `json:"has_password"`
	HasPassphrase    bool `json:"has_passphrase"`
	HasPrivateKey    bool `json:"has_private_key"`
	HasWebhookSecret bool `json:"has_webhook_secret"`
}

func (e CredentialEntry) Flags() CredentialFlags {
	return CredentialFlags{
		HasPassword:      e.Password != "",
		HasPassphrase:    e.Passphrase != "",
		HasPrivateKey:    e.PrivateKey != "",
		HasWebhookSecret: e.WebhookSecret != "",
	}
}

func (e CredentialEntry) IsEmpty() bool {
	return e.Password == "" && e.Passphrase == "" && e.PrivateKey == "" && e.WebhookSecret == ""
}

// GenerateID creates a random opaque credential reference (cred_<24hex>).
func GenerateID() (string, error) {
	b := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", fmt.Errorf("vault: generate credential id: %w", err)
	}
	return "cred_" + hex.EncodeToString(b), nil
}

// ValidateID checks that id is a safe non-empty opaque identifier.
func ValidateID(id string) error {
	if !validCredentialIDRe.MatchString(id) {
		return ErrInvalidCredentialID
	}
	return nil
}

// Vault is a thread-safe AES-256-GCM encrypted credential store.
type Vault struct {
	mu        sync.RWMutex
	path      string
	provider  KeyProvider
	kdfParams *KDFParams
	masterKey []byte
	entries   map[string]*CredentialEntry
	closed    bool
}

// Open opens an existing encrypted vault or initializes a new empty vault at path.
func Open(path string, provider KeyProvider) (*Vault, error) {
	if strings.TrimSpace(path) == "" || provider == nil || !provider.Type().Valid() {
		return nil, ErrInvalidKey
	}
	if err := EnsureDir0700(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("vault: ensure directory: %w", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("vault: read vault file: %w", err)
		}

		// Initialize a new encrypted vault on disk immediately so salt & 0600 permissions are established.
		kdfParams, err := provider.NewKDFParams()
		if err != nil {
			return nil, err
		}
		key, err := provider.DeriveKey(kdfParams)
		if err != nil {
			return nil, err
		}
		if len(key) != KeySize {
			ZeroBytes(key)
			return nil, ErrInvalidKey
		}

		v := &Vault{
			path:      path,
			provider:  provider,
			kdfParams: kdfParams.clone(),
			masterKey: key,
			entries:   make(map[string]*CredentialEntry),
		}
		if err := v.persistLocked(); err != nil {
			ZeroBytes(v.masterKey)
			v.masterKey = nil
			return nil, err
		}
		return v, nil
	}

	env, nonce, ciphertext, err := parseEnvelope(raw, provider.Type())
	if err != nil {
		return nil, err
	}

	key, err := provider.DeriveKey(env.KDFParams)
	if err != nil {
		return nil, err
	}
	if len(key) != KeySize {
		ZeroBytes(key)
		return nil, ErrInvalidKey
	}

	plaintext, err := openEnvelope(key, env, nonce, ciphertext)
	if err != nil {
		ZeroBytes(key)
		return nil, err
	}
	defer ZeroBytes(plaintext)

	var payload vaultPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		ZeroBytes(key)
		return nil, ErrTamperedEnvelope
	}
	if payload.Version != PayloadVersion {
		ZeroBytes(key)
		return nil, ErrUnsupportedVersion
	}
	entries := payload.Entries
	if entries == nil {
		entries = make(map[string]*CredentialEntry)
	}

	return &Vault{
		path:      path,
		provider:  provider,
		kdfParams: env.KDFParams.clone(),
		masterKey: key,
		entries:   entries,
	}, nil
}

func (v *Vault) persistLocked() error {
	payload := vaultPayload{
		Version: PayloadVersion,
		Entries: v.entries,
	}
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("vault: marshal payload: %w", err)
	}
	defer ZeroBytes(plaintext)

	sealed, err := sealEnvelope(v.masterKey, v.provider.Type(), v.kdfParams, plaintext)
	if err != nil {
		return err
	}
	return WriteFileAtomic0600(v.path, sealed)
}

// Create generates a new opaque credential ID, stores entry, and atomically persists vault.enc.
func (v *Vault) Create(entry CredentialEntry) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return "", ErrClosed
	}

	var id string
	for i := 0; i < 8; i++ {
		cand, err := GenerateID()
		if err != nil {
			return "", err
		}
		if _, exists := v.entries[cand]; !exists {
			id = cand
			break
		}
	}
	if id == "" {
		return "", errors.New("vault: failed to generate unique credential id")
	}

	cp := entry
	cp.UpdatedAt = time.Now().UTC()
	v.entries[id] = &cp

	if err := v.persistLocked(); err != nil {
		delete(v.entries, id)
		return "", err
	}
	return id, nil
}

// Put inserts or replaces the credential under id and atomically persists vault.enc.
func (v *Vault) Put(id string, entry CredentialEntry) error {
	if err := ValidateID(id); err != nil {
		return err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}

	prev, existed := v.entries[id]
	cp := entry
	cp.UpdatedAt = time.Now().UTC()
	v.entries[id] = &cp

	if err := v.persistLocked(); err != nil {
		if existed {
			v.entries[id] = prev
		} else {
			delete(v.entries, id)
		}
		return err
	}
	return nil
}

// Get returns a value copy of the stored credential entry.
func (v *Vault) Get(id string) (CredentialEntry, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed {
		return CredentialEntry{}, ErrClosed
	}
	e, ok := v.entries[id]
	if !ok || e == nil {
		return CredentialEntry{}, ErrNotFound
	}
	return *e, nil
}

// Update replaces an existing credential entry (returning ErrNotFound if absent).
func (v *Vault) Update(id string, entry CredentialEntry) error {
	if err := ValidateID(id); err != nil {
		return err
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	prev, ok := v.entries[id]
	if !ok || prev == nil {
		return ErrNotFound
	}

	cp := entry
	cp.UpdatedAt = time.Now().UTC()
	v.entries[id] = &cp

	if err := v.persistLocked(); err != nil {
		v.entries[id] = prev
		return err
	}
	return nil
}

// Patch performs an atomic read-modify-write update on an existing credential entry.
func (v *Vault) Patch(id string, fn func(*CredentialEntry) error) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	if fn == nil {
		return errors.New("vault: nil patch function")
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	prev, ok := v.entries[id]
	if !ok || prev == nil {
		return ErrNotFound
	}

	next := *prev
	if err := fn(&next); err != nil {
		return err
	}
	next.UpdatedAt = time.Now().UTC()
	v.entries[id] = &next

	if err := v.persistLocked(); err != nil {
		v.entries[id] = prev
		return err
	}
	return nil
}

// Delete removes an existing credential entry (returning ErrNotFound if absent) and persists vault.enc.
func (v *Vault) Delete(id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	prev, ok := v.entries[id]
	if !ok {
		return ErrNotFound
	}
	delete(v.entries, id)
	if err := v.persistLocked(); err != nil {
		v.entries[id] = prev
		return err
	}
	return nil
}

// HasFlags returns non-secret presence indicators for id (all false when closed, empty, or absent).
func (v *Vault) HasFlags(id string) CredentialFlags {
	if id == "" {
		return CredentialFlags{}
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed {
		return CredentialFlags{}
	}
	e, ok := v.entries[id]
	if !ok || e == nil {
		return CredentialFlags{}
	}
	return e.Flags()
}

// ListIDs returns a lexicographically sorted slice of all stored credential IDs.
func (v *Vault) ListIDs() []string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed || len(v.entries) == 0 {
		return []string{}
	}
	ids := make([]string, 0, len(v.entries))
	for id := range v.entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// LoadedSecrets returns deduplicated, longest-first secret strings currently in the vault
// for diagnostic log redaction. Includes multi-line PEM blocks and non-header PEM body lines.
func (v *Vault) LoadedSecrets() []string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed || len(v.entries) == 0 {
		return nil
	}

	seen := make(map[string]struct{})
	add := func(s string) {
		if s == "" {
			return
		}
		seen[s] = struct{}{}
	}
	addScalar := func(s string) {
		if s == "" {
			return
		}
		add(s)
		if trimmed := strings.TrimSpace(s); trimmed != "" && trimmed != s {
			add(trimmed)
		}
	}

	for _, e := range v.entries {
		if e == nil {
			continue
		}
		addScalar(e.Password)
		addScalar(e.Passphrase)
		addScalar(e.WebhookSecret)

		if e.PrivateKey != "" {
			add(e.PrivateKey)
			norm := strings.ReplaceAll(e.PrivateKey, "\r\n", "\n")
			add(norm)
			if trimmed := strings.TrimSpace(norm); trimmed != "" {
				add(trimmed)
			}
			for _, rawLine := range strings.Split(norm, "\n") {
				line := strings.TrimSpace(rawLine)
				if line == "" {
					continue
				}
				if strings.HasPrefix(line, "-----BEGIN ") ||
					strings.HasPrefix(line, "-----END ") ||
					strings.HasPrefix(line, "Proc-Type:") ||
					strings.HasPrefix(line, "DEK-Info:") {
					continue
				}
				if len(line) >= 4 {
					add(line)
				}
			}
		}
	}

	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})
	return out
}

// RotateKey re-encrypts the vault atomically under newProvider (generating a fresh salt if passphrase-based).
func (v *Vault) RotateKey(newProvider KeyProvider) error {
	if newProvider == nil || !newProvider.Type().Valid() {
		return ErrInvalidKey
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}

	newParams, err := newProvider.NewKDFParams()
	if err != nil {
		return err
	}
	newKey, err := newProvider.DeriveKey(newParams)
	if err != nil {
		return err
	}
	if len(newKey) != KeySize {
		ZeroBytes(newKey)
		return ErrInvalidKey
	}

	payload := vaultPayload{
		Version: PayloadVersion,
		Entries: v.entries,
	}
	plaintext, err := json.Marshal(payload)
	if err != nil {
		ZeroBytes(newKey)
		return fmt.Errorf("vault: marshal payload: %w", err)
	}
	defer ZeroBytes(plaintext)

	sealed, err := sealEnvelope(newKey, newProvider.Type(), newParams, plaintext)
	if err != nil {
		ZeroBytes(newKey)
		return err
	}
	if err := WriteFileAtomic0600(v.path, sealed); err != nil {
		ZeroBytes(newKey)
		return err
	}

	ZeroBytes(v.masterKey)
	v.masterKey = newKey
	v.provider = newProvider
	v.kdfParams = newParams.clone()
	return nil
}

func (v *Vault) ProviderType() ProviderType {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.provider == nil {
		return ""
	}
	return v.provider.Type()
}

func (v *Vault) Path() string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.path
}

// Close zeroes the in-memory master key and releases loaded credentials. Idempotent.
func (v *Vault) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	ZeroBytes(v.masterKey)
	v.masterKey = nil
	v.entries = nil
	v.kdfParams = nil
	v.closed = true
	return nil
}
