package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSessionKeyLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets", "session.key")
	keys := make([]CustomerSessionConfig, 16)
	var wg sync.WaitGroup
	for i := range keys {
		keys[i].SecretFile = path
		wg.Go(func() {
			if err := keys[i].InitSecret(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, k := range keys {
		if k.Secret == "" || k.Secret != keys[0].Secret {
			t.Fatal("inconsistent concurrent initialization")
		}
	}
	for p, perm := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != perm {
			t.Fatal("unsafe key storage")
		}
	}
	restart := CustomerSessionConfig{SecretFile: path}
	if err := restart.InitSecret(); err != nil || restart.Secret != keys[0].Secret {
		t.Fatal("key changed on restart")
	}
	other := CustomerSessionConfig{SecretFile: filepath.Join(t.TempDir(), "other")}
	if err := other.InitSecret(); err != nil || other.Secret == restart.Secret {
		t.Fatal("independent keys required")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, filepath.Join(path, "child"), filepath.Dir(path)} {
		c := CustomerSessionConfig{SecretFile: p}
		if c.InitSecret() == nil {
			t.Error("accepted damaged or inaccessible storage")
		}
	}
	custom := strings.Repeat("x", 32)
	c := CustomerSessionConfig{Secret: custom, SecretFile: path}
	if err := c.InitSecret(); err != nil || c.Secret != custom {
		t.Fatal("explicit key ignored")
	}
	c.Secret = "too short"
	if c.InitSecret() == nil {
		t.Fatal("accepted short custom key")
	}
}

func TestCustomerSessionEnvironment(t *testing.T) {
	t.Setenv("AGENT_DESK_CUSTOMERSESSION_SECRET", "")
	t.Setenv("CUSTOMER_SESSION_SECRET", strings.Repeat("a", 40))
	t.Setenv("JWT_SECRET", "ignored")
	cfg, err := Load("")
	if err != nil || cfg.CustomerSession.Secret != strings.Repeat("a", 40) {
		t.Fatal("dedicated override not loaded")
	}
}
