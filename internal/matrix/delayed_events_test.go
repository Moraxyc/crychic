// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type delayedRequest struct {
	method string
	path   string
	query  string
	body   map[string]any
}

// newDelayedEventsTestClient serves every request with respond and records
// what was asked.
func newDelayedEventsTestClient(t *testing.T, respond func(w http.ResponseWriter, r delayedRequest)) (*mautrix.Client, *[]delayedRequest) {
	t.Helper()
	var reqs []delayedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := delayedRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &req.body); err != nil {
				t.Errorf("request body is not a JSON object: %s", raw)
			}
		}
		reqs = append(reqs, req)
		w.Header().Set("Content-Type", "application/json")
		respond(w, req)
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli, &reqs
}

func writeMatrixError(w http.ResponseWriter, status int, code, msg string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"errcode": code, "error": msg})
}

func TestScheduleDelayedEventPaths(t *testing.T) {
	tests := []struct {
		name      string
		api       DelayedEventsAPI
		wantPath  string
		wantQuery string
		wantBody  map[string]any
	}{
		{
			name:     "stable",
			api:      DelayedEventsStable,
			wantPath: "/_matrix/client/v3/rooms/%21room:example.org/delayed_event/m.room.message/txn1",
			wantBody: map[string]any{"delay_ms": float64(90000), "content": map[string]any{"body": "hi"}},
		},
		{
			name:     "unstable",
			api:      DelayedEventsUnstable,
			wantPath: "/_matrix/client/unstable/org.matrix.msc4140/rooms/%21room:example.org/delayed_event/m.room.message/txn1",
			wantBody: map[string]any{"delay_ms": float64(90000), "content": map[string]any{"body": "hi"}},
		},
		{
			name:      "legacy",
			api:       DelayedEventsLegacy,
			wantPath:  "/_matrix/client/v3/rooms/%21room:example.org/send/m.room.message/txn1",
			wantQuery: "org.matrix.msc4140.delay=90000",
			wantBody:  map[string]any{"body": "hi"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
				_ = json.NewEncoder(w).Encode(map[string]string{"delay_id": "syd_abc"})
			})
			got, err := scheduleDelayedEvent(context.Background(), cli, tt.api, "!room:example.org", event.EventMessage,
				map[string]any{"body": "hi"}, 90*time.Second, "txn1")
			if err != nil {
				t.Fatal(err)
			}
			if got != "syd_abc" {
				t.Errorf("delay ID = %q, want syd_abc", got)
			}
			if len(*reqs) != 1 {
				t.Fatalf("got %d requests, want 1", len(*reqs))
			}
			req := (*reqs)[0]
			if req.method != http.MethodPut || req.path != tt.wantPath || req.query != tt.wantQuery {
				t.Errorf("request = %s %s?%s, want PUT %s?%s", req.method, req.path, req.query, tt.wantPath, tt.wantQuery)
			}
			gotBody, _ := json.Marshal(req.body)
			wantBody, _ := json.Marshal(tt.wantBody)
			if string(gotBody) != string(wantBody) {
				t.Errorf("body = %s, want %s", gotBody, wantBody)
			}
		})
	}
}

func TestScheduleDelayedEventRejectsWithoutCalling(t *testing.T) {
	cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
		t.Error("unexpected request")
	})
	ctx := context.Background()
	if _, err := scheduleDelayedEvent(ctx, cli, DelayedEventsUnsupported, "!r:x", event.EventMessage, map[string]any{}, time.Minute, "t"); !errors.Is(err, ErrDelayedEventsUnsupported) {
		t.Errorf("unsupported: err = %v", err)
	}
	if _, err := scheduleDelayedEvent(ctx, cli, DelayedEventsStable, "!r:x", event.EventMessage, map[string]any{}, 0, "t"); !errors.Is(err, ErrDelayTooLarge) {
		t.Errorf("zero delay: err = %v", err)
	}
	if len(*reqs) != 0 {
		t.Errorf("made %d requests, want 0", len(*reqs))
	}
}

func TestScheduleDelayedEventErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		code   string
		want   error
	}{
		{"stable too large", http.StatusBadRequest, "M_DELAY_TOO_LARGE", ErrDelayTooLarge},
		{"unstable too large", http.StatusBadRequest, "ORG.MATRIX.MSC4140_DELAY_TOO_LARGE", ErrDelayTooLarge},
		{"legacy too large", http.StatusBadRequest, "M_MAX_DELAY_EXCEEDED", ErrDelayTooLarge},
		{"too many", http.StatusTooManyRequests, "M_LIMIT_EXCEEDED", ErrTooManyScheduled},
		{"unrecognized", http.StatusNotFound, "M_UNRECOGNIZED", ErrDelayedEventsUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
				if tt.status == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "3600")
				}
				writeMatrixError(w, tt.status, tt.code, "no")
			})
			_, err := scheduleDelayedEvent(context.Background(), cli, DelayedEventsStable, "!r:x", event.EventMessage, map[string]any{}, time.Minute, "t")
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			// The scheduled-event limit must not be retried after Retry-After.
			if len(*reqs) != 1 {
				t.Errorf("made %d requests, want 1", len(*reqs))
			}
		})
	}
}

func TestScheduleDelayedEventMissingDelayID(t *testing.T) {
	cli, _ := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
		_, _ = io.WriteString(w, `{}`)
	})
	if _, err := scheduleDelayedEvent(context.Background(), cli, DelayedEventsStable, "!r:x", event.EventMessage, map[string]any{}, time.Minute, "t"); err == nil {
		t.Error("expected an error when the server returns no delay ID")
	}
}

func TestUpdateDelayedEventPaths(t *testing.T) {
	tests := []struct {
		api      DelayedEventsAPI
		wantPath string
		wantBody string
	}{
		{DelayedEventsStable, "/_matrix/client/v1/delayed_events/syd_abc/cancel", `{}`},
		{DelayedEventsUnstable, "/_matrix/client/unstable/org.matrix.msc4140/delayed_events/syd_abc/cancel", `{}`},
		{DelayedEventsLegacy, "/_matrix/client/unstable/org.matrix.msc4140/delayed_events/syd_abc", `{"action":"cancel"}`},
	}
	for _, tt := range tests {
		cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
			_, _ = io.WriteString(w, `{}`)
		})
		if err := updateDelayedEvent(context.Background(), cli, tt.api, "syd_abc", event.DelayActionCancel); err != nil {
			t.Fatalf("api %d: %v", tt.api, err)
		}
		req := (*reqs)[0]
		body, _ := json.Marshal(req.body)
		if req.method != http.MethodPost || req.path != tt.wantPath || string(body) != tt.wantBody {
			t.Errorf("api %d: request = %s %s %s, want POST %s %s", tt.api, req.method, req.path, body, tt.wantPath, tt.wantBody)
		}
	}
}

func TestUpdateDelayedEventErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		code   string
		want   error
	}{
		{"not found", http.StatusNotFound, "M_NOT_FOUND", ErrDelayedEventNotFound},
		{"conflict", http.StatusConflict, "M_UNKNOWN", ErrDelayedEventFinalised},
		{"bare 404", http.StatusNotFound, "", ErrDelayedEventsUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli, _ := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
				if tt.code == "" {
					w.WriteHeader(tt.status)
					return
				}
				writeMatrixError(w, tt.status, tt.code, "no")
			})
			err := updateDelayedEvent(context.Background(), cli, DelayedEventsStable, "syd_abc", event.DelayActionSend)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestLookupDelayedEvent(t *testing.T) {
	tests := []struct {
		name string
		resp string
		want DelayedEventStatus
	}{
		{
			name: "scheduled",
			resp: `{"delay_id":"syd_abc","room_id":"!r:x","type":"m.room.message","delay_ms":60000,"delayed_since_ts":1000,"content":{}}`,
			want: DelayedEventStatus{Outcome: DelayedEventScheduled, SendAt: time.UnixMilli(61000)},
		},
		{
			name: "sent",
			resp: `{"delay_id":"syd_abc","delay_ms":60000,"delayed_since_ts":1000,"finalised":{"event_id":"$sent","finalised_ts":61000}}`,
			want: DelayedEventStatus{Outcome: DelayedEventSent, EventID: "$sent"},
		},
		{
			name: "cancelled",
			resp: `{"delay_id":"syd_abc","delay_ms":60000,"delayed_since_ts":1000,"finalised":{"finalised_ts":5000}}`,
			want: DelayedEventStatus{Outcome: DelayedEventCancelled},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
				_, _ = io.WriteString(w, tt.resp)
			})
			got, err := lookupDelayedEvent(context.Background(), cli, DelayedEventsStable, "syd_abc")
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tt.want.Outcome || !got.SendAt.Equal(tt.want.SendAt) || got.EventID != tt.want.EventID || got.Err != nil {
				t.Errorf("status = %+v, want %+v", got, tt.want)
			}
			if p := (*reqs)[0].path; p != "/_matrix/client/v1/delayed_events/syd_abc" {
				t.Errorf("path = %s", p)
			}
		})
	}
}

func TestLookupDelayedEventFailed(t *testing.T) {
	cli, _ := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
		_, _ = io.WriteString(w, `{"delay_id":"syd_abc","finalised":{"error":{"errcode":"M_FORBIDDEN","error":"no power"},"finalised_ts":5}}`)
	})
	got, err := lookupDelayedEvent(context.Background(), cli, DelayedEventsUnstable, "syd_abc")
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != DelayedEventFailed || !errors.Is(got.Err, mautrix.MForbidden) {
		t.Errorf("status = %+v, want failed with M_FORBIDDEN", got)
	}
}

func TestLookupDelayedEventLegacy(t *testing.T) {
	tests := []struct {
		name    string
		resp    string
		want    DelayedEventOutcome
		wantErr error
	}{
		{"scheduled", `{"scheduled":[{"delay_id":"syd_abc","delay":60000,"running_since":1000}]}`, DelayedEventScheduled, nil},
		{"sent", `{"finalised":[{"scheduled_event":{"delay_id":"syd_abc"},"outcome":"send","reason":"delay","event_id":"$e"}]}`, DelayedEventSent, nil},
		{"cancelled", `{"finalised":[{"scheduled_event":{"delay_id":"syd_abc"},"outcome":"cancel","reason":"action"}]}`, DelayedEventCancelled, nil},
		{"failed", `{"finalised":[{"scheduled_event":{"delay_id":"syd_abc"},"outcome":"cancel","reason":"error","error":{"errcode":"M_FORBIDDEN"}}]}`, DelayedEventFailed, nil},
		{"deprecated keys", `{"delayed_events":[{"delay_id":"syd_abc","delay":1,"running_since":1}]}`, DelayedEventScheduled, nil},
		{"other events only", `{"scheduled":[{"delay_id":"syd_other"}]}`, 0, ErrDelayedEventNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
				_, _ = io.WriteString(w, tt.resp)
			})
			got, err := lookupDelayedEvent(context.Background(), cli, DelayedEventsLegacy, "syd_abc")
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tt.want {
				t.Errorf("outcome = %d, want %d", got.Outcome, tt.want)
			}
			if req := (*reqs)[0]; req.path != "/_matrix/client/unstable/org.matrix.msc4140/delayed_events" || req.query != "delay_id=syd_abc" {
				t.Errorf("request = %s?%s", req.path, req.query)
			}
		})
	}
}

func TestDelayedEventsCallsNeedDelayID(t *testing.T) {
	cli, _ := newDelayedEventsTestClient(t, func(w http.ResponseWriter, _ delayedRequest) {
		t.Error("unexpected request")
	})
	var empty id.DelayID
	if err := updateDelayedEvent(context.Background(), cli, DelayedEventsStable, empty, event.DelayActionSend); !errors.Is(err, ErrDelayedEventNotFound) {
		t.Errorf("update: err = %v", err)
	}
	if _, err := lookupDelayedEvent(context.Background(), cli, DelayedEventsStable, empty); !errors.Is(err, ErrDelayedEventNotFound) {
		t.Errorf("lookup: err = %v", err)
	}
}
