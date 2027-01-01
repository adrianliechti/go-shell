//go:build darwin && shell_live

package livetest

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import "../shell_app_darwin.h"
#import <objc/runtime.h>

// Drive AppKit inside this test process. No system-wide events are posted.
static void postNotifications(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSNotificationCenter *workspace = NSWorkspace.sharedWorkspace.notificationCenter;
        [workspace postNotificationName:NSWorkspaceWillSleepNotification object:nil];
        [workspace postNotificationName:NSWorkspaceDidWakeNotification object:nil];
        [workspace postNotificationName:NSWorkspaceSessionDidResignActiveNotification object:nil];
        [workspace postNotificationName:NSWorkspaceSessionDidBecomeActiveNotification object:nil];
        [NSNotificationCenter.defaultCenter postNotificationName:NSSystemColorsDidChangeNotification object:nil];
        [NSNotificationCenter.defaultCenter postNotificationName:NSApplicationDidChangeScreenParametersNotification object:NSApp];
    });
}

static void closeInitialWindow(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        [ShellCurrentApp().windows.firstObject.window close];
    });
}

static void userClose(uintptr_t handle) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        [window performClose:nil];
    });
}

// Give the fixture its own registry with no tray. The test process keeps
// its tray, and the nonactivating window never takes focus from the user.
static bool reopenWithoutTray(uintptr_t handle) {
    __block bool handled = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        ShellWindow *owner = (ShellWindow *)window.delegate;
        ShellApp *app = [ShellApp new];
        app.windows = [NSMutableArray arrayWithObject:owner];
        BOOL floating = owner.floating;
        owner.floating = NO;
        window.alphaValue = 0;
        handled = ![app applicationShouldHandleReopen:NSApp hasVisibleWindows:NO];
        owner.floating = floating;
    });
    return handled;
}

static bool performSettings(uintptr_t handle) {
    __block bool handled = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        [window makeKeyAndOrderFront:nil];
        NSMenu *menu = NSApp.mainMenu.itemArray.firstObject.submenu;
        [menu update];
        NSInteger i = [menu indexOfItemWithTitle:@"Settings…"];
        if (i < 0 || i + 3 >= menu.numberOfItems ||
            [menu itemAtIndex:i + 1].enabled ||
            ![menu itemAtIndex:i + 2].isSeparatorItem ||
            [menu itemAtIndex:i + 3].action != @selector(hide:)) return;
        NSEvent *event = [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint
            modifierFlags:NSEventModifierFlagCommand timestamp:0 windowNumber:window.windowNumber
            context:nil characters:@"," charactersIgnoringModifiers:@"," isARepeat:NO keyCode:43];
        handled = [NSApp.mainMenu performKeyEquivalent:event];
    });
    return handled;
}

static bool performFileClose(uintptr_t handle) {
    __block bool found = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        for (NSMenuItem *item in NSApp.mainMenu.itemArray) {
            NSMenu *menu = item.submenu;
            if (![menu.title isEqual:@"File"]) continue;
            NSInteger i = [menu indexOfItemWithTitle:@"Close All"];
            if (i < 2 || i != menu.numberOfItems - 1 ||
                ![menu itemAtIndex:i - 2].isSeparatorItem ||
                ![[menu itemAtIndex:i - 1].title isEqual:@"Close Window"] ||
                [menu itemAtIndex:i].isAlternate) return;
            if (handle) {
                [(__bridge NSWindow *)(void *)handle makeKeyAndOrderFront:nil];
            }
            [menu performActionForItemAtIndex:handle ? i - 1 : i];
            found = true;
        }
    });
    return found;
}

// Items with a symbol of the application ask macOS 27 to show it.
static bool menuItemHasIcon(const char *menu, const char *title, bool asks) {
    __block bool found = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        for (NSMenuItem *item in NSApp.mainMenu.itemArray) {
            if ([item.submenu.title isEqual:@(menu)]) {
                NSMenuItem *command = [item.submenu itemWithTitle:@(title)];
                found = command.image != nil;
                if (found && [command respondsToSelector:NSSelectorFromString(@"preferredImageVisibility")]) {
                    found = [[command valueForKey:@"preferredImageVisibility"] integerValue] == (asks ? 1 : 0);
                }
            }
        }
    });
    return found;
}

static bool checkPanel(uintptr_t handle) {
    __block bool ok = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        ok = !window.opaque && !window.hasShadow && window.level == NSFloatingWindowLevel &&
             !window.canBecomeKeyWindow && window.excludedFromWindowsMenu &&
             !(window.styleMask & NSWindowStyleMaskTitled) && window.ignoresMouseEvents;
    });
    return ok;
}

static bool checkBackground(uintptr_t handle) {
    __block bool ok = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        WKWebView *view = (WKWebView *)window.contentView;
        NSColor *color = [window.backgroundColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
        ok = [view.underPageBackgroundColor isEqual:window.backgroundColor] &&
             lround(color.redComponent * 255) == 0x12 &&
             lround(color.greenComponent * 255) == 0x34 &&
             lround(color.blueComponent * 255) == 0x56;
    });
    return ok;
}

static bool checkFixedWindow(uintptr_t handle) {
    __block bool ok = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        ok = [window.title isEqualToString:@"Fixed title"] &&
             !(window.styleMask & NSWindowStyleMaskResizable) &&
             NSEqualSizes(window.minSize, NSMakeSize(300, 200)) &&
             NSEqualSizes(window.maxSize, NSMakeSize(600, 450));
    });
    return ok;
}

static bool zoomWindow(uintptr_t handle) {
    __block bool zoomed;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        [window zoom:nil];
        zoomed = window.zoomed;
    });
    return zoomed;
}

static void focusNotifications(uintptr_t handle) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
        [center postNotificationName:NSWindowDidBecomeKeyNotification object:window];
        [center postNotificationName:NSWindowDidResignKeyNotification object:window];
    });
}

static bool badgeOwnedBy(uintptr_t handle) {
    __block bool ok = false;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        NSView *view = NSApp.dockTile.contentView;
        if (ShellCurrentApp().badgeOwner.window != window) return;
        if (!window) {
            ok = view == nil;
            return;
        }
        for (NSView *badge in view.subviews) {
            if ([badge isKindOfClass:NSImageView.class] &&
                [badge.accessibilityLabel isEqualToString:@"Unread"] &&
                ((NSImageView *)badge).image != nil) {
                ok = true;
            }
        }
    });
    return ok;
}

static int trayAction(bool click) {
    __block int count;
    dispatch_sync(dispatch_get_main_queue(), ^{
        ShellApp *app = ShellCurrentApp();
        NSMenu *menu = app.trayMenu;
        count = (int)menu.numberOfItems;
        if (click) {
            if (app.trayPanel || app.trayView) {
                count = -1;
                return;
            }
            NSStatusBarButton *button = app.statusItem.button;
            [NSApp sendAction:button.action to:button.target from:button];
        } else if (count) {
            [menu performActionForItemAtIndex:0];
        }
    });
    return count;
}

@interface ShellApp (TrayTest)
- (void)handleTrayClick:(BOOL)context;
@end

static void rightClickTray(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        [ShellCurrentApp() handleTrayClick:YES];
    });
}

static bool trayPopoverVisible(void) {
    __block bool visible;
    dispatch_sync(dispatch_get_main_queue(), ^{
        visible = ShellCurrentApp().trayPanel.visible;
    });
    return visible;
}

// Stands in for the session that a drag begins.
@interface FakeSession : NSObject
@property BOOL animatesToStartingPositionsOnCancelOrFail;
@end
@implementation FakeSession
@end
static FakeSession *dragSession;
static NSArray<NSDraggingItem *> *dragItems;
static id<NSDraggingSource> dragSource;

// A real session would follow the user's pointer and drop the file under it.
static void interceptDrags(void) {
    for (NSString *begin in @[@"beginDraggingSessionWithItems:event:source:", @"beginDraggingSessionWithItems:gesture:source:"]) {
        Method method = class_getInstanceMethod(NSView.class, NSSelectorFromString(begin));
        if (!method) continue;
        method_setImplementation(method, imp_implementationWithBlock(^id(id view, id items, id event, id source) {
            dragItems = items;
            dragSource = source;
            dragSession = [FakeSession new];
            dragSession.animatesToStartingPositionsOnCancelOrFail = YES;
            return dragSession;
        }));
    }
    // WebKit of macOS 26 still begins its drags here.
    Method old = class_getInstanceMethod(NSView.class, NSSelectorFromString(@"dragImage:at:offset:event:pasteboard:source:slideBack:"));
    if (!old) return;
    method_setImplementation(old, imp_implementationWithBlock(^(id view, id image, NSPoint at, NSSize offset, id event, id pasteboard, id source, BOOL slideBack) {
        dragSession = [FakeSession new];
        dragSession.animatesToStartingPositionsOnCancelOrFail = slideBack;
    }));
}

static bool dragSlidesBack(void) {
    __block bool slides;
    dispatch_sync(dispatch_get_main_queue(), ^{
        slides = dragSession.animatesToStartingPositionsOnCancelOrFail;
    });
    return slides;
}

static void dragMouse(uintptr_t handle, bool down, int x) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSWindow *window = (__bridge NSWindow *)(void *)handle;
        NSEventType type = down ? NSEventTypeLeftMouseDown : NSEventTypeLeftMouseDragged;
        NSEvent *event = [NSEvent mouseEventWithType:type location:NSMakePoint(x, 50) modifierFlags:0
                                           timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:window.windowNumber
                                             context:nil eventNumber:1 clickCount:1 pressure:1];
        if (down) {
            [[NSPasteboard pasteboardWithName:NSPasteboardNameDrag] clearContents];
            [window.contentView mouseDown:event];
        } else {
            [window.contentView mouseDragged:event];
        }
    });
}

// No test presses the button of the real mouse.
static void holdButton(bool down) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        Method method = class_getClassMethod(NSEvent.class, @selector(pressedMouseButtons));
        method_setImplementation(method, imp_implementationWithBlock(^NSUInteger(id cls) { return down; }));
    });
}

// Does with promised files what Finder does when it gets them, and returns the
// names, or what went wrong.
static char *takeFiles(const char *folder) {
    NSMutableArray<NSString *> *names = [NSMutableArray array];
    __block NSArray<NSDraggingItem *> *items;
    __block id<NSDraggingSource> source;
    dispatch_sync(dispatch_get_main_queue(), ^{ items = dragItems; source = dragSource; dragItems = nil; dragSource = nil; });
    NSURL *to = [NSURL fileURLWithPath:@(folder)];
    for (NSDraggingItem *item in items) {
        NSFilePromiseProvider *file = item.item;
        __block NSString *name;
        dispatch_sync(dispatch_get_main_queue(), ^{ name = [file.delegate filePromiseProvider:file fileNameForType:file.fileType]; });
        dispatch_semaphore_t written = dispatch_semaphore_create(0);
        [[file.delegate operationQueueForFilePromiseProvider:file] addOperationWithBlock:^{
            [file.delegate filePromiseProvider:file writePromiseToURL:[to URLByAppendingPathComponent:name] completionHandler:^(NSError *error) {
                [names addObject:error ? error.localizedDescription : [NSString stringWithFormat:@"%@ %@", name, file.fileType]];
                dispatch_semaphore_signal(written);
            }];
        }];
        dispatch_semaphore_wait(written, DISPATCH_TIME_FOREVER);
    }
    dispatch_sync(dispatch_get_main_queue(), ^{
        [source draggingSession:(NSDraggingSession *)dragSession endedAtPoint:NSZeroPoint
                      operation:items.count ? NSDragOperationCopy : NSDragOperationNone];
    });
    return strdup([names componentsJoinedByString:@"\n"].UTF8String);
}

static bool dragBegan(void) {
    __block bool began;
    dispatch_sync(dispatch_get_main_queue(), ^{ began = dragItems.count > 0; });
    return began;
}

// Escape, or a drop where nothing takes the files.
static void cancelDrag(void) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        [dragSource draggingSession:(NSDraggingSession *)dragSession endedAtPoint:NSZeroPoint operation:NSDragOperationNone];
        dragItems = nil;
        dragSource = nil;
    });
}

static char *dragged(bool file) {
    __block char *value;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSPasteboard *pasteboard = [NSPasteboard pasteboardWithName:NSPasteboardNameDrag];
        NSString *text = [pasteboard stringForType:file ? NSPasteboardTypeFileURL : NSPasteboardTypeString];
        value = strdup(text.UTF8String ?: "");
    });
    return value;
}
*/
import "C"

import "unsafe"

func interceptDrags() { C.interceptDrags() }

func dragSlidesBack() bool { return bool(C.dragSlidesBack()) }

func holdButton(down bool) { C.holdButton(C.bool(down)) }

func dragBegan() bool { return bool(C.dragBegan()) }

func cancelDrag() { C.cancelDrag() }

func takeFiles(folder string) string {
	to := C.CString(folder)
	defer C.free(unsafe.Pointer(to))
	value := C.takeFiles(to)
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

func dragMouse(handle uintptr, down bool, x int) {
	C.dragMouse(C.uintptr_t(handle), C.bool(down), C.int(x))
}

func dragged(file bool) string {
	value := C.dragged(C.bool(file))
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

func postNotifications() { C.postNotifications() }

func userClose(handle uintptr)              { C.userClose(C.uintptr_t(handle)) }
func reopenWithoutTray(handle uintptr) bool { return bool(C.reopenWithoutTray(C.uintptr_t(handle))) }
func performFileClose(handle uintptr) bool  { return bool(C.performFileClose(C.uintptr_t(handle))) }
func performSettings(handle uintptr) bool   { return bool(C.performSettings(C.uintptr_t(handle))) }

func menuItemHasIcon(menu, title string, asks bool) bool {
	m, t := C.CString(menu), C.CString(title)
	defer C.free(unsafe.Pointer(m))
	defer C.free(unsafe.Pointer(t))
	return bool(C.menuItemHasIcon(m, t, C.bool(asks)))
}

func checkPanel(handle uintptr) bool { return bool(C.checkPanel(C.uintptr_t(handle))) }

func checkBackground(handle uintptr) bool { return bool(C.checkBackground(C.uintptr_t(handle))) }

func trayAction(click bool) int { return int(C.trayAction(C.bool(click))) }

func rightClickTray() { C.rightClickTray() }

func trayPopoverVisible() bool { return bool(C.trayPopoverVisible()) }

func focusNotifications(handle uintptr) { C.focusNotifications(C.uintptr_t(handle)) }

func badgeOwnedBy(handle uintptr) bool { return bool(C.badgeOwnedBy(C.uintptr_t(handle))) }

func closeInitialWindow() { C.closeInitialWindow() }

func checkFixedWindow(handle uintptr) bool { return bool(C.checkFixedWindow(C.uintptr_t(handle))) }

func zoomWindow(handle uintptr) bool { return bool(C.zoomWindow(C.uintptr_t(handle))) }
