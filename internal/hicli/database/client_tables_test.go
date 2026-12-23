// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"testing"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
)

func TestClientTablesUpgrade(t *testing.T) {
	raw, err := sqlite.Open("file:" + t.TempDir() + "/matrix.db")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
 UPDATE version SET version=34;
 ALTER TABLE room DROP COLUMN bridge;
 DROP TABLE crychic_read_positions;
 DROP TABLE crychic_revealed_media;
 DROP TABLE crychic_scheduled_messages;
 DROP TABLE crychic_url_previews;
CREATE TABLE IF NOT EXISTS crychic_read_positions (
	room_id              TEXT PRIMARY KEY,
	last_read_event      TEXT NOT NULL,
	last_read_ts         INTEGER NOT NULL,
	scroll_anchor_event  TEXT NOT NULL DEFAULT '',
	scroll_anchor_offset REAL NOT NULL DEFAULT 0,
	updated_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS crychic_revealed_media (
	event_id    TEXT PRIMARY KEY,
	room_id     TEXT NOT NULL,
	revealed_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS crychic_url_previews (
	url        TEXT PRIMARY KEY,
	preview    TEXT,
	fetched_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS crychic_scheduled_messages (
	delay_id     TEXT PRIMARY KEY,
	room_id      TEXT NOT NULL,
	text         TEXT NOT NULL,
	formatted    INTEGER NOT NULL,
	thread_root  TEXT NOT NULL DEFAULT '',
	reply_to     TEXT NOT NULL DEFAULT '',
	reply_sender TEXT NOT NULL DEFAULT '',
	send_at      INTEGER NOT NULL,
	failed       INTEGER NOT NULL DEFAULT 0
);
 INSERT INTO crychic_read_positions VALUES ('r','e',123,'a',1.25,456);
 INSERT INTO crychic_revealed_media VALUES ('e','r',789);
 INSERT INTO crychic_scheduled_messages VALUES ('d','r','hello',1,'t','e','u',234,1);
 INSERT INTO crychic_url_previews VALUES ('example','{}',123);`); err != nil {
		t.Fatal(err)
	}
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT count(*)=4 FROM pragma_table_list WHERE strict AND name IN ('crychic_read_positions','crychic_revealed_media','crychic_scheduled_messages','crychic_url_previews')`,
		`SELECT EXISTS (SELECT * FROM crychic_read_positions INTERSECT SELECT 'r','e',123,'a',1.25,456)`,
		`SELECT EXISTS (SELECT * FROM crychic_revealed_media INTERSECT SELECT 'e','r',789)`,
		`SELECT EXISTS (SELECT * FROM crychic_scheduled_messages INTERSECT SELECT 'd','r','hello',1,'t','e',234,1)`,
		`SELECT count(*)=0 FROM crychic_url_previews`,
	} {
		var ok bool
		if err := raw.QueryRow(q).Scan(&ok); err != nil || !ok {
			t.Errorf("%s: %v, err=%v", q, ok, err)
		}
	}
}
