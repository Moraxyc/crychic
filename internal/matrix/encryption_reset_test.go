// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/signatures"
	"maunium.net/go/mautrix/id"
)

const resetUserID = id.UserID("@alice:example.org")

// deviceSigningServer answers device_signing/upload like a homeserver that
// wants a password, or a browser stage when browserStage is set, and records
// each request body.
func deviceSigningServer(t *testing.T, browserStage bool, bodies *[]map[string]any) *crypto.OlmMachine {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/keys/device_signing/upload" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		auth, _ := body["auth"].(map[string]any)
		switch {
		case browserStage && auth == nil:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.oauth"]}],"params":{"m.oauth":{"url":"https://auth.example.org/account?action=org.matrix.cross_signing_reset"}}}`))
		case browserStage && auth["session"] == "S":
			_, _ = w.Write([]byte(`{}`))
		case auth == nil:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{}}`))
		case auth["password"] == "right":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{},"errcode":"M_FORBIDDEN","error":"Invalid password"}`))
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, resetUserID, "token")
	if err != nil {
		t.Fatal(err)
	}
	cli.DeviceID = "DEVICE"
	mach := crypto.NewOlmMachine(cli, nil, crypto.NewMemoryStore(nil), nil)
	if err := mach.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return mach
}

func TestPublishIdentityAsksForPassword(t *testing.T) {
	var bodies []map[string]any
	mach := deviceSigningServer(t, false, &bodies)
	r, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	err = publishIdentity(ctx, mach, r.identity, nil)
	var uiaErr *UIARequiredError
	if !errors.As(err, &uiaErr) || !uiaErr.PasswordFlow || uiaErr.Rejected {
		t.Fatalf("first attempt: err = %v, want a password request", err)
	}
	if mach.CrossSigningKeys != nil {
		t.Fatal("identity imported before the server accepted it")
	}

	err = publishIdentity(ctx, mach, r.identity, uiaErr.Answer("wrong"))
	if !errors.As(err, &uiaErr) || !uiaErr.Rejected {
		t.Fatalf("wrong password: err = %v, want a rejected request", err)
	}

	if err = publishIdentity(ctx, mach, r.identity, uiaErr.Answer("right")); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if auth, _ := bodies[2]["auth"].(map[string]any); auth["session"] != "S" || auth["type"] != string(mautrix.AuthTypePassword) {
		t.Fatalf("auth = %v, want the password stage in session S", auth)
	}
	if mach.CrossSigningKeys == nil || mach.CrossSigningKeys.MasterKey.PublicKey() != r.identity.MasterKey.PublicKey() {
		t.Fatal("new identity not imported")
	}
	pub, err := mach.GetCrossSigningPublicKeys(ctx, resetUserID)
	if err != nil || pub == nil || pub.SelfSigningKey != r.identity.SelfSigningKey.PublicKey() {
		t.Fatalf("stored identity = %+v, %v; want the new keys", pub, err)
	}
	signed, err := mach.CryptoStore.IsKeySignedBy(ctx, resetUserID, pub.MasterKey, resetUserID, mach.OwnIdentity().SigningKey)
	if err != nil || !signed {
		t.Fatalf("master key signed by this device = %v, %v; want true", signed, err)
	}
}

func TestPublishIdentitySignsKeys(t *testing.T) {
	var bodies []map[string]any
	mach := deviceSigningServer(t, false, &bodies)
	r, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	if err := publishIdentity(context.Background(), mach, r.identity, &UIAuth{Session: "S", Stage: mautrix.AuthTypePassword, Password: "right"}); err != nil {
		t.Fatal(err)
	}
	decode := func(field string) mautrix.CrossSigningKeys {
		raw, _ := json.Marshal(bodies[0][field])
		var k mautrix.CrossSigningKeys
		if err := json.Unmarshal(raw, &k); err != nil {
			t.Fatalf("%s: %v", field, err)
		}
		return k
	}
	masterPub := r.identity.MasterKey.PublicKey()
	checks := []struct {
		field   string
		keyName string
		key     id.Ed25519
	}{
		{"master_key", "DEVICE", mach.OwnIdentity().SigningKey},
		{"self_signing_key", masterPub.String(), masterPub},
		{"user_signing_key", masterPub.String(), masterPub},
	}
	for _, c := range checks {
		ok, err := signatures.VerifySignatureJSON(decode(c.field), resetUserID, c.keyName, c.key)
		if err != nil || !ok {
			t.Errorf("%s signature by %s = %v, %v; want valid", c.field, c.keyName, ok, err)
		}
	}
}

func TestPublishIdentityBrowserStage(t *testing.T) {
	var bodies []map[string]any
	mach := deviceSigningServer(t, true, &bodies)
	r, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	err = publishIdentity(context.Background(), mach, r.identity, nil)
	var uiaErr *UIARequiredError
	if !errors.As(err, &uiaErr) || uiaErr.PasswordFlow || uiaErr.ApprovalURL == "" {
		t.Fatalf("err = %v, want a browser stage with the approval page", err)
	}
	// The session the user approved in the browser goes with the first
	// request of the retry, not a new one.
	if err := publishIdentity(context.Background(), mach, r.identity, uiaErr.Answer("")); err != nil {
		t.Fatalf("after approval: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
}

func TestCreateKeyBackupSignsAuthData(t *testing.T) {
	var got mautrix.ReqRoomKeysVersionCreate[backup.MegolmAuthData]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v3/room_keys/version" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"7"}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, resetUserID, "token")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	version, err := createKeyBackup(context.Background(), cli, r.identity.MasterKey, r.backupKey)
	if err != nil || version != "7" {
		t.Fatalf("createKeyBackup = %q, %v; want 7", version, err)
	}
	if got.Algorithm != id.KeyBackupAlgorithmMegolmBackupV1 {
		t.Fatalf("algorithm = %s", got.Algorithm)
	}
	if want := base64.RawStdEncoding.EncodeToString(r.backupKey.PublicKey().Bytes()); string(got.AuthData.PublicKey) != want {
		t.Fatalf("public key = %s, want %s", got.AuthData.PublicKey, want)
	}
	masterPub := r.identity.MasterKey.PublicKey()
	ok, err := signatures.VerifySignatureJSON(got.AuthData, resetUserID, masterPub.String(), masterPub)
	if err != nil || !ok {
		t.Fatalf("auth data signed by master = %v, %v; want valid", ok, err)
	}
}

func TestStoreLocalSecrets(t *testing.T) {
	store := crypto.NewMemoryStore(nil)
	r, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	if err := storeLocalSecrets(context.Background(), store, r.secrets()); err != nil {
		t.Fatal(err)
	}
	want := map[id.Secret][]byte{
		id.SecretXSMaster:       r.identity.MasterKey.Seed(),
		id.SecretXSSelfSigning:  r.identity.SelfSigningKey.Seed(),
		id.SecretXSUserSigning:  r.identity.UserSigningKey.Seed(),
		id.SecretMegolmBackupV1: r.backupKey.Bytes(),
	}
	for name, data := range want {
		got, err := store.GetSecret(context.Background(), name)
		// hicli reads these secrets as padded base64.
		if err != nil || got != base64.StdEncoding.EncodeToString(data) {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
}
