//go:build darwin && shell_live

package livetest

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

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
*/
import "C"

func postNotifications() { C.postNotifications() }

func userClose(handle uintptr) { C.userClose(C.uintptr_t(handle)) }

func checkPanel(handle uintptr) bool { return bool(C.checkPanel(C.uintptr_t(handle))) }
