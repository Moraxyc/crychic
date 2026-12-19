// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWriteAttachmentQuarantines(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "report.pdf")
	if _, err := writeAttachment(dst, strings.NewReader("%PDF-1.7\n"), true); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	n, err := unix.Getxattr(dst, "com.apple.quarantine", buf)
	if err != nil {
		t.Fatalf("no quarantine attribute: %v", err)
	}
	if !strings.HasSuffix(string(buf[:n]), ";Crychic;") {
		t.Fatalf("quarantine = %q", buf[:n])
	}
}
