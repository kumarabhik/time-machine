// Package testdb gives each integration test its own fresh, migrated PostgreSQL database.
//
// Set TM_TEST_DATABASE_URL to an admin connection, e.g.
//
//	postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable
//
// Tests are skipped when it is unset.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
	"timemachine/backend/migrations"
)

// New creates a uniquely named empty database, applies all migrations and drops it after the test.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := NewEmpty(t)
	ms, err := storage.LoadMigrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.Migrate(context.Background(), pool, ms); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// NewEmpty creates a uniquely named empty database (no migrations) and returns a pool and its URL.
func NewEmpty(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	admin := os.Getenv("TM_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("TM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	adminPool, err := pgxpool.New(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()

	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "tmtest_" + hex.EncodeToString(b[:])
	if _, err := adminPool.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanup, err := pgxpool.New(context.Background(), admin)
		if err != nil {
			return
		}
		defer cleanup.Close()
		_, _ = cleanup.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return pool, u.String()
}
