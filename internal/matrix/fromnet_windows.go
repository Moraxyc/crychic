// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "os"

// markFromInternet gives a saved attachment the Mark of the Web, a
// Zone.Identifier stream naming the Internet zone, so SmartScreen, Office's
// Protected View and macro blocking treat it as the download it is. A
// volume without alternate data streams, such as FAT, keeps the file
// unmarked.
func markFromInternet(path string) {
	_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}
