// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
)

func newUnauthenticatedTestClient(t *testing.T) *HiClient {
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
	if err := client.CryptoStore.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestHomeserverRedirectRejectsDowngrade(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("followed insecure redirect")
	}))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusTemporaryRedirect)
	}))
	defer secure.Close()
	client := newUnauthenticatedTestClient(t).Client.Client
	client.Transport = secure.Client().Transport
	resp, err := client.Post(secure.URL, "application/json", strings.NewReader("{}"))
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrInsecureHomeserver) {
		t.Fatalf("expected downgrade rejection, got %v", err)
	}
}

func TestServerProvidedHomeserverURL(t *testing.T) {
	for _, raw := range []string{"http://hs:8008", "http://localhost", "https:///missing", "//host"} {
		if _, err := secureHomeserverURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := secureHomeserverURL("https://example.org/matrix"); err != nil {
		t.Fatal(err)
	}
}

func TestCompleteRegisterResolvesMissingDeviceID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_matrix/client/versions":
			_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11"]}`))
		case r.URL.Path == "/_matrix/client/v3/account/whoami":
			if r.Header.Get("Authorization") != "Bearer reg-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"user_id":   "@alice:example.org",
				"device_id": "WHOAMIDEV",
			})
		case r.URL.Path == "/_matrix/client/v3/keys/upload":
			_, _ = w.Write([]byte(`{"one_time_key_counts":{"signed_curve25519":50}}`))
		case r.URL.Path == "/_matrix/client/v3/keys/query":
			_, _ = w.Write([]byte(`{"device_keys":{},"master_keys":{},"self_signing_keys":{},"user_signing_keys":{}}`))
		case strings.Contains(r.URL.Path, "/account_data/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"Not found"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := newUnauthenticatedTestClient(t)
	if err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{UserID: "@alice:example.org"}); err == nil {
		t.Fatal("expected error for missing access token")
	}

	err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{
		UserID:      "@alice:example.org",
		AccessToken: "reg-tok",
	})
	if err != nil {
		t.Fatalf("CompleteRegister: %v", err)
	}
	if !client.IsLoggedIn() || client.Account.DeviceID != "WHOAMIDEV" || client.Client.DeviceID != "WHOAMIDEV" {
		t.Fatalf("account = %+v, want device WHOAMIDEV", client.Account)
	}
	if !client.VerificationState.StateChecked || client.VerificationState.IsVerified {
		t.Fatalf("verification state = %+v, want StateChecked=true IsVerified=false", client.VerificationState)
	}
	if err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{
		UserID:      "@bob:example.org",
		DeviceID:    "DEV2",
		AccessToken: "tok2",
	}); err == nil {
		t.Fatal("expected error when already logged in")
	}
}

func TestGuestLoadAndSync(t *testing.T) {
	var count atomic.Int32
	denied := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_matrix/client/versions":
			w.Write([]byte(`{"versions":["v1.1","v1.11"],"unstable_features":{"org.matrix.simplified_msc3575":true}}`))
		case "/_matrix/client/v3/account/whoami":
			http.NotFound(w, r)
		case "/_matrix/client/v3/sync":
			if filter := r.URL.Query().Get("filter"); len(filter) == 0 || filter[0] != '{' {
				t.Error("expected inline guest filter")
			}
			if count.Add(1) == 1 {
				w.Write([]byte(`{"next_batch":"s1","device_lists":{"changed":["@a:test"]},"to_device":{"events":[{"type":"m.room.encrypted","content":{}}]}}`))
				return
			}
			w.WriteHeader(403)
			w.Write([]byte(`{"errcode":"M_GUEST_ACCESS_FORBIDDEN"}`))
			select {
			case denied <- struct{}{}:
			default:
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h := newUnauthenticatedTestClient(t)
	ctx := t.Context()
	if err := h.CompleteGuestRegister(ctx, srv.URL, &mautrix.RespRegister{UserID: "@guest:test", AccessToken: "guest"}); err != nil {
		t.Fatal(err)
	}
	h.Account = nil
	h.Client.ClearCredentials()
	h.VerificationState.IsVerified = false
	h.Crypto = nil
	if err := h.Load(ctx, "@guest:test"); err != nil {
		t.Fatal(err)
	}
	if !h.IsGuest() || !h.VerificationState.IsVerified || h.useSlidingSync() || h.Client.AccessToken != "guest" {
		t.Fatal("guest not restored")
	}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer h.PauseSync()
	select {
	case <-denied:
	case <-time.After(10 * time.Second):
		t.Fatal("no incremental sync")
	}
	for deadline := time.Now().Add(10 * time.Second); h.IsSyncing() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if h.IsSyncing() || count.Load() != 2 || !h.IsGuest() {
		t.Fatal("guest sync did not stop cleanly")
	}
}
