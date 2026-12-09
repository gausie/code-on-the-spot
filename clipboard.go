package main

import (
	"bytes"
	"context"
	"time"
)

// vmDisplay is the headless X server on the VM, whose clipboard every
// harness reads pasted images from. Codex reads it through arboard, which
// speaks X11 itself, so an xclip stand-in would not do; agy runs xclip.
const vmDisplay = ":99"

// maxClipboardImage keeps a huge image from stalling the attach.
const maxClipboardImage = 64 << 20

// syncClipboard mirrors images on the Mac's clipboard to the VM's X
// clipboard while a terminal is attached, so Ctrl-V pastes a screenshot
// into a harness on the VM. Anything else on the clipboard empties the VM's,
// so Ctrl-V never pastes an image the Mac no longer holds. Text is not
// copied: the terminal pastes text itself.
func (a *App) syncClipboard(ctx context.Context, ctl string) {
	if !clipboardSupported {
		return
	}
	last := int64(-1)
	for {
		if n := pasteboardChangeCount(); n != last {
			last = n
			png := pasteboardPNG()
			if len(png) > maxClipboardImage {
				png = nil
			}
			args := "-selection clipboard -t image/png"
			if png == nil {
				args = "-selection clipboard"
			}
			// xclip forks to serve the selection until something else takes it.
			cmd := a.ssh([]string{"-o", "ControlPath=" + ctl},
				"DISPLAY="+vmDisplay+" xclip "+args+" -i >/dev/null 2>&1")
			cmd.Stdin = bytes.NewReader(png)
			_ = cmd.Run()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
