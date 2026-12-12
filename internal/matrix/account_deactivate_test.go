// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"testing"
)

func TestDeactivateAccountUIA(t *testing.T) {
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()

	var uia *UIARequiredError
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, nil); !errors.As(err, &uia) || !uia.PasswordFlow {
		t.Fatalf("first attempt = %v", err)
	}
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, &UIAuth{Session: "S", Password: "wrong"}); !errors.As(err, &uia) || !uia.Rejected {
		t.Fatalf("wrong password = %v", err)
	}
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, &UIAuth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("authenticated attempt = %v", err)
	}
	for i, body := range bodies {
		if body["erase"] != true {
			t.Fatalf("request %d = %v, want erase", i, body)
		}
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatal("the first attempt should carry no auth")
	}
}

func TestDeactivateAccountKeepsData(t *testing.T) {
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	_ = deactivateAccount(context.Background(), cli, "@alice:example.org", false, nil)
	if erase, ok := bodies[0]["erase"]; !ok || erase != false {
		t.Fatalf("body = %v, want erase sent as false", bodies[0])
	}
}
