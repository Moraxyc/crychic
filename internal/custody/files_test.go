// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/hicli"
	"crychic/internal/secretstore"
	"crychic/internal/secretstore/secretstoretest"
)

func encryptionFixture(t *testing.T) (config.Dirs, *secretstoretest.Faulty) {
	t.Helper()
	dirs := config.Dirs{Data: t.TempDir(), Cache: t.TempDir()}
	store := &secretstoretest.Faulty{}
	if _, secure, err := loadKey(t, filepath.Join(dirs.Data, "pickle.key"), store); err != nil || !secure {
		t.Fatal(err)
	}
	db, err := OpenMatrixDB(filepath.Join(dirs.Data, "matrix.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := dbutil.NewWithDB(db, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	client := hicli.New(raw, nil, zerolog.Nop(), make([]byte, 32), nil)
	if err = client.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = client.CryptoStore.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`PRAGMA user_version=19; PRAGMA application_id=77;
 INSERT INTO room(room_id) VALUES('!test:example.org');
 INSERT INTO event(rowid,room_id,event_id,sender,type,timestamp,content,unsigned)
 VALUES(42,'!test:example.org','$event','@alice:example.org','m.room.message',123,'{"body":"synthetic 北京大学"}','{}')`); err != nil {
		t.Fatal(err)
	}
	c, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.PutMedia(t.Context(), "image", "image/png", []byte("synthetic media")); err != nil {
		t.Fatal(err)
	}
	return dirs, store
}

func migrateWithSystemKeys(ctx context.Context, dirs config.Dirs, store secretstore.Store, enabled bool) error {
	keys, err := loadDatabaseKeys(dirs.Data, store)
	if err != nil {
		return err
	}
	defer keys.Clear()
	return migrateDatabaseEncryption(ctx, dirs, keys, enabled)
}

func TestDatabaseEncryptionRoundTrip(t *testing.T) {
	dirs, store := encryptionFixture(t)
	keys, err := loadDatabaseKeys(dirs.Data, store)
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Clear()
	for _, enabled := range []bool{true, true, false, false} {
		if err = migrateWithSystemKeys(t.Context(), dirs, store, enabled); err != nil {
			t.Fatalf("enabled=%t: %v", enabled, err)
		}
		for _, file := range []struct {
			path  string
			key   []byte
			query string
		}{
			{filepath.Join(dirs.Data, "matrix.db"), keys.Matrix, `SELECT count(*) FROM event WHERE rowid=42 AND rowid IN (SELECT rowid FROM event_search WHERE event_search MATCH 'synthetic 京大') AND (SELECT user_version FROM pragma_user_version)=19 AND (SELECT application_id FROM pragma_application_id)=77`},
			{filepath.Join(dirs.Cache, "cache.db"), keys.Cache, `SELECT count(*) FROM media_cache WHERE CAST(data AS TEXT)='synthetic media'`},
		} {
			data, err := os.ReadFile(file.path)
			if err != nil {
				t.Fatal(err)
			}
			if enabled && bytes.Contains(data, []byte("synthetic")) {
				t.Fatal("plaintext marker")
			}
			if !enabled {
				file.key = nil
			}
			db, err := openMigrationDB(file.path, file.key)
			if err != nil {
				t.Fatal(err)
			}
			var n int
			err = db.QueryRow(file.query).Scan(&n)
			db.Close()
			if err != nil || n != 1 {
				t.Fatal(file.path, n, err)
			}
		}
	}
}

func TestDatabaseEncryptionFailsClosed(t *testing.T) {
	dirs, store := encryptionFixture(t)
	path := filepath.Join(dirs.Data, "matrix.db")
	if err := migrateWithSystemKeys(t.Context(), dirs, nil, true); err == nil {
		t.Fatal("no secure store")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := migrateWithSystemKeys(ctx, dirs, store, true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := migrateWithSystemKeys(t.Context(), dirs, store, true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for id := range store.Values {
		store.Values[id] = strings.Repeat("11", 32)
	}
	if err = migrateWithSystemKeys(t.Context(), dirs, store, false); err == nil {
		t.Fatal("wrong key")
	}
	store.Values = nil
	if err = migrateWithSystemKeys(t.Context(), dirs, store, false); err == nil {
		t.Fatal("missing key")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || len(store.Values) > 0 {
		t.Fatal("missing key replaced data or generated another key")
	}
}

func TestDatabaseEncryptionInterrupted(t *testing.T) {
	dirs, store := encryptionFixture(t)
	path := filepath.Join(dirs.Cache, "cache.db")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	migrate := func() error { return migrateWithSystemKeys(t.Context(), dirs, store, true) }
	if migrate() == nil {
		t.Fatal("accepted corrupt cache")
	}
	matrix := filepath.Join(dirs.Data, "matrix.db")
	db, err := OpenMatrixDB(matrix, nil)
	if err != nil {
		t.Fatal("first file was replaced before both were ready", err)
	}
	db.Close()
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = migrate(); err != nil {
		t.Fatal(err)
	}
	// Simulate interruption after only the first rename reached disk.
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".migrating", []byte("partial export"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = migrate(); err != nil {
		t.Fatal(err)
	}
	keys, err := loadDatabaseKeys(dirs.Data, store)
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Clear()
	if _, err = checkDatabase(t.Context(), path, keys.Cache); err != nil {
		t.Fatal(err)
	}
	if _, err = checkDatabase(t.Context(), path, keys.Matrix); err == nil {
		t.Fatal("cache accepted matrix key")
	}
}

func TestDatabaseEncryptionWALRecovery(t *testing.T) {
	dirs, store := encryptionFixture(t)
	path := filepath.Join(dirs.Data, "matrix.db")
	db, err := OpenMatrixDB(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("PRAGMA wal_autocheckpoint=0; CREATE TABLE pending(body TEXT); INSERT INTO pending VALUES ('in WAL')"); err != nil {
		t.Fatal(err)
	}
	// Save a quiescent snapshot before Close checkpoints the last transaction.
	main, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(path + "-wal")
	if err != nil || !bytes.Contains(wal, []byte("in WAL")) {
		t.Fatal("missing WAL fixture", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, main, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+"-wal", wal, 0600); err != nil {
		t.Fatal(err)
	}
	if err = migrateWithSystemKeys(t.Context(), dirs, store, true); err != nil {
		t.Fatal(err)
	}
	keys, err := loadDatabaseKeys(dirs.Data, store)
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Clear()
	reopened, err := openMigrationDB(path, keys.Matrix)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var body string
	if err = reopened.QueryRow("SELECT body FROM pending").Scan(&body); err != nil || body != "in WAL" {
		t.Fatal(body, err)
	}
}

func TestDatabaseModeRecovery(t *testing.T) {
	dirs, vault := encryptionFixture(t)
	db := configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()).DB()
	c := New(db, vault, func(err error) { t.Error(err) })
	a := Account{ID: "a", Dirs: dirs}
	checkMode := func(want DatabaseMode) {
		t.Helper()
		if mode, err := db.DatabaseMode(t.Context(), a.ID); err != nil || mode != string(want) {
			t.Fatalf("mode %q, want %q: %v", mode, want, err)
		}
	}
	if err := db.SetDatabaseMode(t.Context(), a.ID, string(DatabaseEnablePending)); err != nil {
		t.Fatal(err)
	}
	// A crash after both swaps leaves the intent but not the final mode.
	if err := migrateWithSystemKeys(t.Context(), dirs, vault, true); err != nil {
		t.Fatal(err)
	}
	vault.ReadErr = core.ErrSecretsUnavailable
	if _, err := c.PrepareDatabases(t.Context(), a); !errors.Is(err, core.ErrSecretsUnavailable) {
		t.Fatal(err)
	}
	checkMode(DatabaseEnablePending)
	vault.ReadErr = nil
	keys, err := c.PrepareDatabases(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Clear()
	checkMode(DatabaseEncrypted)
	vault.ReadErr = core.ErrSecretsUnavailable
	if _, err = c.PrepareDatabases(t.Context(), a); !errors.Is(err, core.ErrSecretsUnavailable) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dirs.Data, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected fallback key", err)
	}
	if err = db.SetDatabaseMode(t.Context(), a.ID, "broken"); err == nil {
		t.Fatal("accepted invalid mode")
	}
	if err = db.DeleteScope(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.PrepareDatabases(t.Context(), a); err == nil {
		t.Fatal("lost mode allowed plaintext startup")
	}
}
