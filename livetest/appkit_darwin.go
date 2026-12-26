//go:build darwin && shell_live

package livetest

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import "../shell_app_darwin.h"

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
*/
import "C"

func postNotifications() { C.postNotifications() }

func userClose(handle uintptr) { C.userClose(C.uintptr_t(handle)) }

func checkPanel(handle uintptr) bool { return bool(C.checkPanel(C.uintptr_t(handle))) }

func checkBackground(handle uintptr) bool { return bool(C.checkBackground(C.uintptr_t(handle))) }

func trayAction(click bool) int { return int(C.trayAction(C.bool(click))) }

func focusNotifications(handle uintptr) { C.focusNotifications(C.uintptr_t(handle)) }

func badgeOwnedBy(handle uintptr) bool { return bool(C.badgeOwnedBy(C.uintptr_t(handle))) }

func closeInitialWindow() { C.closeInitialWindow() }

func checkFixedWindow(handle uintptr) bool { return bool(C.checkFixedWindow(C.uintptr_t(handle))) }

func zoomWindow(handle uintptr) bool { return bool(C.zoomWindow(C.uintptr_t(handle))) }
