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
	"slices"
	"testing"

	"maunium.net/go/mautrix"
)

type recorded struct {
	path string
	body map[string]any
}

func threePIDServer(t *testing.T, handle func(w http.ResponseWriter, r recorded)) (*mautrix.Client, *[]recorded) {
	t.Helper()
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rec := recorded{path: r.URL.Path}
		_ = json.Unmarshal(raw, &rec.body)
		reqs = append(reqs, rec)
		w.Header().Set("Content-Type", "application/json")
		handle(w, rec)
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli, &reqs
}

func TestThreePIDsList(t *testing.T) {
	cli, _ := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
		_, _ = w.Write([]byte(`{"threepids":[{"medium":"email","address":"a@example.org","added_at":1,"validated_at":1},{"medium":"msisdn","address":"447700900000"},{"medium":"carrier-pigeon","address":"x"}]}`))
	})
	got, err := threePIDs(context.Background(), cli)
	want := []ThreePID{{ThreePIDEmail, "a@example.org"}, {ThreePIDPhone, "447700900000"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("threePIDs = %v, %v; want %v", got, err, want)
	}
}

func TestRequestEmailValidation(t *testing.T) {
	cli, reqs := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
		_, _ = w.Write([]byte(`{"sid":"S1"}`))
	})
	v, err := requestEmailValidation(context.Background(), cli, " a@example.org ")
	if err != nil || v.SID != "S1" || v.ClientSecret == "" {
		t.Fatalf("validation = %+v, %v", v, err)
	}
	req := (*reqs)[0]
	if req.path != "/_matrix/client/v3/account/3pid/email/requestToken" || req.body["email"] != "a@example.org" || req.body["client_secret"] != v.ClientSecret {
		t.Fatalf("request = %+v", req)
	}
}

func TestRequestPhoneValidation(t *testing.T) {
	cli, reqs := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
		_, _ = w.Write([]byte(`{"sid":"S2","submit_url":"https://id.example.org/submit"}`))
	})
	if _, err := requestPhoneValidation(context.Background(), cli, "07700 900000"); !errors.Is(err, ErrThreePIDPhoneFormat) {
		t.Fatalf("national number = %v, want ErrThreePIDPhoneFormat", err)
	}
	if len(*reqs) != 0 {
		t.Fatal("a national number should not reach the server")
	}
	v, err := requestPhoneValidation(context.Background(), cli, "+44 7700 900000")
	if err != nil || v.SID != "S2" || v.SubmitURL != "https://id.example.org/submit" {
		t.Fatalf("validation = %+v, %v", v, err)
	}
	req := (*reqs)[0]
	if req.path != "/_matrix/client/v3/account/3pid/msisdn/requestToken" || req.body["phone_number"] != "+44 7700 900000" || req.body["country"] != "ZZ" {
		t.Fatalf("request = %+v", req)
	}
}

func TestRequestValidationErrors(t *testing.T) {
	for code, want := range map[string]error{
		"M_THREEPID_IN_USE":               ErrThreePIDInUse,
		"M_THREEPID_DENIED":               ErrThreePIDDenied,
		"M_THREEPID_MEDIUM_NOT_SUPPORTED": ErrThreePIDUnsupported,
	} {
		cli, _ := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errcode":"` + code + `","error":"no"}`))
		})
		if _, err := requestEmailValidation(context.Background(), cli, "a@example.org"); !errors.Is(err, want) {
			t.Fatalf("%s = %v, want %v", code, err, want)
		}
	}
}

func TestSubmitPhoneCode(t *testing.T) {
	var gotAuth string
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if gotBody["token"] == "123456" {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false}`))
	}))
	t.Cleanup(srv.Close)
	v := &ThreePIDValidation{ClientSecret: "C", SID: "S", SubmitURL: srv.URL}

	if err := submitPhoneCode(context.Background(), srv.Client(), v, "000000"); !errors.Is(err, ErrThreePIDCodeInvalid) {
		t.Fatalf("wrong code = %v", err)
	}
	if err := submitPhoneCode(context.Background(), srv.Client(), v, " 123456 "); err != nil {
		t.Fatalf("right code = %v", err)
	}
	if gotAuth != "" {
		t.Fatal("the code page may be on another server and must not get the access token")
	}
	if gotBody["client_secret"] != "C" || gotBody["sid"] != "S" {
		t.Fatalf("body = %v", gotBody)
	}
	if err := submitPhoneCode(context.Background(), srv.Client(), &ThreePIDValidation{}, "1"); !errors.Is(err, ErrThreePIDUnsupported) {
		t.Fatalf("no submit URL = %v", err)
	}
}

func TestAddThreePIDUIA(t *testing.T) {
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()
	v := &ThreePIDValidation{ClientSecret: "C", SID: "S1"}

	var uia *UIARequiredError
	if err := addThreePID(ctx, cli, "@alice:example.org", v, nil); !errors.As(err, &uia) || !uia.PasswordFlow {
		t.Fatalf("first attempt = %v", err)
	}
	if err := addThreePID(ctx, cli, "@alice:example.org", v, &UIAuth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("authenticated attempt = %v", err)
	}
	last := bodies[len(bodies)-1]
	if last["client_secret"] != "C" || last["sid"] != "S1" {
		t.Fatalf("body = %v", last)
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatal("the first attempt should carry no auth")
	}
}

func TestAddThreePIDNotValidated(t *testing.T) {
	cli, _ := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errcode":"M_THREEPID_AUTH_FAILED","error":"No validated 3pid session found"}`))
	})
	err := addThreePID(context.Background(), cli, "@alice:example.org", &ThreePIDValidation{ClientSecret: "C", SID: "S"}, &UIAuth{Session: "S", Password: "right"})
	if !errors.Is(err, ErrThreePIDNotValidated) {
		t.Fatalf("err = %v", err)
	}
}

func TestDeleteThreePID(t *testing.T) {
	cli, reqs := threePIDServer(t, func(w http.ResponseWriter, _ recorded) {
		_, _ = w.Write([]byte(`{"id_server_unbind_result":"no-support"}`))
	})
	if err := deleteThreePID(context.Background(), cli, ThreePID{ThreePIDPhone, "447700900000"}); err != nil {
		t.Fatal(err)
	}
	req := (*reqs)[0]
	if req.path != "/_matrix/client/v3/account/3pid/delete" || req.body["medium"] != "msisdn" || req.body["address"] != "447700900000" {
		t.Fatalf("request = %+v", req)
	}
}
