// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAttachmentMarksInternetZone(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "report.pdf")
	if _, err := writeAttachment(dst, strings.NewReader("%PDF-1.7\n"), false); err != nil {
		t.Fatal(err)
	}
	zone, err := os.ReadFile(dst + ":Zone.Identifier")
	if err != nil {
		t.Skipf("volume without alternate data streams: %v", err)
	}
	if !strings.Contains(string(zone), "ZoneId=3") {
		t.Fatalf("Zone.Identifier = %q, want the Internet zone", zone)
	}
}
