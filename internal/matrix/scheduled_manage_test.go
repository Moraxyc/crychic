// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"crychic/internal/state"
)

// seedScheduled records one scheduled message in svc, in the store and the
// database.
func seedScheduled(t *testing.T, svc *Service, msg state.ScheduledMessage) {
	t.Helper()
	if err := saveScheduledDB(context.Background(), svc.sqlDB, msg); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.PutScheduledLocked(msg) })
}

func scheduledLeft(t *testing.T, svc *Service) int {
	t.Helper()
	saved, err := loadScheduledDB(context.Background(), svc.sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != len(svc.store.Scheduled["!r:x"]) {
		t.Fatalf("database has %d messages, store has %d", len(saved), len(svc.store.Scheduled["!r:x"]))
	}
	return len(saved)
}

func TestFinishScheduled(t *testing.T) {
	tests := []struct {
		name     string
		cancel   bool
		status   int
		code     string
		wantErr  error
		anyErr   bool
		wantLeft int
		wantPath string
	}{
		{name: "send now", status: http.StatusOK, wantPath: "/_matrix/client/v1/delayed_events/syd_a/send"},
		{name: "cancel", cancel: true, status: http.StatusOK, wantPath: "/_matrix/client/v1/delayed_events/syd_a/cancel"},
		{name: "gone", cancel: true, status: http.StatusNotFound, code: "M_NOT_FOUND", wantErr: ErrDelayedEventNotFound},
		{name: "already sent", cancel: true, status: http.StatusConflict, code: "M_UNKNOWN", wantErr: ErrDelayedEventFinalised},
		{name: "server error keeps it", status: http.StatusBadGateway, code: "M_UNKNOWN", anyErr: true, wantLeft: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			support := DelayedEventsSupport{API: DelayedEventsStable, MaxScheduled: 1}
			svc, reqs := newScheduledTestService(t, support, func(w http.ResponseWriter, _ delayedRequest) {
				if tt.status == http.StatusOK {
					_, _ = io.WriteString(w, `{}`)
					return
				}
				writeMatrixError(w, tt.status, tt.code, "no")
			})
			seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: "!r:x", SendAt: time.Now().Add(time.Hour)})
			ctx := context.Background()
			var err error
			if tt.cancel {
				err = svc.CancelScheduled(ctx, "!r:x", "syd_a")
			} else {
				err = svc.SendScheduledNow(ctx, "!r:x", "syd_a")
			}
			switch {
			case tt.anyErr:
				if err == nil {
					t.Error("err = nil, want an error")
				}
			case !errors.Is(err, tt.wantErr):
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantPath != "" && (*reqs)[0].path != tt.wantPath {
				t.Errorf("path = %s, want %s", (*reqs)[0].path, tt.wantPath)
			}
			if left := scheduledLeft(t, svc); left != tt.wantLeft {
				t.Errorf("%d messages left, want %d", left, tt.wantLeft)
			}
		})
	}
}

func TestDismissScheduled(t *testing.T) {
	svc, reqs := newScheduledTestService(t, DelayedEventsSupport{}, func(w http.ResponseWriter, _ delayedRequest) {
		t.Error("unexpected request")
	})
	seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: "!r:x", Failed: true})
	svc.DismissScheduled(context.Background(), "!r:x", "syd_a")
	if left := scheduledLeft(t, svc); left != 0 {
		t.Errorf("%d messages left", left)
	}
	if len(*reqs) != 0 {
		t.Error("dismissing asked the homeserver")
	}
}
