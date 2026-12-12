// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/crypto/signatures"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// EncryptionReset is a new encryption identity for the account: new
// cross-signing keys, a new key backup, and the recovery key that stores
// both. Show Key to the user, then apply the reset with ResetEncryption.
// When that asks for authentication, call it again with the same reset,
// so the recovery key the user saved stays valid.
type EncryptionReset struct {
	Key *RecoveryKey

	identity  *crypto.CrossSigningKeysCache
	backupKey *backup.MegolmBackupKey

	// Progress of an earlier attempt, so a retry does not redo steps the
	// server already accepted.
	published     bool
	backupVersion id.KeyBackupVersion
}

// NewEncryptionReset generates the keys of a reset. Nothing leaves the
// device until ResetEncryption.
func NewEncryptionReset() (*EncryptionReset, error) {
	key, err := NewRecoveryKey()
	if err != nil {
		return nil, err
	}
	var identity crypto.CrossSigningKeysCache
	for _, k := range []*olm.PKSigning{&identity.MasterKey, &identity.SelfSigningKey, &identity.UserSigningKey} {
		if *k, err = olm.NewPKSigning(); err != nil {
			return nil, fmt.Errorf("generate cross-signing key: %w", err)
		}
	}
	backupKey, err := backup.NewMegolmBackupKey()
	if err != nil {
		return nil, fmt.Errorf("generate key backup key: %w", err)
	}
	return &EncryptionReset{Key: key, identity: &identity, backupKey: backupKey}, nil
}

func (r *EncryptionReset) secrets() recoverySecrets {
	return recoverySecrets{crossSigning: r.identity.Seeds(), backupKey: r.backupKey}
}

// ResetEncryption replaces the account's cross-signing keys and key backup
// with r's and stores them under r.Key. The user's other devices and
// contacts then need to verify this account again, and messages only the
// old key backup holds can no longer be decrypted. Without auth, or when
// auth is not enough, it returns a *UIARequiredError. An unverified device
// is verified and starts syncing.
func (s *Service) ResetEncryption(ctx context.Context, r *EncryptionReset, auth *UIAuth) error {
	cli := s.client
	if cli == nil || cli.Account == nil || cli.Crypto == nil || cli.CryptoStore == nil {
		return ErrClientUnavailable
	}
	mach := cli.Crypto
	if !r.published {
		if err := publishIdentity(ctx, mach, r.identity, auth); err != nil {
			return err
		}
		r.published = true
	}
	if r.backupVersion == "" {
		version, err := createKeyBackup(ctx, mach.Client, r.identity.MasterKey, r.backupKey)
		if err != nil {
			return err
		}
		r.backupVersion = version
	}
	if err := storeLocalSecrets(ctx, cli.CryptoStore, r.secrets()); err != nil {
		return err
	}
	if err := mach.SetKeyBackupVersion(ctx, r.backupVersion); err != nil {
		return fmt.Errorf("store key backup version: %w", err)
	}
	if err := storeRecoverySecrets(ctx, mach.SSSS, r.Key, r.secrets()); err != nil {
		return err
	}
	if err := mach.SignOwnDevice(ctx, mach.OwnIdentity()); err != nil {
		return fmt.Errorf("sign own device: %w", err)
	}
	if err := mach.SignOwnMasterKey(ctx); err != nil {
		return fmt.Errorf("sign own master key: %w", err)
	}
	cli.KeyBackupKey = r.backupKey
	cli.KeyBackupVersion = r.backupVersion
	if cli.VerificationState.IsVerified {
		cli.VerificationState.HasCrossSigning = true
		s.store.WithLock(func(st *state.Store) { st.Account.HasCrossSigning = true })
		s.recordRecoveryKeySet()
		return nil
	}
	s.DismissVerification()
	return s.startVerifiedSession(ctx)
}

// publishIdentity uploads keys as the account's cross-signing identity,
// with the master key signed by this device. Unlike
// crypto.OlmMachine.PublishCrossSigningKeys, it sends auth with the first
// request, so a stage the user completed in the browser counts, and it
// reports what the server wants as a *UIARequiredError.
func publishIdentity(ctx context.Context, mach *crypto.OlmMachine, keys *crypto.CrossSigningKeysCache, auth *UIAuth) error {
	cli := mach.Client
	userID := cli.UserID
	pub := keys.PublicKeys()
	key := func(usage id.CrossSigningUsage, k id.Ed25519) mautrix.CrossSigningKeys {
		return mautrix.CrossSigningKeys{
			UserID: userID,
			Usage:  []id.CrossSigningUsage{usage},
			Keys:   map[id.KeyID]id.Ed25519{id.NewKeyID(id.KeyAlgorithmEd25519, k.String()): k},
		}
	}
	master := key(id.XSUsageMaster, pub.MasterKey)
	self := key(id.XSUsageSelfSigning, pub.SelfSigningKey)
	user := key(id.XSUsageUserSigning, pub.UserSigningKey)

	masterSig, err := mach.GetAccount().SignJSON(master)
	if err != nil {
		return fmt.Errorf("sign master key: %w", err)
	}
	master.Signatures = signatures.NewSingleSignature(userID, id.KeyAlgorithmEd25519, cli.DeviceID.String(), masterSig)
	selfSig, err := keys.MasterKey.SignJSON(self)
	if err != nil {
		return fmt.Errorf("sign self-signing key: %w", err)
	}
	self.Signatures = signatures.NewSingleSignature(userID, id.KeyAlgorithmEd25519, pub.MasterKey.String(), selfSig)
	userSig, err := keys.MasterKey.SignJSON(user)
	if err != nil {
		return fmt.Errorf("sign user-signing key: %w", err)
	}
	user.Signatures = signatures.NewSingleSignature(userID, id.KeyAlgorithmEd25519, pub.MasterKey.String(), userSig)

	content, err := cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method: http.MethodPost,
		URL:    cli.BuildClientURL("v3", "keys", "device_signing", "upload"),
		RequestJSON: &mautrix.UploadCrossSigningKeysReq[any]{
			Master:      master,
			SelfSigning: self,
			UserSigning: user,
			Auth:        auth.authData(userID),
		},
		SensitiveContent: auth != nil,
	})
	if err != nil {
		return uiaRequired(err, content, auth != nil)
	}

	// Record the new identity locally, as the server will report it, so the
	// device stays verified if it restarts before the next key query.
	store := mach.CryptoStore
	for _, k := range []struct {
		usage id.CrossSigningUsage
		key   id.Ed25519
		sig   string
		by    id.Ed25519
	}{
		{id.XSUsageMaster, pub.MasterKey, masterSig, mach.OwnIdentity().SigningKey},
		{id.XSUsageSelfSigning, pub.SelfSigningKey, selfSig, pub.MasterKey},
		{id.XSUsageUserSigning, pub.UserSigningKey, userSig, pub.MasterKey},
	} {
		if err := store.PutCrossSigningKey(ctx, userID, k.usage, k.key); err != nil {
			return fmt.Errorf("store %s key: %w", k.usage, err)
		}
		if err := store.PutSignature(ctx, userID, k.key, userID, k.by, k.sig); err != nil {
			return fmt.Errorf("store %s key signature: %w", k.usage, err)
		}
	}
	return mach.ImportCrossSigningKeys(keys.Seeds())
}

// createKeyBackup starts a key backup version for backupKey, signed by the
// master key so other devices trust it.
func createKeyBackup(ctx context.Context, cli *mautrix.Client, master olm.PKSigning, backupKey *backup.MegolmBackupKey) (id.KeyBackupVersion, error) {
	authData := backup.MegolmAuthData{
		PublicKey: id.Ed25519(base64.RawStdEncoding.EncodeToString(backupKey.PublicKey().Bytes())),
	}
	sig, err := master.SignJSON(&authData)
	if err != nil {
		return "", fmt.Errorf("sign key backup: %w", err)
	}
	authData.Signatures = signatures.NewSingleSignature(cli.UserID, id.KeyAlgorithmEd25519, master.PublicKey().String(), sig)
	resp, err := cli.CreateKeyBackupVersion(ctx, &mautrix.ReqRoomKeysVersionCreate[backup.MegolmAuthData]{
		Algorithm: id.KeyBackupAlgorithmMegolmBackupV1,
		AuthData:  authData,
	})
	if err != nil {
		return "", fmt.Errorf("create key backup: %w", err)
	}
	return resp.Version, nil
}

// storeLocalSecrets keeps secrets in the crypto store, where hicli loads
// them when the session starts.
func storeLocalSecrets(ctx context.Context, store crypto.Store, secrets recoverySecrets) error {
	for _, s := range []struct {
		name id.Secret
		data []byte
	}{
		{id.SecretXSMaster, secrets.crossSigning.MasterKey},
		{id.SecretXSSelfSigning, secrets.crossSigning.SelfSigningKey},
		{id.SecretXSUserSigning, secrets.crossSigning.UserSigningKey},
		{id.SecretMegolmBackupV1, secrets.backupKey.Bytes()},
	} {
		if err := store.PutSecret(ctx, s.name, base64.StdEncoding.EncodeToString(s.data)); err != nil {
			return fmt.Errorf("store secret %s: %w", s.name, err)
		}
	}
	return nil
}
