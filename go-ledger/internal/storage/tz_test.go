package storage

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTZGuardRejectsExistingLedger(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.bindTZDatabase(ctx, 1001); err == nil || !strings.Contains(err.Error(), "separate empty database") {
		t.Fatalf("unmarked ledger accepted: %v", err)
	}
	var marked bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('tz_ledger_instance') IS NOT NULL`).Scan(&marked); err != nil || marked {
		t.Fatalf("changed existing database: %v %v", marked, err)
	}
}

func TestTZDatabaseBoundToOneBot(t *testing.T) {
	dsn := os.Getenv("TEST_TZ_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_TZ_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := OpenTZ(ctx, dsn, 1001)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.bindTZDatabase(ctx, 1001); err != nil {
		t.Fatal(err)
	}
	if err := s.bindTZDatabase(ctx, 1002); err == nil || !strings.Contains(err.Error(), "another bot") {
		t.Fatalf("wrong bot accepted: %v", err)
	}
}
