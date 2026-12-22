package vault

import "errors"

// Sentinel errors returned by internal/vault.
// All error strings are strictly safe to log and never include key bytes, passphrases, or credential plaintext.
var (
	ErrNotFound            = errors.New("vault: credential not found")
	ErrKeyNotFound         = errors.New("vault: master key not found in keychain store")
	ErrInvalidKey          = errors.New("vault: invalid master key or passphrase")
	ErrDecryptionFailed    = errors.New("vault: decryption failed (wrong key or tampered data)")
	ErrTamperedEnvelope    = errors.New("vault: malformed or tampered envelope")
	ErrUnsupportedVersion  = errors.New("vault: unsupported envelope version")
	ErrProviderMismatch    = errors.New("vault: envelope key provider mismatch")
	ErrInvalidCredentialID = errors.New("vault: invalid credential id")
	ErrClosed              = errors.New("vault: vault is closed")
)
