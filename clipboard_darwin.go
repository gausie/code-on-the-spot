package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

static long spot_pb_change_count(void) {
	@autoreleasepool {
		return [[NSPasteboard generalPasteboard] changeCount];
	}
}

// spot_pb_png returns the clipboard's image as PNG (malloc'd), or NULL.
static void *spot_pb_png(long *len) {
	@autoreleasepool {
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		// A file copied in Finder carries its icon as an image.
		if ([pb availableTypeFromArray:@[NSPasteboardTypeFileURL]] != nil) return NULL;
		NSData *d = [pb dataForType:NSPasteboardTypePNG];
		if (d == nil) {
			NSData *tiff = [pb dataForType:NSPasteboardTypeTIFF];
			if (tiff == nil) return NULL;
			NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:tiff];
			d = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
			if (d == nil) return NULL;
		}
		*len = (long)d.length;
		void *p = malloc(d.length);
		memcpy(p, d.bytes, d.length);
		return p;
	}
}
*/
import "C"

const clipboardSupported = true

// pasteboardChangeCount changes whenever anything is copied on the Mac.
func pasteboardChangeCount() int64 { return int64(C.spot_pb_change_count()) }

// pasteboardPNG returns the Mac clipboard's image as PNG, or nil.
func pasteboardPNG() []byte {
	var n C.long
	p := C.spot_pb_png(&n)
	if p == nil {
		return nil
	}
	defer C.free(p)
	return C.GoBytes(p, C.int(n))
}
