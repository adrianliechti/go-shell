package shell

/*
#cgo LDFLAGS: -framework Carbon
#import <Carbon/Carbon.h>

extern void shellHotkeyEvent(uint32_t id, bool pressed);

static OSStatus hotkeyEvent(EventHandlerCallRef next, EventRef event, void *context) {
    EventHotKeyID key;
    if (GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL,
                          sizeof(key), NULL, &key) != noErr || key.signature != 'gosh') {
        return eventNotHandledErr;
    }
    shellHotkeyEvent(key.id, GetEventKind(event) == kEventHotKeyPressed);
    return noErr;
}

static OSStatus installHotkeys(EventHandlerRef *handler) {
    EventTypeSpec events[] = {
        {kEventClassKeyboard, kEventHotKeyPressed},
        {kEventClassKeyboard, kEventHotKeyReleased}
    };
    return InstallApplicationEventHandler(hotkeyEvent, 2, events, NULL, handler);
}

static OSStatus addHotkey(uint32_t id, uint32_t code, uint32_t modifiers, EventHotKeyRef *key) {
    EventHotKeyID hotkey = {'gosh', id};
    return RegisterEventHotKey(code, modifiers, hotkey, GetApplicationEventTarget(), kEventHotKeyExclusive, key);
}

// Resolve letters against the user's layout (e.g. Y and Z on Swiss keyboards).
static int layoutKey(UniChar wanted) {
    TISInputSourceRef source = TISCopyCurrentASCIICapableKeyboardLayoutInputSource();
    if (!source) return -1;
    CFDataRef data = TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData);
    int found = -1;
    if (data) {
        const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
        for (UInt16 code = 0; code < 0x40; code++) {
            UInt32 state = 0;
            UniChar chars[4];
            UniCharCount length;
            OSStatus status = UCKeyTranslate(layout, code, kUCKeyActionDisplay, 0, LMGetKbdType(),
                                              kUCKeyTranslateNoDeadKeysMask, &state, 4, &length, chars);
            if (status == noErr && length == 1 && chars[0] == wanted) {
                found = code;
                break;
            }
        }
    }
    CFRelease(source);
    return found;
}
*/
import "C"

import (
	"fmt"
	"strings"
)

var macKeys = map[string]uint32{
	"Space": C.kVK_Space, "Enter": C.kVK_Return, "Tab": C.kVK_Tab, "Escape": C.kVK_Escape,
	"Backspace": C.kVK_Delete, "Delete": C.kVK_ForwardDelete, "Insert": C.kVK_Help,
	"Home": C.kVK_Home, "End": C.kVK_End, "PageUp": C.kVK_PageUp, "PageDown": C.kVK_PageDown,
	"Left": C.kVK_LeftArrow, "Up": C.kVK_UpArrow, "Right": C.kVK_RightArrow, "Down": C.kVK_DownArrow,
	"F1": C.kVK_F1, "F2": C.kVK_F2, "F3": C.kVK_F3, "F4": C.kVK_F4, "F5": C.kVK_F5,
	"F6": C.kVK_F6, "F7": C.kVK_F7, "F8": C.kVK_F8, "F9": C.kVK_F9, "F10": C.kVK_F10,
	"F11": C.kVK_F11, "F12": C.kVK_F12, "F13": C.kVK_F13, "F14": C.kVK_F14, "F15": C.kVK_F15,
	"F16": C.kVK_F16, "F17": C.kVK_F17, "F18": C.kVK_F18, "F19": C.kVK_F19, "F20": C.kVK_F20,
	"0": C.kVK_ANSI_0, "1": C.kVK_ANSI_1, "2": C.kVK_ANSI_2, "3": C.kVK_ANSI_3, "4": C.kVK_ANSI_4,
	"5": C.kVK_ANSI_5, "6": C.kVK_ANSI_6, "7": C.kVK_ANSI_7, "8": C.kVK_ANSI_8, "9": C.kVK_ANSI_9,
}

func (a accelerator) macKey() (C.uint32_t, error) {
	if len(a.key) == 1 {
		if code := C.layoutKey(C.UniChar(strings.ToLower(a.key)[0])); code >= 0 {
			return C.uint32_t(code), nil
		}
	}
	if code, ok := macKeys[a.key]; ok {
		return C.uint32_t(code), nil
	}
	return 0, fmt.Errorf("shell: the key %q has no macOS key code on this layout", a.key)
}

func (a accelerator) modifiers() C.uint32_t {
	var mods C.uint32_t
	if a.ctrl {
		mods |= C.controlKey
	}
	if a.alt {
		mods |= C.optionKey
	}
	if a.shift {
		mods |= C.shiftKey
	}
	if a.win {
		mods |= C.cmdKey
	}
	return mods
}

type macHotkey struct {
	ref  C.EventHotKeyRef
	fn   func()
	down bool
}

type macHotkeys struct {
	handler C.EventHandlerRef
	keys    map[int]*macHotkey
	next    int
	events  callbacks
}

func registerHotkey(acc accelerator, shortcut string, fn func()) (int, error) {
	var id int
	err := runOnMain(func() error {
		code, err := acc.macKey()
		if err != nil {
			return err
		}
		h := &darwinApp.hotkeys
		if h.handler == nil {
			var handler C.EventHandlerRef
			if status := C.installHotkeys(&handler); status != 0 {
				return fmt.Errorf("shell: install hotkey handler: OSStatus %d", status)
			}
			h.handler = handler
			h.keys = make(map[int]*macHotkey)
		}
		h.next++
		id = h.next
		var ref C.EventHotKeyRef
		if status := C.addHotkey(C.uint32_t(id), code, acc.modifiers(), &ref); status != 0 {
			return fmt.Errorf("shell: cannot register %q: OSStatus %d", shortcut, status)
		}
		h.keys[id] = &macHotkey{ref: ref, fn: fn}
		return nil
	})
	return id, err
}

func unregisterHotkey(id int) error {
	return runOnMain(func() error {
		h := &darwinApp.hotkeys
		if key := h.keys[id]; key != nil {
			delete(h.keys, id)
			if status := C.UnregisterEventHotKey(key.ref); status != 0 {
				return fmt.Errorf("shell: unregister hotkey: OSStatus %d", status)
			}
		}
		return nil
	})
}

//export shellHotkeyEvent
func shellHotkeyEvent(id C.uint32_t, pressed C.bool) {
	h := &darwinApp.hotkeys
	if key := h.keys[int(id)]; key != nil {
		if bool(pressed) && !key.down {
			h.events.post(key.fn)
		}
		key.down = bool(pressed)
	}
}

func (h *macHotkeys) close() {
	for _, key := range h.keys {
		C.UnregisterEventHotKey(key.ref)
	}
	if h.handler != nil {
		C.RemoveEventHandler(h.handler)
	}
}
