// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/liustack/sqlite"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/hicli"
	"crychic/internal/instance"
)

var (
	ErrDatabaseEncryptionUnavailable = errors.New("db encryption requires secure storage")
	ErrDatabaseEncryptionSpace       = errors.New("insufficient space for db copy")
)

// migrateDatabaseEncryption runs offline, with both pools closed. The caller
// must retain the requested mode until both independent file swaps finish.
// Repeating a request verifies already converted databases instead of rekeying them.
func migrateDatabaseEncryption(ctx context.Context, dirs config.Dirs, keys Keys, enabled bool) (err error) {
	if !filepath.IsAbs(dirs.Data) || !filepath.IsAbs(dirs.Cache) {
		return errors.New("expected absolute account directories")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	unlock, err := beginDatabaseMigration(dirs)
	if err != nil {
		return err
	}
	defer unlock()
	matrixPath, cachePath := filepath.Join(dirs.Data, "matrix.db"), filepath.Join(dirs.Cache, "cache.db")
	if err = checkMigrationVersions(ctx, dirs, keys); err != nil {
		return err
	}
	var ready []string
	for _, f := range []struct {
		path string
		key  []byte
	}{{matrixPath, keys.Matrix}, {cachePath, keys.Cache}} {
		tmp := f.path + ".migrating"
		defer func() { err = errors.Join(err, removeStaging(tmp)) }()
		changed, e := prepareDatabase(ctx, f.path, tmp, f.key, enabled)
		if e != nil {
			return fmt.Errorf("prepare %s: %w", filepath.Base(f.path), e)
		}
		if changed {
			ready = append(ready, f.path)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Do not honor cancellation between renames.
	for _, path := range ready {
		if err = replaceDatabase(path+".migrating", path); err != nil {
			return err
		}
	}
	return nil
}

func removeStaging(path string) error {
	for _, suffix := range []string{"-journal", "-shm", "-wal", ""} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func checkMigrationFiles(ctx context.Context, dirs config.Dirs, keys Keys) error {
	unlock, err := beginDatabaseMigration(dirs)
	if err != nil {
		return err
	}
	defer unlock()
	return checkMigrationVersions(ctx, dirs, keys)
}

// The two atomic swaps can leave a mix of plaintext and encrypted files.
func checkMigrationVersions(ctx context.Context, dirs config.Dirs, keys Keys) error {
	matrixPath := filepath.Join(dirs.Data, "matrix.db")
	cachePath := filepath.Join(dirs.Cache, "cache.db")
	for _, file := range []struct {
		path string
		key  []byte
	}{{matrixPath, keys.Matrix}, {cachePath, keys.Cache}} {
		encrypted, err := EncryptedHeader(file.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !encrypted {
			file.key = nil
		}
		if file.path == matrixPath {
			err = dbguard.CheckFileWithKey(ctx, file.path, file.key, hicli.DatabaseVersionChecks()...)
		} else {
			err = cache.CheckFileWithKey(ctx, file.path, file.key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func EncryptedHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	var header [16]byte
	_, err = io.ReadFull(f, header[:])
	f.Close()
	if err != nil {
		return false, err
	}
	return string(header[:]) != "SQLite format 3\x00", nil
}

func prepareDatabase(ctx context.Context, path, tmp string, key []byte, enabled bool) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("expected a regular database file")
	}
	encrypted, err := EncryptedHeader(path)
	if err != nil {
		return false, err
	}
	var source, target []byte
	if encrypted {
		source = key
	}
	if enabled {
		target = key
	}
	before, err := checkDatabase(ctx, path, source)
	if err != nil {
		return false, err
	}
	if encrypted == enabled {
		return false, nil
	}
	// Switching to DELETE above folds any committed WAL into the file.
	info, err = os.Stat(path)
	if err != nil {
		return false, err
	}
	free, err := availableDatabaseSpace(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	if free < uint64(info.Size()) {
		return false, fmt.Errorf("%w: %d bytes available, need at least %d", ErrDatabaseEncryptionSpace, free, info.Size())
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return false, err
	}
	if err = out.Close(); err != nil {
		return false, err
	}
	if err = exportDatabase(ctx, path, tmp, key, enabled); err != nil {
		return false, err
	}
	after, err := checkDatabase(ctx, tmp, target)
	if err != nil {
		return false, err
	}
	if !maps.Equal(before, after) {
		return false, errors.New("database export changed table row counts")
	}
	for _, base := range []string{path, tmp} {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err = os.Lstat(base + suffix); !errors.Is(err, os.ErrNotExist) {
				if err != nil {
					return false, err
				}
				return false, errors.New("database still has a sidecar")
			}
		}
	}
	out, err = os.OpenFile(tmp, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	return true, errors.Join(out.Sync(), out.Close())
}

func openMigrationDB(path string, key []byte) (*sql.DB, error) {
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	dsn := uri.String() + "?mode=rw&_pragma=journal_mode(DELETE)"
	return OpenMatrixDB(dsn, key)
}

// OpenMatrixDB opens a Matrix SQLite database. A nil key opens a plaintext
// database.
func OpenMatrixDB(dsn string, key []byte) (*sql.DB, error) {
	if key == nil {
		return sqlite.Open(dsn)
	}
	return sqlite.OpenEncrypted(dsn, key)
}

func checkDatabase(ctx context.Context, path string, key []byte) (counts map[string]int64, err error) {
	db, err := openMigrationDB(path, key)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var result string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return nil, err
	}
	if result != "ok" {
		return nil, errors.New("database integrity check failed")
	}
	if key != nil {
		err = db.QueryRowContext(ctx, "PRAGMA cipher_integrity_check").Scan(&result)
		if err == nil {
			return nil, errors.New("database page authentication failed")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	// Reopen before counting: sqlcipher_export copies FTS definitions directly
	// into sqlite_schema, so the exporting connection may not see them yet.
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' AND name NOT GLOB 'sqlite_stat*'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts = make(map[string]int64)
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		counts[name] = 0
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for name := range counts {
		var n int64
		query := `SELECT count(*) FROM "` + strings.ReplaceAll(name, `"`, `""`) + `"`
		if err = db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			return nil, err
		}
		counts[name] = n
	}
	return counts, nil
}

// Keep the encrypted side on the keyed connector in both directions. Only
// the plaintext file is attached, so no key ever appears in SQL or bindings.
func exportDatabase(ctx context.Context, path, tmp string, key []byte, enabled bool) (err error) {
	encrypted, plain, src, dst := path, tmp, "main", "plain"
	if enabled {
		encrypted, plain, src, dst = tmp, path, "plain", "main"
	}
	db, err := openMigrationDB(encrypted, key)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "ATTACH DATABASE ? AS plain KEY ''", plain); err != nil {
		return err
	}
	// The export commits once per table. An interrupted copy is discarded and
	// prepareDatabase syncs the finished one, so its commits need no sync.
	if _, err = conn.ExecContext(ctx, "PRAGMA "+dst+".synchronous=OFF"); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "SELECT sqlcipher_export(?, ?)", dst, src); err != nil {
		return err
	}
	for _, field := range []string{"user_version", "application_id"} {
		var n int
		if err = conn.QueryRowContext(ctx, "PRAGMA "+src+"."+field).Scan(&n); err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA %s.%s=%d", dst, field, n)); err != nil {
			return err
		}
	}
	_, err = conn.ExecContext(ctx, "DETACH DATABASE plain")
	return err
}

func beginDatabaseMigration(dirs config.Dirs) (func(), error) {
	lock, err := instance.Acquire(filepath.Join(dirs.Data, ".db-migration"))
	if err != nil {
		return nil, err
	}
	// An interrupted decryption may leave a plaintext export even when the vault is locked.
	for _, path := range []string{filepath.Join(dirs.Data, "matrix.db.migrating"), filepath.Join(dirs.Cache, "cache.db.migrating")} {
		if err := removeStaging(path); err != nil {
			lock.Close()
			return nil, err
		}
	}
	return func() { lock.Close() }, nil
}
