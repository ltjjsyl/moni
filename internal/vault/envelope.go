package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

const (
	EnvelopeVersion      = 1
	PayloadVersion       = 1
	KeySize              = 32 // AES-256
	NonceSize            = 12 // 96-bit standard AES-GCM nonce
	SaltSize             = 32 // 256-bit scrypt salt
	ScryptN              = 32768
	ScryptR              = 8
	ScryptP              = 1
	KDFScrypt            = "scrypt"
	DefaultVaultFilename = "vault.enc"
	DefaultKeyFilename   = "vault.key"

	gcmTagSize = 16

	// Defensive KDF bounds against maliciously crafted envelopes (DoS protection).
	minScryptN = 16384
	maxScryptN = 1 << 20
	minScryptR = 1
	maxScryptR = 32
	minScryptP = 1
	maxScryptP = 16
)

type ProviderType string

const (
	ProviderKeyFile    ProviderType = "keyfile"
	ProviderPassphrase ProviderType = "passphrase"
	ProviderKeychain   ProviderType = "keychain"
)

func (p ProviderType) Valid() bool {
	return p == ProviderKeyFile || p == ProviderPassphrase || p == ProviderKeychain
}

type KDFParams struct {
	N       int    `json:"n"`
	R       int    `json:"r"`
	P       int    `json:"p"`
	SaltB64 string `json:"salt_b64"`
}

func (k *KDFParams) clone() *KDFParams {
	if k == nil {
		return nil
	}
	cp := *k
	return &cp
}

type Envelope struct {
	Version       int          `json:"version"`
	KeyProvider   ProviderType `json:"key_provider"`
	KDF           string       `json:"kdf,omitempty"`
	KDFParams     *KDFParams   `json:"kdf_params,omitempty"`
	NonceB64      string       `json:"nonce_b64"`
	CiphertextB64 string       `json:"ciphertext_b64"`
}

type vaultPayload struct {
	Version int                         `json:"version"`
	Entries map[string]*CredentialEntry `json:"entries"`
}

func buildAAD(version int, provider ProviderType) []byte {
	return []byte(fmt.Sprintf("v%d|%s", version, provider))
}

func isPowerOfTwo(n int) bool {
	return n > 0 && (n&(n-1)) == 0
}

func validateKDFParams(params *KDFParams) ([]byte, error) {
	if params == nil {
		return nil, ErrTamperedEnvelope
	}
	if !isPowerOfTwo(params.N) || params.N < minScryptN || params.N > maxScryptN {
		return nil, ErrTamperedEnvelope
	}
	if params.R < minScryptR || params.R > maxScryptR {
		return nil, ErrTamperedEnvelope
	}
	if params.P < minScryptP || params.P > maxScryptP {
		return nil, ErrTamperedEnvelope
	}
	salt, err := base64.StdEncoding.DecodeString(params.SaltB64)
	if err != nil || len(salt) != SaltSize {
		return nil, ErrTamperedEnvelope
	}
	return salt, nil
}

func sealEnvelope(key []byte, provider ProviderType, kdfParams *KDFParams, plaintext []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	if !provider.Valid() {
		return nil, ErrProviderMismatch
	}
	if provider == ProviderPassphrase {
		if _, err := validateKDFParams(kdfParams); err != nil {
			return nil, err
		}
	}

	nonce := make([]byte, NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("vault: generate nonce: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrInvalidKey
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || gcm.NonceSize() != NonceSize {
		return nil, ErrInvalidKey
	}

	aad := buildAAD(EnvelopeVersion, provider)
	ciphertext := gcm.Seal(nil, nonce, plaintext, aad)

	env := Envelope{
		Version:       EnvelopeVersion,
		KeyProvider:   provider,
		NonceB64:      base64.StdEncoding.EncodeToString(nonce),
		CiphertextB64: base64.StdEncoding.EncodeToString(ciphertext),
	}
	if provider == ProviderPassphrase {
		env.KDF = KDFScrypt
		env.KDFParams = kdfParams.clone()
	}

	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("vault: marshal envelope: %w", err)
	}
	return append(out, '\n'), nil
}

func parseEnvelope(raw []byte, expectedProvider ProviderType) (*Envelope, []byte, []byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var env Envelope
	if err := dec.Decode(&env); err != nil {
		return nil, nil, nil, ErrTamperedEnvelope
	}
	// Reject any trailing JSON tokens or garbage bytes.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, nil, nil, ErrTamperedEnvelope
	}

	if env.Version != EnvelopeVersion {
		return nil, nil, nil, ErrUnsupportedVersion
	}
	if !env.KeyProvider.Valid() {
		return nil, nil, nil, ErrTamperedEnvelope
	}
	if env.KeyProvider != expectedProvider {
		return nil, nil, nil, ErrProviderMismatch
	}

	if expectedProvider == ProviderPassphrase {
		if env.KDF != KDFScrypt {
			return nil, nil, nil, ErrTamperedEnvelope
		}
		if _, err := validateKDFParams(env.KDFParams); err != nil {
			return nil, nil, nil, err
		}
	} else {
		if env.KDF != "" || env.KDFParams != nil {
			return nil, nil, nil, ErrTamperedEnvelope
		}
	}

	nonce, err := base64.StdEncoding.DecodeString(env.NonceB64)
	if err != nil || len(nonce) != NonceSize {
		return nil, nil, nil, ErrTamperedEnvelope
	}
	ciphertext, err := base64.StdEncoding.DecodeString(env.CiphertextB64)
	if err != nil || len(ciphertext) < gcmTagSize {
		return nil, nil, nil, ErrTamperedEnvelope
	}
	return &env, nonce, ciphertext, nil
}

func openEnvelope(key []byte, env *Envelope, nonce, ciphertext []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrInvalidKey
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidKey
	}
	aad := buildAAD(env.Version, env.KeyProvider)
	pt, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrDecryptionFailed
	}
	return pt, nil
}
