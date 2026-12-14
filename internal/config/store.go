package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	credentialsFile = "credentials.json"
	dirPerm         = 0o700
	filePerm        = 0o600
)

var (
	// ErrNotLoggedIn means no credentials have been saved yet.
	ErrNotLoggedIn = errors.New("config: not logged in")
	// ErrInsecurePermissions means the credentials file is readable by others.
	ErrInsecurePermissions = errors.New("config: credentials file must be accessible only by its owner (chmod 600)")
)

// KeyPair is a stored key pair. Byte slices are base64 in JSON.
type KeyPair struct {
	KeyID   string `json:"key_id"`
	Private []byte `json:"private_key"`
	Public  []byte `json:"public_key"`
}

// Credentials are the tokens and keys of our device.
type Credentials struct {
	AccessToken    string    `json:"access_token,omitempty"`
	RefreshToken   string    `json:"refresh_token,omitempty"`
	RTSToken       string    `json:"rts_token,omitempty"`
	ETSToken       string    `json:"ets_token,omitempty"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
	UserHUID       string    `json:"user_huid,omitempty"`
	// Signing is the Ed25519 key (Private is the 32-byte seed).
	Signing KeyPair `json:"signing_key"`
	// Encryption is the Curve25519 RTS key.
	Encryption KeyPair `json:"encryption_key"`
	// CTS is the account's shared E2E key; nil until obtained.
	CTS               *KeyPair `json:"cts_key,omitempty"`
	ServerPublicKey   []byte   `json:"server_public_key,omitempty"`
	ServerPublicKeyID string   `json:"server_public_key_id,omitempty"`
}

// Store keeps Credentials in a JSON file readable only by its owner.
type Store struct {
	dir string
}

// NewStore returns a store in dir; the directory is created on Save.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) path() string {
	return filepath.Join(s.dir, credentialsFile)
}

// Load reads the credentials.
func (s *Store) Load() (Credentials, error) {
	info, err := os.Stat(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return Credentials{}, ErrNotLoggedIn
	}

	if err != nil {
		return Credentials{}, fmt.Errorf("config: stat credentials: %w", err)
	}

	if info.Mode().Perm()&^filePerm != 0 {
		return Credentials{}, fmt.Errorf("%w: %s is %o", ErrInsecurePermissions, s.path(), info.Mode().Perm())
	}

	data, err := os.ReadFile(s.path())
	if err != nil {
		return Credentials{}, fmt.Errorf("config: read credentials: %w", err)
	}

	var c Credentials
	if err := json.Unmarshal(data, &c); err != nil {
		return Credentials{}, fmt.Errorf("config: parse credentials: %w", err)
	}

	return c, nil
}

// Save replaces the credentials atomically.
func (s *Store) Save(c Credentials) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("config: encode credentials: %w", err)
	}

	if err := os.MkdirAll(s.dir, dirPerm); err != nil {
		return fmt.Errorf("config: create state dir: %w", err)
	}

	if err := os.Chmod(s.dir, dirPerm); err != nil {
		return fmt.Errorf("config: chmod state dir: %w", err)
	}

	tmp, err := os.CreateTemp(s.dir, credentialsFile+".*")
	if err != nil {
		return fmt.Errorf("config: create temp file: %w", err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close() //nolint:errcheck,gosec // the write error is the one to report
		return fmt.Errorf("config: write credentials: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: write credentials: %w", err)
	}

	if err := os.Rename(tmp.Name(), s.path()); err != nil {
		return fmt.Errorf("config: replace credentials: %w", err)
	}

	return nil
}
