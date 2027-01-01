#pragma once

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#include "shell_darwin.h"

void ShellConfigureTitleBar(NSWindow *window, WKWebView *webView, NSInteger height);
void ShellPublishTitleBarMetrics(NSWindow *window, WKWebView *webView, NSInteger requestedHeight);

extern void *ShellTitleContext;
extern void shellAttachWindow(uintptr_t ctx, uintptr_t window, void *webView);
extern void shellFocusChanged(uintptr_t ctx, bool focused);

@class ShellWindow;

// ShellApp is the application delegate. It holds what all windows share — the
// options, the menu and the downloads — and quits the app.
@interface ShellApp : NSObject <NSApplicationDelegate, NSWindowDelegate, WKDownloadDelegate>

@property(strong) NSURL *baseURL;
@property(copy) NSString *title;
@property BOOL debug;
@property BOOL microphone;
@property NSInteger titleBarHeight;
@property(copy) NSString *shellEnvironment;
// zoomCommands: the View menu's zoom items are the app's commands.
@property BOOL zoomCommands;
@property(strong) NSMutableArray<ShellWindow *> *windows;
@property(weak) ShellWindow *lastKeyWindow;
@property(strong) NSMutableDictionary<NSString *, NSMenuItem *> *commandItems;
@property(strong) NSMutableDictionary<NSString *, NSNumber *> *commandDefaults;
@property(strong) NSMapTable<WKDownload *, NSURL *> *downloads;
@property uintptr_t shutdownContext;
@property BOOL shutdownStarted;
@property uintptr_t openContext;
@property(weak) ShellWindow *launchWindow;
@property(weak) ShellWindow *badgeOwner;

// The tray: a menu bar item whose panel shows one of the app's pages. With a
// tray the app outlives its windows, and shows in the Dock only while one is
// open.
@property(strong) NSStatusItem *statusItem;
@property(strong) NSMenu *trayMenu;
@property(copy) void (^prepareTrayPopover)(ShellApp *app);
@property(strong) NSPanel *trayPanel;
@property(strong) ShellWindow *trayView;
@property(strong) id trayLocalMonitor;
@property(strong) id trayGlobalMonitor;
@property CGFloat trayMaxHeight;

- (WKWebView *)webViewFor:(ShellWindow *)controller frame:(NSRect)frame environment:(NSString *)environment;
- (ShellWindow *)referenceWindow;
- (ShellWindow *)raiseMainWindow;
- (void)closeTray;
- (void)fitTrayToHeight:(CGFloat)height;
- (ShellWindow *)activeWindow;
- (ShellWindow *)windowFor:(NSWindow *)window;
- (BOOL)isAppURL:(NSURL *)url;
- (void)showCommandStatesOf:(ShellWindow *)window;

@end

@interface ShellApp (SystemEvents)
- (void)observeSystemEvents;
- (void)stopSystemEvents;
@end

// ShellWindow is one window and its web view: it answers the page's dialogs
// and navigations, and remembers which File menu commands its page enabled.
@interface ShellWindow : NSObject <NSWindowDelegate, WKUIDelegate, WKNavigationDelegate, WKScriptMessageHandler>

@property(weak) ShellApp *app;
@property(strong) NSWindow *window;
@property(strong) WKWebView *webView;
@property(strong) NSMutableDictionary<NSString *, NSNumber *> *commandStates;
@property BOOL closed;
@property BOOL auxiliary;
@property BOOL floating;
@property BOOL noActivate;
@property BOOL skipTaskbar;
@property BOOL hideOnClose;
@property BOOL ownTitle;
@property BOOL overlay;
@property BOOL microphone;
@property BOOL focusEvents;
@property BOOL keepInWorkArea;
@property ShellInsets insets;
@property BOOL settingFrame;
@property NSRect restoreFrame;
@property BOOL restoreChanged;
@property BOOL external;
@property(strong) NSURL *externalURL;
@property BOOL pageEvents;
@property(strong) NSURL *pageURL;
@property(strong) NSTimer *responseTimer;
@property NSTimeInterval waitingSince;
@property BOOL unresponsive;

@property BOOL clickThrough;
@property(copy) NSArray<NSValue *> *regions;
@property(strong) NSTimer *mouseTimer;

// The Go side owns the renderer, handle and callbacks until the window closes.
@property uintptr_t hooks;

- (void)publishTitleBarMetrics;
- (void)releaseViews;
- (void)restoreBounds;

@end

@interface ShellWindow (PageEvents)
- (void)installConsole:(NSString *)script;
- (void)receiveConsoleMessage:(WKScriptMessage *)message;
@end

@interface ShellWindow (Controls)
- (void)present:(BOOL)activate;
- (void)updateMouseHandling;
- (void)keepInsideWorkArea;
- (void)clearBadge;
@end

ShellApp *ShellCurrentApp(void);
ShellFrame ShellScreenFrame(NSRect frame);
