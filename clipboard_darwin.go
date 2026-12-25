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
    return name && *name ? [NSPasteboard pasteboardWithName:@(name)] : NSPasteboard.generalPasteboard;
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

extern void shellSnapshotEntry(uintptr_t ctx, uint32_t index, char *type, void *bytes, int length);

static uint32_t pasteboardSequence(void) {
    @autoreleasepool { return (uint32_t)NSPasteboard.generalPasteboard.changeCount; }
}

static bool snapshotPasteboard(const char *name, uintptr_t ctx, size_t remaining, uint32_t *sequence) {
    @autoreleasepool {
        NSPasteboard *board = pasteboard(name);
        NSInteger change = board.changeCount;
        uint32_t index = 0;
        for (NSPasteboardItem *item in board.pasteboardItems) {
            for (NSPasteboardType type in item.types) {
                NSData *value = [item dataForType:type];
                int length = -1;
                if (value && value.length <= remaining) {
                    remaining -= value.length;
                    length = (int)value.length;
                }
                shellSnapshotEntry(ctx, index, (char *)type.UTF8String, (void *)value.bytes, length);
            }
            index++;
        }
        *sequence = (uint32_t)change;
        return change == board.changeCount;
    }
}

typedef struct {
    uint32_t index;
    char *type;
    void *bytes;
    size_t length;
} ShellPasteboardEntry;

static bool restorePasteboard(const char *name, const ShellPasteboardEntry *entries, size_t count) {
    @autoreleasepool {
        // Build all items before clearing the current contents.
        NSMutableArray *items = [NSMutableArray array];
        for (size_t i = 0; i < count; i++) {
            ShellPasteboardEntry e = entries[i];
            if (!i || entries[i-1].index != e.index) {
                [items addObject:[NSPasteboardItem new]];
            }
            NSPasteboardItem *item = items.lastObject;
            NSData *value = [NSData dataWithBytes:e.bytes length:e.length];
            if (![item setData:value forType:@(e.type)]) return false;
        }
        NSPasteboard *board = pasteboard(name);
        [board clearContents];
        return count == 0 || [board writeObjects:items];
    }
}

static void releasePasteboard(const char *name) {
    @autoreleasepool { [pasteboard(name) releaseGlobally]; }
}
*/
import "C"

import (
	"errors"
	"runtime/cgo"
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

func clipboardSequence() uint32 { return uint32(C.pasteboardSequence()) }

func snapshotClipboard() (*ClipboardSnapshot, error) {
	return snapshotPasteboard("", maxSnapshotBytes)
}

func snapshotPasteboard(name string, limit int) (*ClipboardSnapshot, error) {
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	s := new(ClipboardSnapshot)
	ctx := cgo.NewHandle(s)
	defer ctx.Delete()
	var sequence C.uint32_t
	if !C.snapshotPasteboard(n, C.uintptr_t(ctx), C.size_t(limit), &sequence) {
		return nil, errors.New("shell: pasteboard changed while taking a snapshot")
	}
	s.sequence = uint32(sequence)
	return s, nil
}

//export shellSnapshotEntry
func shellSnapshotEntry(ctx C.uintptr_t, index C.uint32_t, name *C.char, data unsafe.Pointer, length C.int) {
	s := cgo.Handle(ctx).Value().(*ClipboardSnapshot)
	if length < 0 {
		s.skipped = append(s.skipped, C.GoString(name))
		return
	}
	s.entries = append(s.entries, snapshotEntry{
		format: uint32(index), name: C.GoString(name), data: C.GoBytes(data, length),
	})
}

func restoreClipboard(s *ClipboardSnapshot) error {
	return restorePasteboard("", s)
}

func restorePasteboard(name string, s *ClipboardSnapshot) error {
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	entries := make([]C.ShellPasteboardEntry, len(s.entries))
	for i, e := range s.entries {
		entries[i] = C.ShellPasteboardEntry{
			index: C.uint32_t(e.format), _type: C.CString(e.name),
			bytes: C.CBytes(e.data), length: C.size_t(len(e.data)),
		}
		defer C.free(unsafe.Pointer(entries[i]._type))
		defer C.free(entries[i].bytes)
	}
	if !C.restorePasteboard(n, unsafe.SliceData(entries), C.size_t(len(entries))) {
		return errors.New("shell: cannot restore pasteboard items")
	}
	return nil
}

func releaseNamedPasteboard(name string) {
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	C.releasePasteboard(n)
}
