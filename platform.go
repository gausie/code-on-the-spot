package main

import (
	"os/exec"
	"runtime"
)

// onMac tells the Mac, where spot has the Keychain, iTerm2, the clipboard
// and cua-driver, from an always-on box elsewhere (README, From a phone).
const onMac = runtime.GOOS == "darwin"

// thisMachine names where spot runs, in messages.
func thisMachine() string {
	if onMac {
		return "the Mac"
	}
	return "this machine"
}

// tarNoMetadata keeps extended attributes and AppleDouble files out of an
// archive. GNU tar off the Mac has no --no-mac-metadata.
func tarNoMetadata() []string {
	if onMac {
		return []string{"--no-xattrs", "--no-mac-metadata"}
	}
	return []string{"--no-xattrs"}
}

// openBrowser opens url on the Mac. Off the Mac spot usually runs on a
// headless box, where the message with the URL has to do.
func openBrowser(url string) {
	if onMac {
		_ = exec.Command("open", url).Run()
	}
}
