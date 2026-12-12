// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// ThreePIDMedium is the kind of a third-party identifier on the account.
type ThreePIDMedium string

const (
	ThreePIDEmail ThreePIDMedium = "email"
	// ThreePIDPhone addresses are MSISDNs: the international number
	// without its leading "+".
	ThreePIDPhone ThreePIDMedium = "msisdn"
)

// ThreePID is an email address or phone number bound to the account.
type ThreePID struct {
	Medium  ThreePIDMedium `json:"medium"`
	Address string         `json:"address"`
}

// Errors the server returns while adding a third-party identifier.
var (
	ErrThreePIDInUse        = errors.New("this address is already in use")
	ErrThreePIDDenied       = errors.New("this server does not allow this address")
	ErrThreePIDUnsupported  = errors.New("this server does not support adding this kind of address")
	ErrThreePIDNotValidated = errors.New("the address has not been confirmed yet")
	ErrThreePIDCodeInvalid  = errors.New("the code is not correct")
	ErrThreePIDPhoneFormat  = errors.New("enter the phone number with its country code, starting with +")
)

// Spec error codes mautrix does not name.
const (
	errCodeThreePIDInUse        = "M_THREEPID_IN_USE"
	errCodeThreePIDDenied       = "M_THREEPID_DENIED"
	errCodeThreePIDNotSupported = "M_THREEPID_MEDIUM_NOT_SUPPORTED"
	errCodeThreePIDAuthFailed   = "M_THREEPID_AUTH_FAILED"
)

// unknownRegionForInternational is libphonenumber's region for a number
// whose country code it reads from the number itself.
const unknownRegionForInternational = "ZZ"

// ThreePIDValidation is a confirmation the server started for a new
// address. The user confirms an email by its link and a phone number by its
// code, after which AddThreePID binds the address.
type ThreePIDValidation struct {
	ClientSecret string
	SID          string
	// SubmitURL takes the code sent to a phone number. It may be on another
	// server, so it never receives the access token.
	SubmitURL string
}

// ThreePIDs lists the email addresses and phone numbers on the account.
func (s *Service) ThreePIDs(ctx context.Context) ([]ThreePID, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	return threePIDs(ctx, s.client.Client)
}

func threePIDs(ctx context.Context, cli *mautrix.Client) ([]ThreePID, error) {
	var resp struct {
		ThreePIDs []ThreePID `json:"threepids"`
	}
	if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL("v3", "account", "3pid"), nil, &resp); err != nil {
		return nil, err
	}
	out := make([]ThreePID, 0, len(resp.ThreePIDs))
	for _, p := range resp.ThreePIDs {
		if p.Medium == ThreePIDEmail || p.Medium == ThreePIDPhone {
			out = append(out, p)
		}
	}
	return out, nil
}

// RequestEmailValidation has the server mail a confirmation link to email.
func (s *Service) RequestEmailValidation(ctx context.Context, email string) (*ThreePIDValidation, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	return requestEmailValidation(ctx, s.client.Client, email)
}

func requestEmailValidation(ctx context.Context, cli *mautrix.Client, email string) (*ThreePIDValidation, error) {
	return requestThreePIDValidation(ctx, cli, "email", func(secret string) any {
		return map[string]any{"client_secret": secret, "email": strings.TrimSpace(email), "send_attempt": 1}
	})
}

// RequestPhoneValidation has the server text a code to phone, an
// international number starting with "+".
func (s *Service) RequestPhoneValidation(ctx context.Context, phone string) (*ThreePIDValidation, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	return requestPhoneValidation(ctx, s.client.Client, phone)
}

func requestPhoneValidation(ctx context.Context, cli *mautrix.Client, phone string) (*ThreePIDValidation, error) {
	phone = strings.TrimSpace(phone)
	if !strings.HasPrefix(phone, "+") {
		return nil, ErrThreePIDPhoneFormat
	}
	return requestThreePIDValidation(ctx, cli, "msisdn", func(secret string) any {
		// The country is where phone_number would be dialled from. A
		// number in international format needs none.
		return map[string]any{"client_secret": secret, "country": unknownRegionForInternational, "phone_number": phone, "send_attempt": 1}
	})
}

func requestThreePIDValidation(ctx context.Context, cli *mautrix.Client, medium string, body func(secret string) any) (*ThreePIDValidation, error) {
	secret := rand.Text()
	var resp struct {
		SID       string `json:"sid"`
		SubmitURL string `json:"submit_url"`
	}
	if _, err := cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL("v3", "account", "3pid", medium, "requestToken"), body(secret), &resp); err != nil {
		return nil, threePIDError(err)
	}
	return &ThreePIDValidation{ClientSecret: secret, SID: resp.SID, SubmitURL: resp.SubmitURL}, nil
}

// SubmitPhoneCode confirms a phone number with the code texted to it.
func (s *Service) SubmitPhoneCode(ctx context.Context, v *ThreePIDValidation, code string) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	return submitPhoneCode(ctx, s.client.Client.Client, v, code)
}

func submitPhoneCode(ctx context.Context, hc *http.Client, v *ThreePIDValidation, code string) error {
	u, err := url.Parse(v.SubmitURL)
	if err != nil || v.SubmitURL == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ErrThreePIDUnsupported
	}
	payload, err := json.Marshal(map[string]string{"client_secret": v.ClientSecret, "sid": v.SID, "token": strings.TrimSpace(code)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		Success bool   `json:"success"`
		ErrCode string `json:"errcode"`
		Err     string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	switch {
	case resp.StatusCode == http.StatusOK && out.Success:
		return nil
	case resp.StatusCode == http.StatusOK, out.ErrCode == errCodeThreePIDAuthFailed:
		return ErrThreePIDCodeInvalid
	case out.Err != "":
		return fmt.Errorf("%s: %s", out.ErrCode, out.Err)
	default:
		return fmt.Errorf("submitting the code failed: %s", resp.Status)
	}
}

// AddThreePID binds a confirmed address to the account. Without auth, or
// when auth is not enough, it returns a *UIARequiredError; an address that
// is not confirmed yet returns ErrThreePIDNotValidated.
func (s *Service) AddThreePID(ctx context.Context, v *ThreePIDValidation, auth *UIAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	return addThreePID(ctx, s.client.Client, s.client.Account.UserID, v, auth)
}

func addThreePID(ctx context.Context, cli *mautrix.Client, userID id.UserID, v *ThreePIDValidation, auth *UIAuth) error {
	err := uiaRequest(ctx, cli, userID, cli.BuildClientURL("v3", "account", "3pid", "add"), auth, func(authData any) any {
		body := map[string]any{"client_secret": v.ClientSecret, "sid": v.SID}
		if authData != nil {
			body["auth"] = authData
		}
		return body
	}, nil)
	return threePIDError(err)
}

// DeleteThreePID removes an address from the account.
func (s *Service) DeleteThreePID(ctx context.Context, p ThreePID) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	return deleteThreePID(ctx, s.client.Client, p)
}

func deleteThreePID(ctx context.Context, cli *mautrix.Client, p ThreePID) error {
	body := map[string]string{"medium": string(p.Medium), "address": p.Address}
	_, err := cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL("v3", "account", "3pid", "delete"), body, nil)
	return err
}

// threePIDError maps the spec's third-party identifier errors.
func threePIDError(err error) error {
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.RespError == nil {
		return err
	}
	switch httpErr.RespError.ErrCode {
	case errCodeThreePIDInUse:
		return ErrThreePIDInUse
	case errCodeThreePIDDenied:
		return ErrThreePIDDenied
	case errCodeThreePIDNotSupported:
		return ErrThreePIDUnsupported
	case errCodeThreePIDAuthFailed:
		return ErrThreePIDNotValidated
	}
	return err
}
