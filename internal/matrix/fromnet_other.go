// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows && !darwin

package matrix

// markFromInternet has nothing to mark where the system keeps no record of
// where a file came from.
func markFromInternet(string) {}
