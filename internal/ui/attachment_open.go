// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// viewableExtensions name the files that opening hands to an app that only
// shows them: pictures, sound, video, PDFs, plain text and Office documents
// that cannot hold macros. Any other file a sender chose stays in Downloads
// to show in the folder, since the types a system handler runs, installs,
// mounts or renders with scripts keep growing (.chm, .msc, .iso, .xll, ...)
// and a list of them is never complete.
var viewableExtensions = map[string]bool{
	// Pictures
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true,
	".heic": true, ".heif": true, ".bmp": true, ".tif": true, ".tiff": true, ".jxl": true,
	// Sound
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".oga": true, ".opus": true,
	".flac": true, ".wav": true,
	// Video
	".mp4": true, ".m4v": true, ".mov": true, ".webm": true, ".mkv": true, ".avi": true,
	// Documents
	".pdf": true, ".txt": true, ".md": true, ".csv": true, ".log": true, ".json": true,
	".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true,
}

// runnableMagic starts executables and launchers whatever their name says.
var runnableMagic = [][]byte{
	[]byte("\x7fELF"),
	[]byte("MZ"),
	[]byte("#!"),
	[]byte("[Desktop Entry]"),
	{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf},
	{0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe},
	{0xca, 0xfe, 0xba, 0xbe},
}

// safeToOpen reports whether handing the file at path to the system's
// default app only shows it. Both the name and the content decide, since
// the sender chose both.
func safeToOpen(path string) bool {
	if !viewableExtensions[strings.ToLower(filepath.Ext(path))] {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	for _, magic := range runnableMagic {
		if bytes.HasPrefix(head, magic) {
			return false
		}
	}
	sniffed := http.DetectContentType(head)
	if strings.HasPrefix(sniffed, "text/html") || strings.HasPrefix(sniffed, "text/xml") {
		return false
	}
	return !bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}
