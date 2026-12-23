// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package hiclitest gives tests a HiClient with a fresh database and a fake
// homeserver.
package hiclitest

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"github.com/liustack/sqlite"
)

// New returns userID's client, which is not started and sends its requests to hs.
func New(t *testing.T, userID id.UserID, hs http.Handler) *hicli.HiClient {
	t.Helper()
	sqlDB, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "matrix.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	client := hicli.New(db, nil, zerolog.Nop(), make([]byte, 32), func(any) {})
	if err := client.UpgradeDatabases(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hs)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, userID, "token")
	if err != nil {
		t.Fatal(err)
	}
	cli.Syncer = client.Client.Syncer
	client.Client = cli
	client.Account = &database.Account{UserID: userID}
	return client
}
