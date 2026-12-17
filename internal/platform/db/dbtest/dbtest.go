// Package dbtest gives each test its own migrated database.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/guiyones/folio/internal/platform/db"
	"github.com/jmoiron/sqlx"
)

// reachable pings the test database once per test binary. When it is down,
// every test fails at once instead of each one waiting for it.
var reachable = sync.OnceValue(func() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dbA, err := db.Open(ctx, os.Getenv("FOLIO_TEST_DB_URL"))
	if err != nil {
		return err
	}
	return dbA.Close()
})

// New creates an empty database next to FOLIO_TEST_DB_URL, migrates it and
// drops it when the test finishes. The test is skipped when the variable is
// not set; `make test` sets it for the compose database.
func New(t *testing.T) *sqlx.DB {
	t.Helper()
	db, _ := NewWithURL(t) // the URL is only for tests that open their own connection
	return db
}

// NewWithURL is New that also returns the URL of the test database, for
// code that opens its own connection, like the admin command.
func NewWithURL(t *testing.T) (*sqlx.DB, string) {
	t.Helper()

	admin := os.Getenv("FOLIO_TEST_DB_URL")
	if admin == "" {
		t.Skip("FOLIO_TEST_DB_URL não definida")
	}
	if err := reachable(); err != nil {
		t.Fatalf("o Postgres de teste não respondeu (rode make dev-up): %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dbA, err := db.Open(ctx, admin)
	if err != nil {
		t.Fatalf("opening admin database: %v", err)
	}
	// The admin connection is only used to create and drop the database:
	// keeping it idle for the whole test doubles the connections each test
	// holds, and the parallel tests of all packages then pass the server's
	// max_connections.
	dbA.SetMaxIdleConns(0)
	// Each step registers its own cleanup as soon as it succeeds, so a later
	// t.Fatalf still drops the database and closes the connections. Cleanups
	// run in reverse: the test database closes, then it is dropped, then the
	// admin connection closes.
	t.Cleanup(func() {
		if err := dbA.Close(); err != nil {
			t.Errorf("closing admin database: %v", err)
		}
	})

	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	name := "test_" + hex.EncodeToString(suffix)

	if _, err := dbA.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("creating database %s: %v", name, err)
	}
	t.Cleanup(func() {
		if _, err := dbA.ExecContext(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("dropping database %s: %v", name, err)
		}
	})

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("parsing FOLIO_TEST_DB_URL: %v", err)
	}
	u.Path = "/" + name

	dbT, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatalf("opening database %s: %v", name, err)
	}

	t.Cleanup(func() {
		if err := dbT.Close(); err != nil {
			t.Errorf("closing database %s: %v", name, err)
		}
	})

	if err := db.Migrate(ctx, dbT); err != nil {
		t.Fatalf("migrating database %s: %v", name, err)
	}

	return dbT, u.String()
}
