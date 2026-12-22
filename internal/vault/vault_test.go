package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type memoryKeychain struct {
	mu  sync.Mutex
	key []byte
}

func (m *memoryKeychain) GetMasterKey() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.key) == 0 {
		return nil, ErrKeyNotFound
	}
	cp := make([]byte, len(m.key))
	copy(cp, m.key)
	return cp, nil
}

func (m *memoryKeychain) SetMasterKey(key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(key))
	copy(cp, key)
	m.key = cp
	return nil
}

const samplePEMKey = "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
	"b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW\n" +
	"QyNTUxOQAAACBTestSecretBodyLineTwo1234567890ABCDEFGHIJKLMNOPQRSTUVWX\n" +
	"-----END OPENSSH PRIVATE KEY-----\n"

func TestVault_CRUD_AllProvidersAndPermissions(t *testing.T) {
	makeProviders := func(t *testing.T, dir string) []struct {
		name     string
		provider KeyProvider
		wantType ProviderType
		keyFile  string
	} {
		kfPath := filepath.Join(dir, "kf", DefaultKeyFilename)
		kf, err := NewKeyFileProvider(kfPath)
		if err != nil {
			t.Fatalf("NewKeyFileProvider: %v", err)
		}
		pp, err := NewPassphraseProvider("correct-horse-battery-staple-99!")
		if err != nil {
			t.Fatalf("NewPassphraseProvider: %v", err)
		}
		kcStore := &memoryKeychain{}
		kc, err := NewKeychainProvider(kcStore)
		if err != nil {
			t.Fatalf("NewKeychainProvider: %v", err)
		}
		rawKey := make([]byte, KeySize)
		if _, err := rand.Read(rawKey); err != nil {
			t.Fatalf("rand.Read: %v", err)
		}
		sk, err := NewStaticKeyProvider(rawKey)
		if err != nil {
			t.Fatalf("NewStaticKeyProvider: %v", err)
		}

		return []struct {
			name     string
			provider KeyProvider
			wantType ProviderType
			keyFile  string
		}{
			{name: "keyfile", provider: kf, wantType: ProviderKeyFile, keyFile: kfPath},
			{name: "passphrase", provider: pp, wantType: ProviderPassphrase},
			{name: "keychain", provider: kc, wantType: ProviderKeychain},
			{name: "static_keychain", provider: sk, wantType: ProviderKeychain},
		}
	}

	root := t.TempDir()
	for _, tc := range makeProviders(t, root) {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := filepath.Join(root, tc.name)
			vaultPath := filepath.Join(dataDir, DefaultVaultFilename)

			v, err := Open(vaultPath, tc.provider)
			if err != nil {
				t.Fatalf("Open(new): %v", err)
			}
			if v.ProviderType() != tc.wantType {
				t.Fatalf("ProviderType = %s, want %s", v.ProviderType(), tc.wantType)
			}

			// Verify 0700 dir and 0600 file perms
			dirInfo, err := os.Stat(dataDir)
			if err != nil {
				t.Fatalf("stat dir: %v", err)
			}
			if perm := dirInfo.Mode().Perm(); perm != 0o700 {
				t.Fatalf("dir perm = %04o, want 0700", perm)
			}
			fileInfo, err := os.Stat(vaultPath)
			if err != nil {
				t.Fatalf("stat vault.enc: %v", err)
			}
			if perm := fileInfo.Mode().Perm(); perm != 0o600 {
				t.Fatalf("vault.enc perm = %04o, want 0600", perm)
			}
			if tc.keyFile != "" {
				kfInfo, err := os.Stat(tc.keyFile)
				if err != nil {
					t.Fatalf("stat vault.key: %v", err)
				}
				if perm := kfInfo.Mode().Perm(); perm != 0o600 {
					t.Fatalf("vault.key perm = %04o, want 0600", perm)
				}
			}

			// Create
			secretEntry := CredentialEntry{
				Password:      "S3cr3t-Host-Pass!@#",
				Passphrase:    "Key-Passphrase-XYZ",
				PrivateKey:    samplePEMKey,
				WebhookSecret: "whsec_super_secret_token_98765",
			}
			id, err := v.Create(secretEntry)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if !strings.HasPrefix(id, "cred_") {
				t.Fatalf("unexpected generated id: %q", id)
			}

			// Inspect raw vault.enc for ZERO plaintext leakage
			raw1, err := os.ReadFile(vaultPath)
			if err != nil {
				t.Fatalf("read vault.enc: %v", err)
			}
			for _, secret := range []string{
				secretEntry.Password,
				secretEntry.Passphrase,
				secretEntry.WebhookSecret,
				"OPENSSH PRIVATE KEY",
				"b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW",
				"QyNTUxOQAAACBTestSecretBodyLineTwo1234567890ABCDEFGHIJKLMNOPQRSTUVWX",
			} {
				if bytes.Contains(raw1, []byte(secret)) {
					t.Fatalf("vault.enc leaked plaintext secret %q!", secret)
				}
			}

			var env1 Envelope
			if err := json.Unmarshal(raw1, &env1); err != nil {
				t.Fatalf("unmarshal env1: %v", err)
			}

			// Get & HasFlags
			got, err := v.Get(id)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Password != secretEntry.Password || got.PrivateKey != secretEntry.PrivateKey {
				t.Fatalf("Get mismatch: %+v", got)
			}
			flags := v.HasFlags(id)
			if !flags.HasPassword || !flags.HasPassphrase || !flags.HasPrivateKey || !flags.HasWebhookSecret {
				t.Fatalf("HasFlags mismatch: %+v", flags)
			}
			if empty := v.HasFlags("missing"); empty != (CredentialFlags{}) {
				t.Fatalf("missing HasFlags should be all false, got %+v", empty)
			}

			// Patch & fresh nonce check
			if err := v.Patch(id, func(e *CredentialEntry) error {
				e.Password = "Updated-Pass-456!"
				return nil
			}); err != nil {
				t.Fatalf("Patch: %v", err)
			}
			raw2, err := os.ReadFile(vaultPath)
			if err != nil {
				t.Fatalf("read vault.enc 2: %v", err)
			}
			var env2 Envelope
			if err := json.Unmarshal(raw2, &env2); err != nil {
				t.Fatalf("unmarshal env2: %v", err)
			}
			if env1.NonceB64 == env2.NonceB64 {
				t.Fatal("consecutive writes MUST generate a fresh 96-bit nonce")
			}
			if env1.CiphertextB64 == env2.CiphertextB64 {
				t.Fatal("consecutive writes MUST produce distinct ciphertexts")
			}

			// Put + Update + ListIDs
			if err := v.Put("cred_custom_01", CredentialEntry{Password: "pw2"}); err != nil {
				t.Fatalf("Put: %v", err)
			}
			if err := v.Update("cred_custom_01", CredentialEntry{Password: "pw2-updated"}); err != nil {
				t.Fatalf("Update: %v", err)
			}
			ids := v.ListIDs()
			if len(ids) != 2 {
				t.Fatalf("ListIDs len = %d, want 2", len(ids))
			}

			// LoadedSecrets
			secrets := v.LoadedSecrets()
			if len(secrets) == 0 {
				t.Fatal("LoadedSecrets returned empty")
			}
			// Verify longest-first ordering
			for i := 1; i < len(secrets); i++ {
				if len(secrets[i]) > len(secrets[i-1]) {
					t.Fatalf("LoadedSecrets not sorted longest-first at index %d", i)
				}
			}
			joined := strings.Join(secrets, "\n")
			if !strings.Contains(joined, "Updated-Pass-456!") ||
				!strings.Contains(joined, "QyNTUxOQAAACBTestSecretBodyLineTwo1234567890ABCDEFGHIJKLMNOPQRSTUVWX") {
				t.Fatalf("LoadedSecrets missing expected secrets: %v", secrets)
			}

			// Close and reopen from disk
			if err := v.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			// Closed vault returns ErrClosed and nil LoadedSecrets
			if _, err := v.Get(id); !errors.Is(err, ErrClosed) {
				t.Fatalf("Get after Close = %v, want ErrClosed", err)
			}
			if v.LoadedSecrets() != nil {
				t.Fatal("LoadedSecrets after Close must be nil")
			}

			v2, err := Open(vaultPath, tc.provider)
			if err != nil {
				t.Fatalf("Re-open: %v", err)
			}
			defer v2.Close()

			got2, err := v2.Get(id)
			if err != nil {
				t.Fatalf("Get after reopen: %v", err)
			}
			if got2.Password != "Updated-Pass-456!" || got2.WebhookSecret != secretEntry.WebhookSecret {
				t.Fatalf("Reopen payload mismatch: %+v", got2)
			}

			// Delete
			if err := v2.Delete("cred_custom_01"); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, err := v2.Get("cred_custom_01"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestVault_TamperDetectionAndAADBinding(t *testing.T) {
	dir := t.TempDir()
	vaultPath := filepath.Join(dir, DefaultVaultFilename)

	// 1. Passphrase vault wrong passphrase & bit-flip tests
	ppGood, _ := NewPassphraseProvider("strong-passphrase-1")
	v, err := Open(vaultPath, ppGood)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := v.Put("cred_1", CredentialEntry{Password: "top-secret"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	_ = v.Close()

	origBytes, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatalf("read vault.enc: %v", err)
	}

	// Wrong passphrase -> ErrDecryptionFailed
	ppWrong, _ := NewPassphraseProvider("wrong-passphrase-2")
	if _, err := Open(vaultPath, ppWrong); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("wrong passphrase err = %v, want ErrDecryptionFailed", err)
	}

	mutateAndTest := func(name string, mutate func(env *Envelope), provider KeyProvider, wantErr error) {
		t.Helper()
		var env Envelope
		if err := json.Unmarshal(origBytes, &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		mutate(&env)
		b, err := json.MarshalIndent(env, "", "  ")
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		p := filepath.Join(dir, name+".enc")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		_, err = Open(p, provider)
		if !errors.Is(err, wantErr) {
			t.Fatalf("%s: got err=%v, want %v", name, err, wantErr)
		}
	}

	flipB64 := func(s string) string {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("decode b64: %v", err)
		}
		raw[0] ^= 0x01
		return base64.StdEncoding.EncodeToString(raw)
	}

	mutateAndTest("flip_ciphertext", func(e *Envelope) { e.CiphertextB64 = flipB64(e.CiphertextB64) }, ppGood, ErrDecryptionFailed)
	mutateAndTest("flip_nonce", func(e *Envelope) { e.NonceB64 = flipB64(e.NonceB64) }, ppGood, ErrDecryptionFailed)
	mutateAndTest("flip_salt", func(e *Envelope) { e.KDFParams.SaltB64 = flipB64(e.KDFParams.SaltB64) }, ppGood, ErrDecryptionFailed)
	mutateAndTest("bad_version", func(e *Envelope) { e.Version = 2 }, ppGood, ErrUnsupportedVersion)
	mutateAndTest("provider_mismatch", func(e *Envelope) { e.KeyProvider = ProviderKeyFile; e.KDF = ""; e.KDFParams = nil }, ppGood, ErrProviderMismatch)
	mutateAndTest("truncated_ct", func(e *Envelope) { e.CiphertextB64 = base64.StdEncoding.EncodeToString([]byte("short")) }, ppGood, ErrTamperedEnvelope)
	mutateAndTest("bad_nonce_len", func(e *Envelope) { e.NonceB64 = base64.StdEncoding.EncodeToString([]byte("short")) }, ppGood, ErrTamperedEnvelope)
	mutateAndTest("bad_kdf_n", func(e *Envelope) { e.KDFParams.N = 1024 }, ppGood, ErrTamperedEnvelope)

	// Unknown JSON field & trailing bytes
	unknownPath := filepath.Join(dir, "unknown.enc")
	_ = os.WriteFile(unknownPath, []byte(`{"version":1,"key_provider":"passphrase","extra":true}`), 0o600)
	if _, err := Open(unknownPath, ppGood); !errors.Is(err, ErrTamperedEnvelope) {
		t.Fatalf("unknown field err = %v, want ErrTamperedEnvelope", err)
	}
	trailingPath := filepath.Join(dir, "trailing.enc")
	_ = os.WriteFile(trailingPath, append(append([]byte{}, origBytes...), []byte(" {}")...), 0o600)
	if _, err := Open(trailingPath, ppGood); !errors.Is(err, ErrTamperedEnvelope) {
		t.Fatalf("trailing json err = %v, want ErrTamperedEnvelope", err)
	}

	// 2. AAD mismatch proof: same exact 32-byte master key, forged key_provider from "keyfile" -> "keychain"
	sharedKey := make([]byte, KeySize)
	_, _ = rand.Read(sharedKey)
	kfPath := filepath.Join(dir, "aad.key")
	_ = WriteFileAtomic0600(kfPath, sharedKey)

	kfProv, _ := NewKeyFileProvider(kfPath)
	aadVaultPath := filepath.Join(dir, "aad.enc")
	av, err := Open(aadVaultPath, kfProv)
	if err != nil {
		t.Fatalf("Open aad vault: %v", err)
	}
	_ = av.Put("cred_aad", CredentialEntry{Password: "aad-test"})
	_ = av.Close()

	aadRaw, _ := os.ReadFile(aadVaultPath)
	var aadEnv Envelope
	_ = json.Unmarshal(aadRaw, &aadEnv)
	aadEnv.KeyProvider = ProviderKeychain // forge provider while keeping same raw 32-byte key!
	forgedBytes, _ := json.Marshal(aadEnv)
	forgedPath := filepath.Join(dir, "aad_forged.enc")
	_ = os.WriteFile(forgedPath, forgedBytes, 0o600)

	skProv, _ := NewStaticKeyProvider(sharedKey)
	if _, err := Open(forgedPath, skProv); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("forged AAD provider with identical key must fail GCM auth: got %v, want ErrDecryptionFailed", err)
	}
}

func TestVault_RotateKeyAndProviderMigration(t *testing.T) {
	dir := t.TempDir()
	vaultPath := filepath.Join(dir, DefaultVaultFilename)
	kfPath := filepath.Join(dir, DefaultKeyFilename)

	kf, _ := NewKeyFileProvider(kfPath)
	v, err := Open(vaultPath, kf)
	if err != nil {
		t.Fatalf("Open keyfile: %v", err)
	}
	if err := v.Put("cred_rot", CredentialEntry{Password: "rotate-me"}); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Migrate keyfile -> passphrase 1
	pp1, _ := NewPassphraseProvider("passphrase-one")
	if err := v.RotateKey(pp1); err != nil {
		t.Fatalf("RotateKey -> pp1: %v", err)
	}
	raw1, _ := os.ReadFile(vaultPath)
	var env1 Envelope
	_ = json.Unmarshal(raw1, &env1)
	if env1.KeyProvider != ProviderPassphrase || env1.KDFParams == nil {
		t.Fatalf("unexpected envelope after pp1 rotation: %+v", env1)
	}

	// Rotate passphrase 1 -> passphrase 2 (fresh salt!)
	pp2, _ := NewPassphraseProvider("passphrase-two")
	if err := v.RotateKey(pp2); err != nil {
		t.Fatalf("RotateKey -> pp2: %v", err)
	}
	raw2, _ := os.ReadFile(vaultPath)
	var env2 Envelope
	_ = json.Unmarshal(raw2, &env2)
	if env1.KDFParams.SaltB64 == env2.KDFParams.SaltB64 {
		t.Fatal("RotateKey must generate a fresh scrypt salt")
	}

	// Migrate passphrase 2 -> keychain
	kc := &memoryKeychain{}
	kcp, _ := NewKeychainProvider(kc)
	if err := v.RotateKey(kcp); err != nil {
		t.Fatalf("RotateKey -> keychain: %v", err)
	}
	_ = v.Close()

	// Old passphrase fails with ErrProviderMismatch; keychain succeeds
	if _, err := Open(vaultPath, pp2); !errors.Is(err, ErrProviderMismatch) {
		t.Fatalf("opening keychain vault with passphrase = %v, want ErrProviderMismatch", err)
	}
	v2, err := Open(vaultPath, kcp)
	if err != nil {
		t.Fatalf("reopen keychain vault: %v", err)
	}
	defer v2.Close()
	got, err := v2.Get("cred_rot")
	if err != nil || got.Password != "rotate-me" {
		t.Fatalf("credential lost after rotation: got=%+v err=%v", got, err)
	}
}

func TestReadKeyFromReader(t *testing.T) {
	// Raw 32-byte key starting with space and ending with newline (must NOT be trimmed!)
	raw32 := make([]byte, KeySize)
	_, _ = rand.Read(raw32)
	raw32[0] = ' '
	raw32[KeySize-1] = '\n'

	gotRaw, err := ReadKeyFromReader(bytes.NewReader(raw32))
	if err != nil {
		t.Fatalf("ReadKeyFromReader(raw32): %v", err)
	}
	if !bytes.Equal(gotRaw, raw32) {
		t.Fatal("raw32 key mismatch (whitespace bytes may have been trimmed)")
	}

	// 64-char hex with trailing newline
	hexStr := hex.EncodeToString(raw32) + "\n"
	gotHex, err := ReadKeyFromReader(strings.NewReader(hexStr))
	if err != nil || !bytes.Equal(gotHex, raw32) {
		t.Fatalf("ReadKeyFromReader(hex): err=%v match=%v", err, bytes.Equal(gotHex, raw32))
	}

	// Standard base64
	b64Std := "  " + base64.StdEncoding.EncodeToString(raw32) + "\r\n"
	gotStd, err := ReadKeyFromReader(strings.NewReader(b64Std))
	if err != nil || !bytes.Equal(gotStd, raw32) {
		t.Fatalf("ReadKeyFromReader(b64std): err=%v", err)
	}

	// Raw URL base64
	b64RawURL := base64.RawURLEncoding.EncodeToString(raw32)
	gotURL, err := ReadKeyFromReader(strings.NewReader(b64RawURL))
	if err != nil || !bytes.Equal(gotURL, raw32) {
		t.Fatalf("ReadKeyFromReader(b64url): err=%v", err)
	}

	// Invalid inputs
	for _, bad := range []string{"", "too-short", strings.Repeat("a", 5000), "not-valid-base64-or-hex-32-bytes!!!"} {
		if _, err := ReadKeyFromReader(strings.NewReader(bad)); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("ReadKeyFromReader(%q) = %v, want ErrInvalidKey", bad[:min(len(bad), 20)], err)
		}
	}

	// StaticKeyProviderFromReader
	skp, err := NewStaticKeyProviderFromReader(strings.NewReader(hexStr))
	if err != nil {
		t.Fatalf("NewStaticKeyProviderFromReader: %v", err)
	}
	k, err := skp.DeriveKey(nil)
	if err != nil || !bytes.Equal(k, raw32) {
		t.Fatalf("DeriveKey mismatch: err=%v", err)
	}
	skp.Close()
	if _, err := skp.DeriveKey(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("DeriveKey after Close = %v, want ErrClosed", err)
	}
}

func TestZeroBytes(t *testing.T) {
	b := []byte("super-secret-bytes-123456")
	ZeroBytes(b)
	for i, v := range b {
		if v != 0 {
			t.Fatalf("ZeroBytes left non-zero byte at %d: %d", i, v)
		}
	}
}

func TestVault_ConcurrentAccessRace(t *testing.T) {
	dir := t.TempDir()
	kf, _ := NewKeyFileProvider(filepath.Join(dir, DefaultKeyFilename))
	v, err := Open(filepath.Join(dir, DefaultVaultFilename), kf)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer v.Close()

	const workers = 8
	const iters = 15
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				id := fmt.Sprintf("cred_w%d_%d", workerID, i)
				if err := v.Put(id, CredentialEntry{Password: fmt.Sprintf("pw-%d-%d", workerID, i)}); err != nil {
					errCh <- err
					return
				}
				if _, err := v.Get(id); err != nil {
					errCh <- err
					return
				}
				_ = v.HasFlags(id)
				_ = v.ListIDs()
				_ = v.LoadedSecrets()
				if err := v.Patch(id, func(e *CredentialEntry) error {
					e.Passphrase = "pp"
					return nil
				}); err != nil {
					errCh <- err
					return
				}
				if i%3 == 0 {
					_ = v.Delete(id)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent vault error: %v", err)
	}
}
