// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV35 = dbutil.WrapUpgrade(-1, 35, 35, "Migrate Crychic client tables", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	var resetCache bool
	if err := db.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM pragma_table_list WHERE name='crychic_url_previews' AND NOT strict)
    OR EXISTS (SELECT 1 FROM pragma_table_info('crychic_url_previews') WHERE name='preview')`).Scan(&resetCache); err != nil {
		return err
	}
	if resetCache {
		if _, err := db.Exec(ctx, "DROP TABLE crychic_url_previews"); err != nil {
			return err
		}
	}
	if _, err := db.Exec(ctx, `
CREATE TABLE crychic_read_positions_new (
	room_id              TEXT PRIMARY KEY,
	last_read_event      TEXT NOT NULL,
	last_read_ts         INTEGER NOT NULL,
	scroll_anchor_event  TEXT NOT NULL DEFAULT '',
	scroll_anchor_offset REAL NOT NULL DEFAULT 0,
	updated_at           INTEGER NOT NULL
) STRICT;

CREATE TABLE crychic_revealed_media_new (
	event_id    TEXT PRIMARY KEY,
	room_id     TEXT NOT NULL,
	revealed_at INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS crychic_url_previews (
	url           TEXT PRIMARY KEY,
	has_preview   INTEGER NOT NULL CHECK (has_preview IN (0, 1)),
	title         TEXT NOT NULL,
	description   TEXT NOT NULL,
	site_name     TEXT NOT NULL,
	image_mxc     TEXT NOT NULL,
	image_mime    TEXT NOT NULL,
	image_width   INTEGER NOT NULL,
	image_height  INTEGER NOT NULL,
	fetched_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE crychic_scheduled_messages_new (
	delay_id     TEXT PRIMARY KEY,
	room_id      TEXT NOT NULL,
	text         TEXT NOT NULL,
	formatted    INTEGER NOT NULL,
	thread_root  TEXT NOT NULL DEFAULT '',
	reply_to     TEXT NOT NULL DEFAULT '',
	send_at      INTEGER NOT NULL,
	failed       INTEGER NOT NULL DEFAULT 0
) STRICT;
`); err != nil {
		return err
	}
	for _, table := range []struct{ name, columns string }{
		{"crychic_read_positions", "room_id, last_read_event, last_read_ts, scroll_anchor_event, scroll_anchor_offset, updated_at"},
		{"crychic_revealed_media", "event_id, room_id, revealed_at"},
		{"crychic_scheduled_messages", "delay_id, room_id, text, formatted, thread_root, reply_to, send_at, failed"},
	} {
		name := table.name
		exists, err := db.TableExists(ctx, name)
		if err != nil {
			return err
		}
		if exists {
			if _, err = db.Exec(ctx, "INSERT INTO "+name+"_new ("+table.columns+") SELECT "+table.columns+" FROM "+name+"; DROP TABLE "+name); err != nil {
				return err
			}
		}
		if _, err = db.Exec(ctx, "ALTER TABLE "+name+"_new RENAME TO "+name); err != nil {
			return err
		}
	}
	// Older clients built crychic_search outside migrations. Its triggers call
	// crychic_search_text, which no build registers any more, so they must go
	// before a later upgrade writes to event.
	_, err := db.Exec(ctx, `
DROP TRIGGER IF EXISTS crychic_search_insert;
DROP TRIGGER IF EXISTS crychic_search_decrypted;
DROP TRIGGER IF EXISTS crychic_search_delete;
DROP TABLE IF EXISTS crychic_search;
DROP TABLE IF EXISTS crychic_search_version;`)
	return err
})
