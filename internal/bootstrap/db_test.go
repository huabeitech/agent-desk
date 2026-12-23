package bootstrap

import (
	"agent-desk/internal/pkg/config"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteFilePath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "plain relative path",
			dsn:  "./data/app.db",
			want: "./data/app.db",
		},
		{
			name: "file uri with query",
			dsn:  "file:./data/app.db?_busy_timeout=5000",
			want: "./data/app.db",
		},
		{
			name: "memory dsn",
			dsn:  "file::memory:?cache=shared",
			want: "",
		},
		{
			name: "memory alias",
			dsn:  ":memory:",
			want: "",
		},
	}

	for _, tt := range cases {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := sqliteFilePath(tt.dsn); got != tt.want {
				t.Fatalf("sqliteFilePath(%q) = %q, want %q", tt.dsn, got, tt.want)
			}
		})
	}
}

func TestEnsureSQLiteDir(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	dbPath := filepath.Join(baseDir, "nested", "app.db")
	dsn := "file:" + dbPath + "?_busy_timeout=5000"

	if err := ensureSQLiteDir(dsn); err != nil {
		t.Fatalf("ensureSQLiteDir() error = %v", err)
	}

	if info, err := os.Stat(filepath.Dir(dbPath)); err != nil {
		t.Fatalf("os.Stat() error = %v", err)
	} else if !info.IsDir() {
		t.Fatalf("expected %q to be a directory", filepath.Dir(dbPath))
	}
}

func TestInitDB_UnsupportedType(t *testing.T) {
	t.Parallel()

	_, err := InitDB(config.DBConfig{
		Type: "oracle",
		DSN:  "test",
	})
	if err == nil {
		t.Fatal("expected error for unsupported db type, got nil")
	}
}

func TestSQLiteConcurrentReadModifyWriteTransactions(t *testing.T) {
	db, err := sql.Open("sqlite", sqliteDSN("file:"+filepath.Join(t.TempDir(), "concurrent.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE counter (value INTEGER); INSERT INTO counter VALUES (0)"); err != nil {
		t.Fatal(err)
	}
	const writers = 8
	errs := make(chan error, writers)
	for range writers {
		go func() {
			errs <- func() error {
				tx, err := db.BeginTx(t.Context(), nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				var value int
				if err = tx.QueryRow("SELECT value FROM counter").Scan(&value); err != nil {
					return err
				}
				time.Sleep(time.Millisecond)
				if _, err = tx.Exec("UPDATE counter SET value = ?", value+1); err != nil {
					return err
				}
				return tx.Commit()
			}()
		}()
	}
	for range writers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	var value int
	if err := db.QueryRow("SELECT value FROM counter").Scan(&value); err != nil || value != writers {
		t.Fatalf("value=%d err=%v", value, err)
	}
}
