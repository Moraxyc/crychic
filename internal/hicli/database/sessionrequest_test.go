// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
)

func newTestDatabase(t *testing.T) *Database {
	t.Helper()
	raw, err := sqlite.Open("file:" + t.TempDir() + "/matrix.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSessionRequestBackoff(t *testing.T) {
	ctx := t.Context()
	db := newTestDatabase(t)
	if _, err := db.Exec(ctx, `INSERT INTO room (room_id) VALUES ('!r:example.org')`); err != nil {
		t.Fatal(err)
	}
	req := &SessionRequest{RoomID: "!r:example.org", SessionID: "s1", Sender: "@a:example.org", MinIndex: 3}
	if err := db.SessionRequest.Put(ctx, req); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if got, err := db.SessionRequest.Next(ctx, 5, now); err != nil || len(got) != 1 {
		t.Fatalf("new request: got %d, %v; want it due", len(got), err)
	}

	later := now.Add(time.Minute)
	if err := db.SessionRequest.Postpone(ctx, "s1", 1, later); err != nil {
		t.Fatal(err)
	}
	if got, err := db.SessionRequest.Next(ctx, 5, now); err != nil || len(got) != 0 {
		t.Fatalf("postponed request: got %d, %v; want none due", len(got), err)
	}
	if got, err := db.SessionRequest.Next(ctx, 5, later); err != nil || len(got) != 1 || got[0].Attempts != 1 {
		t.Fatalf("after backoff: got %v, %v; want it due with one attempt", got, err)
	}
	if at, ok, err := db.SessionRequest.NextAttemptAt(ctx); err != nil || !ok || at.UnixMilli() != later.UnixMilli() {
		t.Fatalf("NextAttemptAt = %v, %v, %v; want %v", at, ok, err, later)
	}

	// The same session seen again at the same or a later index keeps its backoff.
	for _, idx := range []uint32{3, 5} {
		req.MinIndex = idx
		if err := db.SessionRequest.Put(ctx, req); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.SessionRequest.Next(ctx, 5, now); len(got) != 0 {
			t.Fatalf("seeing the session again at index %d cleared its backoff", idx)
		}
	}

	// Needing an earlier index retries at once.
	req.MinIndex = 1
	if err := db.SessionRequest.Put(ctx, req); err != nil {
		t.Fatal(err)
	}
	if got, err := db.SessionRequest.Next(ctx, 5, now); err != nil || len(got) != 1 || got[0].Attempts != 0 || got[0].MinIndex != 1 {
		t.Fatalf("earlier index: got %v, %v; want it due at index 1 with no attempts", got, err)
	}
	if err := db.SessionRequest.Postpone(ctx, "s1", 1, later); err != nil {
		t.Fatal(err)
	}

	// Finishing the backup check starts the key request step fresh.
	req.BackupChecked = true
	if err := db.SessionRequest.Put(ctx, req); err != nil {
		t.Fatal(err)
	}
	if got, err := db.SessionRequest.Next(ctx, 5, now); err != nil || len(got) != 1 || got[0].Attempts != 0 {
		t.Fatalf("after backup check: got %v, %v; want it due with no attempts", got, err)
	}

	req.RequestSent = true
	if err := db.SessionRequest.Put(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.SessionRequest.NextAttemptAt(ctx); err != nil || ok {
		t.Fatalf("finished request: NextAttemptAt ok=%v, %v; want none pending", ok, err)
	}
}
