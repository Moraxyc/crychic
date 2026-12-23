// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"

	"crychic/internal/connfail"
	"crychic/internal/connstate"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

func newSyncTestClient(t *testing.T, handler http.HandlerFunc) *HiClient {
	t.Helper()
	sqlDB, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "hicli.db"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	client := New(db, nil, zerolog.Nop(), make([]byte, 32), func(any) {})
	if err := client.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	hook := client.Client.RequestHook
	client.Client, err = mautrix.NewClient(server.URL, "@test:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	client.Client.Syncer = client.syncer
	client.Client.RequestHook = hook
	return client
}

func TestSyncIsNotRunningAfterFatalError(t *testing.T) {
	client := newSyncTestClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_TOKEN","error":"Invalid access token"}`))
	})
	client.Sync()
	status := client.SyncStatus.Load()
	if status.Type != jsoncmd.SyncStatusFailed || status.Error == "" || status.Failure != (connstate.Failure{State: connstate.AccountError, Problem: connstate.ProblemSessionEnded}) {
		t.Fatalf("fatal sync status: %+v", status)
	}
	if client.IsSyncing() {
		t.Fatal("IsSyncing() is true after sync stopped with a fatal error")
	}
}

func TestSyncRestartsAreCapped(t *testing.T) {
	client := newSyncTestClient(t, http.NotFound)
	log := zerolog.Nop()
	for i := 0; i < maxSyncRestarts; i++ {
		client.syncRestartTimer.Store(nil)
		client.scheduleSyncRestart(log)
		if client.syncRestartTimer.Load() == nil {
			t.Fatalf("restart %d was not scheduled", i+1)
		}
		client.cancelSyncRestart()
	}
	client.scheduleSyncRestart(log)
	if client.syncRestartTimer.Load() != nil {
		t.Fatal("a restart was scheduled past the cap")
	}
	client.markSyncOK()
	client.scheduleSyncRestart(log)
	if client.syncRestartTimer.Load() == nil {
		t.Fatal("a successful sync did not reset the restart count")
	}
	client.stopSync()
	if client.syncRestartTimer.Load() != nil {
		t.Fatal("stopping sync left a restart pending")
	}
}

func TestSyncTransactionFailureStatus(t *testing.T) {
	client := newSyncTestClient(t, http.NotFound)
	if err := client.DB.Close(); err != nil {
		t.Fatal(err)
	}
	err := client.syncer.ProcessResponse(t.Context(), &mautrix.RespSync{}, "")
	if err == nil {
		t.Fatal("sync succeeded with closed database")
	}
	client.markSyncErrored(err, true)
	status := client.SyncStatus.Load()
	if status.Error != err.Error() || status.Failure != (connstate.Failure{State: connstate.LocalError, Problem: connstate.ProblemLocal}) {
		t.Fatalf("transaction failure: %+v", status)
	}
}

func TestSyncTokenPersistenceFailure(t *testing.T) {
	client := newSyncTestClient(t, http.NotFound)
	client.Account = &database.Account{UserID: "@alice:example.org"}
	if err := client.DB.Close(); err != nil {
		t.Fatal(err)
	}
	err := client.saveOAuthTokens(t.Context(), "refresh", "access", time.Time{})
	var apply *connfail.ApplyError
	if !errors.As(err, &apply) || !errors.Is(err, dbutil.ErrTxnBegin) || connfail.Classify(err).Problem != connstate.ProblemLocal {
		t.Fatalf("token persistence error: %v", err)
	}
}

func TestBackupKeyParseFailureStatus(t *testing.T) {
	_, err := parseBackupKey(nil)
	if got := connfail.Classify(err); got.Problem != connstate.ProblemServerDown {
		t.Fatalf("Classify(%v) = %+v", err, got)
	}
}

func TestSlidingSyncCursorResetFailure(t *testing.T) {
	client := newSyncTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_POS","error":"expired"}`))
	})
	client.Account = &database.Account{UserID: "@alice:example.org", SlidingPos: "expired"}
	client.Client.SpecVersions = &mautrix.RespVersions{}
	if err := client.DB.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := client.runSlidingSync(ctx)
	var apply *connfail.ApplyError
	if !errors.As(err, &apply) || connfail.Classify(err).Problem != connstate.ProblemLocal {
		t.Fatalf("cursor reset error: %v", err)
	}
}
