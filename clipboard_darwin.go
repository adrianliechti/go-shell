package shell

/*
#import <Cocoa/Cocoa.h>

// The order matches clipboardData. A named pasteboard lets tests run without
// ever touching the user's general pasteboard.
typedef struct { void *bytes; size_t length; } ShellClipboardBytes;

static NSArray<NSPasteboardType> *clipboardTypes(void) {
    return @[NSPasteboardTypeHTML, NSPasteboardTypeRTF, NSPasteboardTypePNG,
             NSPasteboardTypeString, @"com.github.adrianliechti.go-shell.clipboard"];
}

static NSPasteboard *pasteboard(const char *name) {
    return name ? [NSPasteboard pasteboardWithName:@(name)] : NSPasteboard.generalPasteboard;
}

static bool writeItem(const char *name, ShellClipboardBytes *data) {
    @autoreleasepool {
        NSPasteboardItem *item = [[NSPasteboardItem alloc] init];
        NSUInteger i = 0;
        for (NSPasteboardType type in clipboardTypes()) {
            ShellClipboardBytes b = data[i++];
            if (!b.bytes) continue;
            NSData *value = [NSData dataWithBytes:b.bytes length:b.length];
            if (![item setData:value forType:type]) return false;
        }
        NSPasteboard *board = pasteboard(name);
        [board clearContents];
        return [board writeObjects:@[item]];
    }
}

static bool readItem(const char *name, ShellClipboardBytes *data) {
    @autoreleasepool {
        NSPasteboard *board = pasteboard(name);
        NSInteger change = board.changeCount;
        NSPasteboardItem *item = board.pasteboardItems.firstObject;
        NSUInteger i = 0;
        for (NSPasteboardType type in clipboardTypes()) {
            ShellClipboardBytes *b = &data[i++];
            NSData *value = [item dataForType:type];
            if (!value) continue;
            if (value.length > INT_MAX) return false;
            b->length = value.length;
            b->bytes = malloc(MAX(1, b->length));
            if (!b->bytes) return false;
            if (b->length) memcpy(b->bytes, value.bytes, b->length);
        }
        return board.changeCount == change;
    }
}

static void releasePasteboard(const char *name) {
    @autoreleasepool { [pasteboard(name) releaseGlobally]; }
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func writeClipboard(data clipboardData) error { return writePasteboard(nil, data) }
func readClipboard() (clipboardData, error)   { return readPasteboard(nil) }

func writePasteboard(name *C.char, data clipboardData) error {
	var fields [clipCount]C.ShellClipboardBytes
	for i, b := range data {
		if b != nil {
			fields[i].bytes = C.CBytes(b)
			fields[i].length = C.size_t(len(b))
			defer C.free(fields[i].bytes)
		}
	}
	if !C.writeItem(name, &fields[0]) {
		return errors.New("shell: cannot write pasteboard")
	}
	return nil
}

func readPasteboard(name *C.char) (clipboardData, error) {
	var data clipboardData
	var fields [clipCount]C.ShellClipboardBytes
	ok := C.readItem(name, &fields[0])
	for i, f := range fields {
		if f.bytes != nil {
			if ok {
				data[i] = C.GoBytes(f.bytes, C.int(f.length))
			}
			C.free(f.bytes)
		}
	}
	if !ok {
		return clipboardData{}, errors.New("shell: cannot read pasteboard")
	}
	return data, nil
}

func roundTripPasteboard(name string, data clipboardData) (clipboardData, error) {
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	defer C.releasePasteboard(n)
	if err := writePasteboard(n, data); err != nil {
		return clipboardData{}, err
	}
	return readPasteboard(n)
}
