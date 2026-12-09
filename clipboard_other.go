//go:build !darwin

package main

const clipboardSupported = false

func pasteboardChangeCount() int64 { return 0 }

func pasteboardPNG() []byte { return nil }
