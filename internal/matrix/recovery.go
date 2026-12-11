// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

// RecoveryKey encrypts the account's cross-signing and key backup secrets
// in server-side secret storage. Another device that has it can verify
// itself without the user's other devices.
type RecoveryKey struct {
	key *ssss.Key
}

// NewRecoveryKey generates a random recovery key. Nothing is stored until
// the key is applied.
func NewRecoveryKey() (*RecoveryKey, error) {
	key, err := ssss.NewKey("")
	if err != nil {
		return nil, fmt.Errorf("generate recovery key: %w", err)
	}
	return &RecoveryKey{key: key}, nil
}

// String returns the key in the base58 form other Matrix clients accept,
// in groups of four characters.
func (k *RecoveryKey) String() string {
	return k.key.RecoveryKey()
}

// recoverySecrets are the secrets a device needs to verify itself: the
// private cross-signing keys and the key backup key.
type recoverySecrets struct {
	crossSigning crypto.CrossSigningSeeds
	backupKey    *backup.MegolmBackupKey
}

func (r recoverySecrets) entries() []struct {
	eventType event.Type
	data      []byte
} {
	return []struct {
		eventType event.Type
		data      []byte
	}{
		{event.AccountDataCrossSigningMaster, r.crossSigning.MasterKey},
		{event.AccountDataCrossSigningSelf, r.crossSigning.SelfSigningKey},
		{event.AccountDataCrossSigningUser, r.crossSigning.UserSigningKey},
		{event.AccountDataMegolmBackupKey, r.backupKey.Bytes()},
	}
}

// storeRecoverySecrets encrypts secrets with key in secret storage, then
// makes key the default. Writing the default last means another client never
// finds a default key that cannot decrypt the secrets, and a failed attempt
// can be retried with the same key.
func storeRecoverySecrets(ctx context.Context, mach *ssss.Machine, key *RecoveryKey, secrets recoverySecrets) error {
	if err := mach.SetKeyData(ctx, key.key.ID, key.key.Metadata); err != nil {
		return fmt.Errorf("store recovery key metadata: %w", err)
	}
	for _, entry := range secrets.entries() {
		if err := mach.SetEncryptedAccountData(ctx, entry.eventType, entry.data, key.key); err != nil {
			return fmt.Errorf("store %s: %w", entry.eventType.Type, err)
		}
	}
	if err := mach.SetDefaultKeyID(ctx, key.key.ID); err != nil {
		return fmt.Errorf("set default recovery key: %w", err)
	}
	return nil
}

// ChangeRecoveryKey stores this device's secrets under key, which replaces
// the account's recovery key. The device must hold all the secrets, which a
// device verified by a client that keeps the master key to itself does not;
// it gets ErrRecoverySecretsMissing and can reset encryption instead.
func (s *Service) ChangeRecoveryKey(ctx context.Context, key *RecoveryKey) error {
	if s.client == nil || s.client.Crypto == nil {
		return ErrClientUnavailable
	}
	secrets, err := localRecoverySecrets(s.client.Crypto.CrossSigningKeys, s.client.KeyBackupKey)
	if err != nil {
		return err
	}
	if err = storeRecoverySecrets(ctx, s.client.Crypto.SSSS, key, secrets); err != nil {
		return err
	}
	s.recordRecoveryKeySet()
	return nil
}

// CanChangeRecoveryKey reports whether ChangeRecoveryKey can work: this
// device holds every secret the recovery key stores.
func (s *Service) CanChangeRecoveryKey() bool {
	if s.client == nil || s.client.Crypto == nil {
		return false
	}
	_, err := localRecoverySecrets(s.client.Crypto.CrossSigningKeys, s.client.KeyBackupKey)
	return err == nil
}

func localRecoverySecrets(keys *crypto.CrossSigningKeysCache, backupKey *backup.MegolmBackupKey) (recoverySecrets, error) {
	if keys == nil || keys.MasterKey == nil || len(keys.MasterKey.Seed()) == 0 ||
		keys.SelfSigningKey == nil || keys.UserSigningKey == nil || backupKey == nil {
		return recoverySecrets{}, ErrRecoverySecretsMissing
	}
	return recoverySecrets{crossSigning: keys.Seeds(), backupKey: backupKey}, nil
}

// recordRecoveryKeySet tells the UI that the account now has a recovery key.
func (s *Service) recordRecoveryKeySet() {
	s.client.VerificationState.HasSSSS = true
	s.store.WithLock(func(st *state.Store) {
		st.Account.HasSSSS = true
	})
	s.notify()
}
