package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Fingerprints of the signing keys shipped in legacy Compose templates.
// Upgrading only the image must also rotate these keys.
func legacyCustomerSecret(secret string) bool {
	switch fmt.Sprintf("%x", sha256.Sum256([]byte(secret))) {
	case "2f2f1edb844e34419c1509f7ee94ed6ccb6bed3e39951bc57df639770e34eed9",
		"e2186dbdb1bb4193608605e84f33208765b5693b55edd4f730a719a100eeea6f":
		return true
	}
	return false
}

func (c *CustomerSessionConfig) InitSecret() error {
	secret := strings.TrimSpace(c.Secret)
	if secret != "" && legacyCustomerSecret(secret) {
		slog.Warn("replacing legacy customer session key with a persisted instance key")
	} else if secret != "" {
		if os.Getenv("AGENT_DESK_CUSTOMERSESSION_SECRET") == "" && os.Getenv("CUSTOMER_SESSION_SECRET") == "" && (os.Getenv("SESSION_SECRET") != "" || os.Getenv("JWT_SECRET") != "") {
			slog.Warn("configure a dedicated CUSTOMER_SESSION_SECRET instead of using a shared session key")
		}
		if len(secret) < 32 {
			return errors.New("customerSession.secret must contain at least 32 bytes")
		}
		c.Secret = secret
		return nil
	}
	path := strings.TrimSpace(c.SecretFile)
	if path == "" {
		path = "data/secrets/customer-session.key"
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := createSessionKey(path); err != nil {
			return fmt.Errorf("initialize customer session key: %w", err)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return fmt.Errorf("read customer session key: %w", err)
	}
	secret = strings.TrimSpace(string(data))
	raw, err := base64.RawStdEncoding.Strict().DecodeString(secret)
	if err != nil || len(raw) != 32 || base64.RawStdEncoding.EncodeToString(raw) != secret {
		return fmt.Errorf("invalid customer session key file %q, restore it from backup", path)
	}
	c.Secret = secret
	return nil
}

// Publish a complete file without replacing another process's key.
func createSessionKey(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(base64.RawStdEncoding.EncodeToString(key[:]))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
