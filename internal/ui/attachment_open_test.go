// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeToOpen(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	tests := []struct {
		name string
		data []byte
		want bool
	}{
		{"report.pdf", []byte("%PDF-1.7\n"), true},
		{"photo.png", png, true},
		{"notes.txt", []byte("hello"), true},
		{"setup.exe", []byte("MZ\x90\x00"), false},
		{"app.desktop", []byte("[Desktop Entry]\nExec=sh\n"), false},
		{"page.html", []byte("<p>hi</p>"), false},
		{"photo.png", []byte("\x7fELF\x02\x01"), false},
		{"photo.png", []byte("#!/bin/sh\nrm -rf ~\n"), false},
		{"photo.png", []byte("<!DOCTYPE html><script>alert(1)</script>"), false},
		{"photo.png", []byte("<?xml version=\"1.0\"?><svg onload=\"x()\"/>"), false},
		{"README", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"), false},
		{"Setup.EXE", []byte("data"), false},
		{"PHOTO.JPG", []byte("\xff\xd8\xff\xe0"), true},
		{"guide.chm", []byte("ITSF\x03\x00\x00\x00"), false},
		{"console.msc", []byte("<?xml version=\"1.0\"?><MMC_ConsoleFile/>"), false},
		{"disk.iso", make([]byte, 512), false},
		{"addin.xll", []byte("data"), false},
		{"budget.xlsm", []byte("PK\x03\x04"), false},
		{"notes", []byte("hello"), false},
		{"notes.txt:evil", []byte("hello"), false},
	}
	dir := t.TempDir()
	for i, tc := range tests {
		sub := filepath.Join(dir, string(rune('a'+i)))
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(sub, tc.name)
		if err := os.WriteFile(path, tc.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := safeToOpen(path); got != tc.want {
			t.Errorf("safeToOpen(%q, %q) = %v, want %v", tc.name, tc.data, got, tc.want)
		}
	}
	if safeToOpen(filepath.Join(dir, "missing.pdf")) {
		t.Error("a missing file is safe to open")
	}
}
