// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"database/sql"
	"encoding/json/jsontext"
	"slices"
	"testing"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func openTestDB(t *testing.T) (*sql.DB, *Database) {
	t.Helper()
	raw, err := sqlite.Open("file:" + t.TempDir() + "/matrix.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	return raw, db
}

func TestUpgradeMovesPaginationMarkers(t *testing.T) {
	raw, db := openTestDB(t)
	ctx := t.Context()
	markers := map[id.RoomID][2]string{
		"!done:example.org":   {"fi.mau.gomuks.pagination_complete", PrevBatchPaginationComplete},
		"!pruned:example.org": {"crychic.timeline_pruned", PrevBatchPruned},
		"!token:example.org":  {"t123", "t123"},
	}
	for room, m := range markers {
		if err := db.Room.CreateRow(ctx, room); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec("UPDATE room SET prev_batch = ? WHERE room_id = ?", m[0], room); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("UPDATE version SET version = 37"); err != nil {
		t.Fatal(err)
	}
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	for room, m := range markers {
		var got string
		if err := raw.QueryRow("SELECT prev_batch FROM room WHERE room_id = ?", room).Scan(&got); err != nil || got != m[1] {
			t.Errorf("%s: prev_batch = %q, %v; want %q", room, got, err, m[1])
		}
	}
}

func TestGetTopLevelIDsFollowsSpaceOrder(t *testing.T) {
	raw, db := openTestDB(t)
	ctx := t.Context()
	const user id.UserID = "@alice:example.org"
	for _, room := range []id.RoomID{"!a:example.org", "!b:example.org", "!c:example.org"} {
		if err := db.Room.CreateRow(ctx, room); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec("UPDATE room SET room_type = 'm.space' WHERE room_id = ?", room); err != nil {
			t.Fatal(err)
		}
	}
	order := jsontext.Value(`{"order":"a"}`)
	unstable := event.Type{Type: "org.matrix.msc3230.space_order", Class: event.AccountDataEventType}
	if _, err := db.AccountData.PutRoom(ctx, user, "!c:example.org", unstable, order); err != nil {
		t.Fatal(err)
	}
	other := event.Type{Type: "m.space_order", Class: event.AccountDataEventType}
	if _, err := db.AccountData.PutRoom(ctx, user, "!b:example.org", other, order); err != nil {
		t.Fatal(err)
	}
	got, err := db.SpaceEdge.GetTopLevelIDs(ctx, user)
	if want := []id.RoomID{"!c:example.org", "!a:example.org", "!b:example.org"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("GetTopLevelIDs = %v, %v; want %v", got, err, want)
	}
}
