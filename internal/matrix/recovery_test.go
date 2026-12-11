// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/event"
)

// accountDataServer records account data PUTs in order. failType makes the
// PUT of that event type fail once.
type accountDataServer struct {
	mu       sync.Mutex
	order    []string
	data     map[string]json.RawMessage
	failType string
}

func newAccountDataServer(t *testing.T) (*accountDataServer, *mautrix.Client) {
	t.Helper()
	ads := &accountDataServer{data: map[string]json.RawMessage{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/_matrix/client/v3/user/@alice:example.org/account_data/"
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED"}`))
			return
		}
		eventType := strings.TrimPrefix(r.URL.Path, prefix)
		raw, _ := io.ReadAll(r.Body)
		ads.mu.Lock()
		defer ads.mu.Unlock()
		if eventType == ads.failType {
			ads.failType = ""
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN"}`))
			return
		}
		ads.order = append(ads.order, eventType)
		ads.data[eventType] = raw
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return ads, cli
}

func testRecoverySecrets(t *testing.T) recoverySecrets {
	t.Helper()
	seed := func() []byte {
		k, err := olm.NewPKSigning()
		if err != nil {
			t.Fatal(err)
		}
		return k.Seed()
	}
	backupKey, err := backup.NewMegolmBackupKey()
	if err != nil {
		t.Fatal(err)
	}
	return recoverySecrets{
		crossSigning: crypto.CrossSigningSeeds{MasterKey: seed(), SelfSigningKey: seed(), UserSigningKey: seed()},
		backupKey:    backupKey,
	}
}

func TestNewRecoveryKeyRoundTrips(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	got, err := key.key.Metadata.VerifyRecoveryKey(key.key.ID, key.String())
	if err != nil {
		t.Fatalf("VerifyRecoveryKey: %v", err)
	}
	if !bytes.Equal(got.Key, key.key.Key) {
		t.Fatal("recovery key does not decode to the generated key")
	}
}

func TestStoreRecoverySecrets(t *testing.T) {
	ads, cli := newAccountDataServer(t)
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	secrets := testRecoverySecrets(t)
	if err := storeRecoverySecrets(context.Background(), ssss.NewSSSSMachine(cli), key, secrets); err != nil {
		t.Fatal(err)
	}

	keyDataType := event.AccountDataSecretStorageKey.Type + "." + key.key.ID
	if first, last := ads.order[0], ads.order[len(ads.order)-1]; first != keyDataType || last != event.AccountDataSecretStorageDefaultKey.Type {
		t.Fatalf("write order = %v, want key metadata first and the default key last", ads.order)
	}
	var def ssss.DefaultSecretStorageKeyContent
	if err := json.Unmarshal(ads.data[event.AccountDataSecretStorageDefaultKey.Type], &def); err != nil || def.KeyID != key.key.ID {
		t.Fatalf("default key = %+v, %v; want %s", def, err, key.key.ID)
	}
	for _, entry := range secrets.entries() {
		var content ssss.EncryptedAccountDataEventContent
		if err := json.Unmarshal(ads.data[entry.eventType.Type], &content); err != nil {
			t.Fatalf("%s: %v", entry.eventType.Type, err)
		}
		if len(content.Encrypted) != 1 {
			t.Fatalf("%s is encrypted with %d keys, want only the new one", entry.eventType.Type, len(content.Encrypted))
		}
		got, err := content.Decrypt(entry.eventType.Type, key.key)
		if err != nil || !bytes.Equal(got, entry.data) {
			t.Fatalf("%s decrypts to %x, %v; want %x", entry.eventType.Type, got, err, entry.data)
		}
	}
}

func TestStoreRecoverySecretsLeavesDefaultOnFailure(t *testing.T) {
	ads, cli := newAccountDataServer(t)
	ads.failType = event.AccountDataMegolmBackupKey.Type
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	mach := ssss.NewSSSSMachine(cli)
	secrets := testRecoverySecrets(t)
	if err := storeRecoverySecrets(context.Background(), mach, key, secrets); err == nil {
		t.Fatal("storeRecoverySecrets succeeded despite a failed write")
	}
	if _, ok := ads.data[event.AccountDataSecretStorageDefaultKey.Type]; ok {
		t.Fatal("default key changed although a secret was not stored")
	}
	if err := storeRecoverySecrets(context.Background(), mach, key, secrets); err != nil {
		t.Fatalf("retry with the same key: %v", err)
	}
}

func TestLocalRecoverySecrets(t *testing.T) {
	secrets := testRecoverySecrets(t)
	full, err := secrets.crossSigning.Decode()
	if err != nil {
		t.Fatal(err)
	}
	publicOnly := full
	publicOnly.MasterKey = publicOnlySigningKey{pub: full.MasterKey.PublicKey()}

	tests := []struct {
		name      string
		keys      *crypto.CrossSigningKeysCache
		backupKey *backup.MegolmBackupKey
		wantErr   bool
	}{
		{"all secrets", &full, secrets.backupKey, false},
		{"no cross-signing keys", nil, secrets.backupKey, true},
		{"master key not shared", &publicOnly, secrets.backupKey, true},
		{"no backup key", &full, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := localRecoverySecrets(tt.keys, tt.backupKey)
			if tt.wantErr {
				if !errors.Is(err, ErrRecoverySecretsMissing) {
					t.Fatalf("err = %v, want ErrRecoverySecretsMissing", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.crossSigning.MasterKey, secrets.crossSigning.MasterKey) || got.backupKey != secrets.backupKey {
				t.Fatal("secrets differ from the device's keys")
			}
		})
	}
}
