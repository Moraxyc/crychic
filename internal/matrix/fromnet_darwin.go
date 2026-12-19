// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// markFromInternet quarantines a saved attachment, as browsers do, so
// Gatekeeper checks what it holds before it runs.
func markFromInternet(path string) {
	value := fmt.Sprintf("0081;%08x;Crychic;", time.Now().Unix())
	_ = unix.Setxattr(path, "com.apple.quarantine", []byte(value), 0)
}
