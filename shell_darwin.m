#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

#include <stdint.h>
#include <string.h>

extern void shellPickedPath(const char *path, uintptr_t ctx);
extern void shellMessageDone(bool ok, uintptr_t ctx);
extern void shellAttachRenderer(uintptr_t ctx, void *webView);
extern void shellWindowClosed(uintptr_t ctx);
extern void shellOpenURLs(uintptr_t app, uintptr_t window, const char *urls);
extern void shellContextMenuDone(const char *command, uintptr_t ctx);
extern void shellShutdown(uintptr_t ctx);
extern void shellDidFinishLaunching(void);
extern void shellDrainWindowRequests(int stopping);
void ShellConfigureTitleBar(NSWindow *window, WKWebView *webView, NSInteger height);
void ShellPublishTitleBarMetrics(NSWindow *window, WKWebView *webView, NSInteger requestedHeight);

static void *ShellTitleContext = &ShellTitleContext;

@class ShellWindow;

// ShellApp is the application delegate. It holds what all windows share — the
// options, the menu and the downloads — and quits the app.
@interface ShellApp : NSObject <NSApplicationDelegate, NSWindowDelegate, WKDownloadDelegate>

@property(strong) NSURL *baseURL;
@property(copy) NSString *title;
@property NSInteger width;
@property NSInteger height;
@property NSInteger minWidth;
@property NSInteger minHeight;
@property BOOL debug;
@property BOOL microphone;
@property BOOL titleBarOverlay;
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

// The tray: a menu bar item whose panel shows one of the app's pages. With a
// tray the app outlives its windows, and shows in the Dock only while one is
// open.
@property(strong) NSStatusItem *statusItem;
@property(strong) NSPanel *trayPanel;
@property(strong) ShellWindow *trayView;
@property(strong) id trayLocalMonitor;
@property(strong) id trayGlobalMonitor;
@property CGFloat trayMaxHeight;

- (ShellWindow *)openWindowWithURL:(NSURL *)url;
- (void)showWindowWithURL:(NSURL *)url;
- (ShellWindow *)raiseMainWindow;
- (void)closeTray;
- (void)fitTrayToHeight:(CGFloat)height;
- (ShellWindow *)activeWindow;
- (BOOL)isAppURL:(NSURL *)url;
- (void)showCommandStatesOf:(ShellWindow *)window;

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
// hooks is the Go side's handle for the window: its renderer and close
// callback, 0 for none.
@property uintptr_t hooks;

@end

// The application delegate lives for the whole run: NSApp.delegate is weak.
static ShellApp *gApp;

// ShellTrayPanel is the borderless panel under the menu bar item. Borderless
// windows refuse key status by default, which would keep keyboard input from
// its page.
@interface ShellTrayPanel : NSPanel
@end

@implementation ShellTrayPanel

- (BOOL)canBecomeKeyWindow {
    return YES;
}

@end

@implementation ShellWindow

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
    if ([message.name isEqualToString:@"shellTitleBar"]) {
        [self publishTitleBarMetrics];
        return;
    }

    if ([message.name isEqualToString:@"shellTray"]) {
        if ([message.body isKindOfClass:[NSNumber class]]) {
            [self.app fitTrayToHeight:[message.body doubleValue]];
        } else if ([message.body isEqual:@"close"]) {
            [self.app closeTray];
        }
        return;
    }

    if (![message.name isEqualToString:@"shellCommandState"] ||
        ![message.body isKindOfClass:[NSDictionary class]]) {
        return;
    }

    NSDictionary *state = message.body;
    NSString *command = state[@"command"];
    NSNumber *enabled = state[@"enabled"];
    if (![command isKindOfClass:[NSString class]] ||
        ![enabled isKindOfClass:[NSNumber class]]) {
        return;
    }

    // The menu shows the commands of the window in front.
    self.commandStates[command] = @(enabled.boolValue);
    if (self.app.activeWindow == self) {
        [self.app showCommandStatesOf:self];
    }
}

- (void)publishTitleBarMetrics {
    if (!self.app.titleBarOverlay) {
        return;
    }

    ShellPublishTitleBarMetrics(self.window, self.webView, self.app.titleBarHeight);
}

#pragma mark - Menu actions

// AppKit routes menu actions through the focused window's responder chain.

- (void)shellPerformCommand:(NSMenuItem *)sender {
    [self dispatchCommand:sender.representedObject];
}

- (void)dispatchCommand:(NSString *)command {
    if (command.length == 0) {
        return;
    }

    NSData *encoded = [NSJSONSerialization dataWithJSONObject:command
                                                      options:NSJSONWritingFragmentsAllowed
                                                        error:nil];
    if (encoded == nil) {
        return;
    }

    NSString *detail = [[NSString alloc] initWithData:encoded encoding:NSUTF8StringEncoding];
    NSString *script = [NSString stringWithFormat:
        @"window.dispatchEvent(new CustomEvent('shell:command',{detail:%@}));",
        detail];
    [self.webView evaluateJavaScript:script completionHandler:nil];
}

- (void)shellReload:(id)sender {
    [self.webView reload];
}

- (void)shellZoomIn:(id)sender {
    if (self.app.zoomCommands) {
        [self dispatchCommand:@"zoom-in"];
        return;
    }
    self.webView.pageZoom = MIN(self.webView.pageZoom * 1.1, 3.0);
}

- (void)shellZoomOut:(id)sender {
    if (self.app.zoomCommands) {
        [self dispatchCommand:@"zoom-out"];
        return;
    }
    self.webView.pageZoom = MAX(self.webView.pageZoom / 1.1, 0.5);
}

- (void)shellActualSize:(id)sender {
    if (self.app.zoomCommands) {
        [self dispatchCommand:@"actual-size"];
        return;
    }
    self.webView.pageZoom = 1.0;
}

#pragma mark - Window

- (void)windowDidResize:(NSNotification *)notification {
    [self publishTitleBarMetrics];
    __weak ShellWindow *window = self;
    dispatch_async(dispatch_get_main_queue(), ^{
        [window publishTitleBarMetrics];
    });
}

- (void)windowDidBecomeKey:(NSNotification *)notification {
    self.app.lastKeyWindow = self;
    [self.app showCommandStatesOf:self];
}

- (void)windowWillClose:(NSNotification *)notification {
    if (self.closed) {
        return;
    }
    self.closed = YES;
    if (self.hooks) {
        shellWindowClosed(self.hooks);
        self.hooks = 0;
    }

    [self.webView removeObserver:self forKeyPath:@"title" context:ShellTitleContext];
    // The content controller holds its message handlers strongly, this
    // window among them.
    [self.webView.configuration.userContentController removeAllScriptMessageHandlers];

    if (!self.app.shutdownStarted) {
        [self.app showCommandStatesOf:self.app.activeWindow];
        if (self.app.statusItem != nil && self.app.activeWindow == nil) {
            [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        }
        // Keep the window in the registry until AppKit finishes closing it.
        // ShellRun also releases the registry if the event loop exits first.
        __weak ShellWindow *closing = self;
        dispatch_async(dispatch_get_main_queue(), ^{
            ShellWindow *window = closing;
            [window.app.windows removeObjectIdenticalTo:window];
            [window releaseViews];
        });
    }
}

// releaseViews lets the closed window and its web view (and with it the web
// content process) go even while AppKit still references this controller:
// an app with a tray outlives its windows.
- (void)releaseViews {
    self.webView.UIDelegate = nil;
    self.webView.navigationDelegate = nil;
    [self.webView removeFromSuperview];
    self.window.contentView = nil;
    self.window.delegate = nil;
    self.webView = nil;
    self.window = nil;
}

// The window takes its page's title, so the Window menu tells windows apart.
- (void)observeValueForKeyPath:(NSString *)keyPath
                      ofObject:(id)object
                        change:(NSDictionary<NSKeyValueChangeKey, id> *)change
                       context:(void *)context {
    if (context != ShellTitleContext) {
        [super observeValueForKeyPath:keyPath ofObject:object change:change context:context];
        return;
    }

    NSString *title = self.webView.title;
    self.window.title = title.length > 0 ? title : self.app.title;
}

#pragma mark - Navigation

// target="_blank" and window.open land here: open externals in the default
// browser, keep same-origin targets in this window (never spawn a window).
- (WKWebView *)webView:(WKWebView *)webView
    createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
               forNavigationAction:(WKNavigationAction *)navigationAction
                    windowFeatures:(WKWindowFeatures *)windowFeatures {
    NSURL *url = navigationAction.request.URL;

    if (url == nil) {
        return nil;
    }

    if ([self.app isAppURL:url]) {
        [webView loadRequest:navigationAction.request];
    } else {
        [[NSWorkspace sharedWorkspace] openURL:url];
    }

    return nil;
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationAction:(WKNavigationAction *)navigationAction
                    decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    // Anchors with a download attribute (including blob: URLs built by the
    // page) become WKDownloads instead of navigations.
    if (navigationAction.shouldPerformDownload) {
        decisionHandler(WKNavigationActionPolicyDownload);
        return;
    }

    NSURL *url = navigationAction.request.URL;
    BOOL isMainFrame = navigationAction.targetFrame != nil && navigationAction.targetFrame.mainFrame;

    // Cover redirects and JS-driven navigations (navigationType Other), not
    // just clicked links: any of them leaving the app's origin would otherwise
    // take over the window with no toolbar or way back.
    if (url != nil && isMainFrame && ![self.app isAppURL:url]) {
        [[NSWorkspace sharedWorkspace] openURL:url];
        decisionHandler(WKNavigationActionPolicyCancel);
        return;
    }

    decisionHandler(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationResponse:(WKNavigationResponse *)navigationResponse
                      decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
    // Server responses the web view cannot render (archives, binaries, ...)
    // and explicit attachments (Content-Disposition) become downloads instead
    // of dead navigations.
    BOOL attachment = NO;

    if ([navigationResponse.response isKindOfClass:[NSHTTPURLResponse class]]) {
        NSString *disposition = ((NSHTTPURLResponse *)navigationResponse.response).allHeaderFields[@"Content-Disposition"];
        attachment = [disposition.lowercaseString hasPrefix:@"attachment"];
    }

    if (navigationResponse.forMainFrame && (attachment || !navigationResponse.canShowMIMEType)) {
        decisionHandler(WKNavigationResponsePolicyDownload);
        return;
    }

    decisionHandler(WKNavigationResponsePolicyAllow);
}

// Downloads belong to the app, so they finish when their window closes.
- (void)webView:(WKWebView *)webView navigationAction:(WKNavigationAction *)navigationAction didBecomeDownload:(WKDownload *)download {
    download.delegate = self.app;
}

- (void)webView:(WKWebView *)webView navigationResponse:(WKNavigationResponse *)navigationResponse didBecomeDownload:(WKDownload *)download {
    download.delegate = self.app;
}

#pragma mark - JavaScript dialogs

- (void)webView:(WKWebView *)webView
    runJavaScriptAlertPanelWithMessage:(NSString *)message
                      initiatedByFrame:(WKFrameInfo *)frame
                     completionHandler:(void (^)(void))completionHandler {
    NSAlert *alert = [NSAlert new];
    alert.messageText = message ?: @"";
    [alert addButtonWithTitle:@"OK"];

    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        completionHandler();
    }];
}

- (void)webView:(WKWebView *)webView
    runJavaScriptConfirmPanelWithMessage:(NSString *)message
                        initiatedByFrame:(WKFrameInfo *)frame
                       completionHandler:(void (^)(BOOL))completionHandler {
    NSAlert *alert = [NSAlert new];
    alert.messageText = message ?: @"";
    [alert addButtonWithTitle:@"OK"];
    [alert addButtonWithTitle:@"Cancel"];

    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        completionHandler(response == NSAlertFirstButtonReturn);
    }];
}

- (void)webView:(WKWebView *)webView
    runJavaScriptTextInputPanelWithPrompt:(NSString *)prompt
                              defaultText:(NSString *)defaultText
                         initiatedByFrame:(WKFrameInfo *)frame
                        completionHandler:(void (^)(NSString *))completionHandler {
    NSAlert *alert = [NSAlert new];
    alert.messageText = prompt ?: @"";
    [alert addButtonWithTitle:@"OK"];
    [alert addButtonWithTitle:@"Cancel"];

    NSTextField *input = [[NSTextField alloc] initWithFrame:NSMakeRect(0, 0, 260, 24)];
    input.stringValue = defaultText ?: @"";
    alert.accessoryView = input;
    alert.window.initialFirstResponder = input;

    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        completionHandler(response == NSAlertFirstButtonReturn ? input.stringValue : nil);
    }];
}

// getUserMedia: only the app's own top-level page may use the microphone, and
// only when the app opted in; WebKit would otherwise prompt for any request.
- (void)webView:(WKWebView *)webView
    requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin
                          initiatedByFrame:(WKFrameInfo *)frame
                                      type:(WKMediaCaptureType)type
                           decisionHandler:(void (^)(WKPermissionDecision decision))decisionHandler {
    NSURL *base = self.app.baseURL;
    NSInteger port = base.port ? base.port.integerValue : 0;
    BOOL appOrigin = [origin.protocol isEqualToString:base.scheme] &&
                     [origin.host isEqualToString:base.host] &&
                     origin.port == port;
    BOOL allowed = self.app.microphone && type == WKMediaCaptureTypeMicrophone && frame.isMainFrame && appOrigin;
    decisionHandler(allowed ? WKPermissionDecisionGrant : WKPermissionDecisionDeny);
}

// <input type="file">
- (void)webView:(WKWebView *)webView
    runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
              initiatedByFrame:(WKFrameInfo *)frame
             completionHandler:(void (^)(NSArray<NSURL *> *))completionHandler {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = parameters.allowsDirectories;
    panel.allowsMultipleSelection = parameters.allowsMultipleSelection;

    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        completionHandler(response == NSModalResponseOK ? panel.URLs : nil);
    }];
}

@end

@implementation ShellApp

// AppKit sends the opening Apple event before didFinishLaunching. Let
// the app consume those addresses before its first page asks for them.
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    if (self.launchWindow != nil) {
        [self.launchWindow.webView loadRequest:[NSURLRequest requestWithURL:self.baseURL]];
        self.launchWindow = nil;
    }
    shellDidFinishLaunching();
}

- (void)application:(NSApplication *)application openURLs:(NSArray<NSURL *> *)urls {
    if (!self.openContext || self.shutdownStarted || !urls.count) {
        return;
    }
    NSMutableArray *addresses = [NSMutableArray arrayWithCapacity:urls.count];
    for (NSURL *url in urls) {
        [addresses addObject:url.absoluteString];
    }
    NSData *data = [NSJSONSerialization dataWithJSONObject:addresses options:0 error:nil];
    NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    if (json) {
        ShellWindow *window = [self raiseMainWindow];
        shellOpenURLs(self.openContext, window.hooks, json.UTF8String);
    }
}

- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)sender {
    return self.statusItem == nil;
}

// Opening the app again (Finder, Spotlight, the Dock) while only its tray is
// left brings back a window.
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)visible {
    if (self.statusItem != nil && !visible && !self.shutdownStarted) {
        [self showWindowWithURL:self.baseURL];
        return NO;
    }
    return YES;
}

// stop: only takes effect once an event is processed, so nudge the loop.
- (void)stopRunLoop {
    [NSApp stop:nil];
    NSEvent *event = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                        location:NSZeroPoint
                                   modifierFlags:0
                                       timestamp:0
                                    windowNumber:0
                                         context:nil
                                         subtype:0
                                           data1:0
                                           data2:0];
    [NSApp postEvent:event atStart:YES];
}

// Intercept quit (Cmd+Q, dock, last window closed) so ShellRun — and with it
// the Go shell.Run — returns instead of AppKit terminating the process. When
// the app supplied a shutdown callback, keep the event loop alive while it
// runs so macOS never sees a frozen app during backend cleanup.
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    if (self.shutdownStarted) {
        return NSTerminateCancel;
    }

    self.shutdownStarted = YES;
    shellDrainWindowRequests(1);
    [self closeTray];
    // Not visible = NO: AppKit saves that as the user hiding the item, so it
    // would stay hidden on the next launch.
    self.statusItem.button.enabled = NO;
    for (ShellWindow *window in self.windows) {
        [window.window orderOut:nil];
    }

    if (self.shutdownContext == 0) {
        [self stopRunLoop];
        return NSTerminateCancel;
    }

    uintptr_t shutdownContext = self.shutdownContext;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        shellShutdown(shutdownContext);
        // Reply through the run loop, not the main queue: terminate: may run
        // in a block on that queue, which then stays busy until this reply.
        CFRunLoopRef main = CFRunLoopGetMain();
        CFRunLoopPerformBlock(main, kCFRunLoopCommonModes, ^{
            [NSApp replyToApplicationShouldTerminate:NO];
            [self stopRunLoop];
        });
        CFRunLoopWakeUp(main);
    });

    return NSTerminateLater;
}

- (BOOL)applicationSupportsSecureRestorableState:(NSApplication *)app {
    return YES;
}

- (BOOL)isAppURL:(NSURL *)url {
    return [url.scheme isEqualToString:self.baseURL.scheme] &&
           [url.host isEqualToString:self.baseURL.host] &&
           ((url.port == nil && self.baseURL.port == nil) || [url.port isEqualToNumber:self.baseURL.port]);
}

- (ShellWindow *)windowFor:(NSWindow *)window {
    if (window == nil) {
        return nil;
    }

    for (ShellWindow *candidate in self.windows) {
        if (!candidate.closed && (candidate.window == window || candidate.window == window.sheetParent)) {
            return candidate;
        }
    }

    return nil;
}

// activeWindow is the window in front, whose commands the menu shows and on
// which the folder picker opens.
- (ShellWindow *)activeWindow {
    ShellWindow *active = [self windowFor:NSApp.keyWindow] ?: [self windowFor:NSApp.mainWindow] ?: self.lastKeyWindow;
    if (active != nil && !active.closed) {
        return active;
    }

    for (ShellWindow *candidate in self.windows.reverseObjectEnumerator) {
        if (!candidate.closed) {
            return candidate;
        }
    }

    return nil;
}

// With every window minimized, the responder chain reaches the app delegate.
- (void)shellPerformCommand:(NSMenuItem *)sender {
    [self.activeWindow shellPerformCommand:sender];
}

- (void)showCommandStatesOf:(ShellWindow *)window {
    [self.commandItems enumerateKeysAndObjectsUsingBlock:^(NSString *command, NSMenuItem *item, BOOL *stop) {
        NSNumber *enabled = window.commandStates[command] ?: self.commandDefaults[command];
        item.enabled = window != nil && enabled.boolValue;
    }];
}

// webViewFor: creates the web view of a window or the tray panel: the
// controller answers its dialogs and navigations and receives command states.
- (WKWebView *)webViewFor:(ShellWindow *)controller frame:(NSRect)frame environment:(NSString *)environment {
    WKWebViewConfiguration *configuration = [WKWebViewConfiguration new];

    if (self.debug) {
        [configuration.preferences setValue:@YES forKey:@"developerExtrasEnabled"];
    }

    WKWebView *webView = [[WKWebView alloc] initWithFrame:frame configuration:configuration];

    // Draw the window background instead of white until the page paints.
    @try {
        [webView setValue:@NO forKey:@"drawsBackground"];
    } @catch (NSException *exception) {
    }

    webView.inspectable = self.debug;

    controller.webView = webView;
    controller.commandStates = [NSMutableDictionary dictionary];
    webView.UIDelegate = controller;
    webView.navigationDelegate = controller;

    NSString *commandStateScript = @"window.addEventListener('shell:command-state',(event)=>{"
        "const state=event.detail;"
        "if(!state||typeof state.command!=='string'||typeof state.enabled!=='boolean')return;"
        "window.webkit.messageHandlers.shellCommandState.postMessage(state);"
    "});";
    WKUserContentController *userContent = webView.configuration.userContentController;
    if (environment.length > 0) {
        [userContent addUserScript:[[WKUserScript alloc]
            initWithSource:environment
            injectionTime:WKUserScriptInjectionTimeAtDocumentStart
            forMainFrameOnly:YES]];
    }
    [userContent addScriptMessageHandler:controller name:@"shellCommandState"];
    [userContent addUserScript:[[WKUserScript alloc]
        initWithSource:commandStateScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart
        forMainFrameOnly:YES]];

    return webView;
}

- (ShellWindow *)openWindowWithURL:(NSURL *)url {
    ShellWindow *from = self.activeWindow;

    NSRect frame = NSMakeRect(0, 0, self.width, self.height);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                              NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;

    // Request the full-size content view up front: AppKit keeps the content
    // size when the style mask changes later, so adding it after the frame
    // autosave restored the window would shrink it by the title-bar height
    // on every launch.
    if (self.titleBarOverlay) {
        style |= NSWindowStyleMaskFullSizeContentView;
    }

    NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
                                                   styleMask:style
                                                     backing:NSBackingStoreBuffered
                                                       defer:NO];
    // ARC owns the window; AppKit must not release it again when it closes.
    window.releasedWhenClosed = NO;
    window.title = self.title;
    window.tabbingMode = NSWindowTabbingModeDisallowed;

    // Matches the system appearance, so the moment before the first page
    // paint doesn't flash white in dark mode.
    window.backgroundColor = [NSColor windowBackgroundColor];

    if (self.minWidth > 0 || self.minHeight > 0) {
        NSSize minimum = window.minSize;
        if (self.minWidth > 0) {
            minimum.width = self.minWidth;
        }
        if (self.minHeight > 0) {
            minimum.height = self.minHeight;
        }
        window.minSize = minimum;
    }

    if (from == nil) {
        [window center];
        [window setFrameAutosaveName:[self.title stringByAppendingString:@"Window"]];
    } else {
        // Further windows take the size of the window in front and open
        // offset from it; only the first one saves its frame.
        NSRect front = from.window.frame;
        [window setFrame:front display:NO];
        NSPoint next = [window cascadeTopLeftFromPoint:NSMakePoint(NSMinX(front), NSMaxY(front))];
        [window cascadeTopLeftFromPoint:next];
    }

    ShellWindow *controller = [ShellWindow new];
    controller.app = self;
    controller.window = window;
    window.delegate = controller;

    WKWebView *webView = [self webViewFor:controller frame:frame environment:self.shellEnvironment];
    WKUserContentController *userContent = webView.configuration.userContentController;
    if (self.titleBarOverlay) {
        ShellConfigureTitleBar(window, webView, self.titleBarHeight);
        [userContent addScriptMessageHandler:controller name:@"shellTitleBar"];
    }

    [webView addObserver:controller forKeyPath:@"title" options:0 context:ShellTitleContext];
    [self.windows addObject:controller];

    window.contentView = webView;
    if (self.openContext && !NSApp.running) {
        self.launchWindow = controller;
    } else {
        [webView loadRequest:[NSURLRequest requestWithURL:url]];
    }

    // A tray app joins the Dock and app switcher while it has a window.
    if (self.statusItem != nil) {
        [self closeTray];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        [NSApp activateIgnoringOtherApps:YES];
    }

    [window makeKeyAndOrderFront:nil];

    if (self.titleBarOverlay) {
        [controller publishTitleBarMetrics];
        __weak ShellWindow *opening = controller;
        dispatch_async(dispatch_get_main_queue(), ^{
            [opening publishTitleBarMetrics];
        });
    }

    return controller;
}

// Select a main window for ShowWindow and external links without changing which window
// receives commands, dialogs or placement for additional windows.
- (void)showWindowWithURL:(NSURL *)url {
    if (![self raiseMainWindow]) {
        [self openWindowWithURL:url];
    }
}

- (ShellWindow *)raiseMainWindow {
    ShellWindow *front = self.activeWindow;
    if (front.auxiliary) {
        front = nil;
        for (ShellWindow *candidate in self.windows.reverseObjectEnumerator) {
            if (!candidate.closed && !candidate.auxiliary) {
                front = candidate;
                break;
            }
        }
    }
    if (front == nil) {
        return nil;
    }

    [self closeTray];
    [NSApp unhide:nil];
    if (front.window.miniaturized) {
        [front.window deminiaturize:nil];
    }
    [NSApp activateIgnoringOtherApps:YES];
    [front.window makeKeyAndOrderFront:nil];
    return front;
}

#pragma mark - Tray

// A rounded mask for the panel's material; the cap insets keep the corners
// when it stretches.
static NSImage *TrayMask(CGFloat radius) {
    CGFloat edge = radius * 2 + 1;
    NSImage *mask = [NSImage imageWithSize:NSMakeSize(edge, edge) flipped:NO drawingHandler:^BOOL(NSRect rect) {
        [NSColor.blackColor setFill];
        [[NSBezierPath bezierPathWithRoundedRect:rect xRadius:radius yRadius:radius] fill];
        return YES;
    }];
    mask.capInsets = NSEdgeInsetsMake(radius, radius, radius, radius);
    mask.resizingMode = NSImageResizingModeStretch;
    return mask;
}

- (void)installTrayWithURL:(NSURL *)url
                      icon:(NSData *)iconData
                   tooltip:(NSString *)tooltip
                      size:(NSSize)size
               environment:(NSString *)environment {
    NSImage *icon = [[NSImage alloc] initWithData:iconData];
    if (icon == nil || icon.size.height <= 0) {
        return;
    }

    // Menu bar items are 18 points tall; a 36 pixel PNG stays sharp at 2x.
    icon.size = NSMakeSize(18 * icon.size.width / icon.size.height, 18);
    icon.template = YES;

    self.statusItem = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    NSStatusBarButton *button = self.statusItem.button;
    button.image = icon;
    button.toolTip = tooltip;
    button.target = self;
    button.action = @selector(toggleTray:);
    // Like a menu, open on mouse down.
    [button sendActionOn:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown];

    // A non-activating panel takes the keyboard without activating the app,
    // so the app the user came from keeps its focus once the panel closes.
    NSRect frame = NSMakeRect(0, 0, size.width, size.height);
    ShellTrayPanel *panel = [[ShellTrayPanel alloc] initWithContentRect:frame
                                                              styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                                                backing:NSBackingStoreBuffered
                                                                  defer:NO];
    panel.releasedWhenClosed = NO;
    panel.opaque = NO;
    panel.backgroundColor = NSColor.clearColor;
    panel.hasShadow = YES;
    panel.level = NSPopUpMenuWindowLevel;
    panel.hidesOnDeactivate = NO;
    panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                               NSWindowCollectionBehaviorFullScreenAuxiliary |
                               NSWindowCollectionBehaviorTransient |
                               NSWindowCollectionBehaviorIgnoresCycle;
    panel.delegate = self;

    // The menu material shows through wherever the page leaves its
    // background transparent.
    CGFloat radius = 12;
    NSVisualEffectView *background = [[NSVisualEffectView alloc] initWithFrame:frame];
    background.material = NSVisualEffectMaterialMenu;
    background.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    background.state = NSVisualEffectStateActive;
    background.maskImage = TrayMask(radius);

    ShellWindow *controller = [ShellWindow new];
    controller.app = self;
    controller.window = panel; // the page's dialogs become sheets on the panel

    WKWebView *webView = [self webViewFor:controller frame:frame environment:environment];
    webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    webView.wantsLayer = YES;
    webView.layer.cornerRadius = radius;
    webView.layer.masksToBounds = YES;
    [background addSubview:webView];
    panel.contentView = background;

    // Like a menu, the panel fits its page's height up to the configured
    // size (the root element's box is the content's height, not the
    // viewport's), and Escape closes it unless the page handled the key.
    NSString *trayScript = @"(()=>{"
        "const post=(message)=>window.webkit.messageHandlers.shellTray.postMessage(message);"
        "let last=0;"
        "const report=()=>{"
            "const height=Math.ceil(document.documentElement.getBoundingClientRect().height);"
            "if(height>0&&height!==last){last=height;post(height);}"
        "};"
        "const observe=()=>new ResizeObserver(report).observe(document.documentElement);"
        "if(document.documentElement)observe();else document.addEventListener('readystatechange',observe,{once:true});"
        "window.addEventListener('keydown',(event)=>{"
            "if(event.key==='Escape')setTimeout(()=>{if(!event.defaultPrevented)post('close');});"
        "});"
    "})();";
    WKUserContentController *userContent = webView.configuration.userContentController;
    [userContent addScriptMessageHandler:controller name:@"shellTray"];
    [userContent addUserScript:[[WKUserScript alloc]
        initWithSource:trayScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart
        forMainFrameOnly:YES]];

    self.trayPanel = panel;
    self.trayView = controller;
    self.trayMaxHeight = size.height;

    // Load now, so the page is ready the first time the panel opens.
    [webView loadRequest:[NSURLRequest requestWithURL:url]];
}

- (void)fitTrayToHeight:(CGFloat)height {
    if (self.trayPanel == nil || height <= 0) {
        return;
    }

    height = MIN(height, self.trayMaxHeight);
    NSRect frame = self.trayPanel.frame;
    if (frame.size.height == height) {
        return;
    }

    // Keep the top edge under the menu bar.
    frame.origin.y += frame.size.height - height;
    frame.size.height = height;
    [self.trayPanel setFrame:frame display:self.trayPanel.visible];
    [self.trayPanel invalidateShadow];
}

// On recent macOS the menu bar item's clicks reach the app like clicks
// elsewhere on screen, so the close triggers below skip them and leave the
// item's action to toggle the panel.
- (BOOL)pointerOnTrayItem {
    NSStatusBarButton *button = self.statusItem.button;
    NSWindow *bar = button.window;
    if (bar == nil) {
        return NO;
    }
    NSRect item = [bar convertRectToScreen:[button convertRect:button.bounds toView:nil]];
    return NSMouseInRect(NSEvent.mouseLocation, item, NO);
}

- (void)toggleTray:(id)sender {
    if (self.trayPanel.visible) {
        [self closeTray];
    } else {
        [self openTray];
    }
}

- (void)openTray {
    if (self.shutdownStarted || self.trayPanel == nil) {
        return;
    }

    // Like a menu: left-aligned under the item, kept on its screen.
    NSStatusBarButton *button = self.statusItem.button;
    NSWindow *bar = button.window;
    NSRect anchor = [bar convertRectToScreen:[button convertRect:button.bounds toView:nil]];
    NSRect visible = (bar.screen ?: NSScreen.mainScreen).visibleFrame;
    NSSize size = self.trayPanel.frame.size;
    CGFloat margin = 6;
    CGFloat x = MAX(NSMinX(visible) + margin, MIN(NSMinX(anchor), NSMaxX(visible) - size.width - margin));
    CGFloat y = MIN(NSMinY(anchor), NSMaxY(visible)) - margin - size.height;
    [self.trayPanel setFrameOrigin:NSMakePoint(x, y)];
    [self.trayPanel makeKeyAndOrderFront:nil];
    // The web view sits inside the material view, so the panel would keep the
    // keyboard itself.
    [self.trayPanel makeFirstResponder:self.trayView.webView];

    // The button drops its highlight when the click ends; set it after.
    [self performSelector:@selector(highlightTray) withObject:nil afterDelay:0];

    __weak ShellApp *weakSelf = self;
    self.trayGlobalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown
                                                                    handler:^(NSEvent *event) {
        ShellApp *app = weakSelf;
        if (![app pointerOnTrayItem]) {
            [app closeTray];
        }
    }];
    self.trayLocalMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown
                                                                  handler:^NSEvent *(NSEvent *event) {
        ShellApp *app = weakSelf;
        if ([app windowFor:event.window] != nil) {
            [app closeTray];
        }
        return event;
    }];
}

- (void)highlightTray {
    if (self.trayPanel.visible) {
        self.statusItem.button.highlighted = YES;
    }
}

- (void)closeTray {
    [NSObject cancelPreviousPerformRequestsWithTarget:self selector:@selector(highlightTray) object:nil];
    if (self.trayGlobalMonitor != nil) {
        [NSEvent removeMonitor:self.trayGlobalMonitor];
        self.trayGlobalMonitor = nil;
    }
    if (self.trayLocalMonitor != nil) {
        [NSEvent removeMonitor:self.trayLocalMonitor];
        self.trayLocalMonitor = nil;
    }
    if (self.trayPanel.visible) {
        [self.trayPanel orderOut:nil];
    }
    self.statusItem.button.highlighted = NO;
}

// The panel closes when another window takes the keyboard, such as the
// app the user switches to.
- (void)windowDidResignKey:(NSNotification *)notification {
    if (notification.object != self.trayPanel || self.trayPanel.attachedSheet != nil) {
        return;
    }

    // A click on the menu bar item toggles the panel itself.
    if (NSEvent.pressedMouseButtons != 0 && [self pointerOnTrayItem]) {
        return;
    }

    [self closeTray];
}

#pragma mark - Downloads

- (void)download:(WKDownload *)download
    decideDestinationUsingResponse:(NSURLResponse *)response
                 suggestedFilename:(NSString *)suggestedFilename
                 completionHandler:(void (^)(NSURL *))completionHandler {
    NSURL *dir = [NSFileManager.defaultManager URLForDirectory:NSDownloadsDirectory
                                                      inDomain:NSUserDomainMask
                                             appropriateForURL:nil
                                                        create:YES
                                                         error:nil];

    if (dir == nil) {
        completionHandler(nil);
        return;
    }

    NSString *name = suggestedFilename.length > 0 ? suggestedFilename : @"download";
    NSURL *destination = [dir URLByAppendingPathComponent:name];

    NSString *base = name.stringByDeletingPathExtension;
    NSString *extension = name.pathExtension;

    for (int i = 2; [NSFileManager.defaultManager fileExistsAtPath:destination.path]; i++) {
        NSString *candidate = extension.length > 0
            ? [NSString stringWithFormat:@"%@ (%d).%@", base, i, extension]
            : [NSString stringWithFormat:@"%@ (%d)", base, i];
        destination = [dir URLByAppendingPathComponent:candidate];
    }

    [self.downloads setObject:destination forKey:download];
    completionHandler(destination);
}

- (void)downloadDidFinish:(WKDownload *)download {
    NSURL *url = [self.downloads objectForKey:download];

    if (url != nil) {
        // Bounce the Downloads stack in the dock, like browsers do.
        [[NSDistributedNotificationCenter defaultCenter] postNotificationName:@"com.apple.DownloadFileFinished"
                                                                       object:url.path];
    }

    [self.downloads removeObjectForKey:download];
}

- (void)download:(WKDownload *)download didFailWithError:(NSError *)error resumeData:(NSData *)resumeData {
    [self.downloads removeObjectForKey:download];
}

@end

static NSMenuItem *MenuItem(NSString *title, SEL action, NSString *key, NSEventModifierFlags modifiers) {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:action keyEquivalent:key];

    if (modifiers != 0) {
        item.keyEquivalentModifierMask = modifiers;
    }

    return item;
}

// A minimal but complete menu bar: without an Edit menu, Cmd+C/V/X and
// friends do not reach the WKWebView at all.
static NSMenuItem *CommandMenuItem(ShellApp *app, NSDictionary *definition) {
    NSString *title = definition[@"title"];
    NSString *command = definition[@"command"];
    NSString *key = definition[@"key"] ?: @"";
    if (title.length == 0 || command.length == 0) {
        return nil;
    }

    NSMenuItem *item = MenuItem(title, @selector(shellPerformCommand:), key, 0);
    item.representedObject = command;
    item.enabled = ![definition[@"disabled"] boolValue];
    app.commandItems[command] = item;
    app.commandDefaults[command] = @(item.enabled);

    NSEventModifierFlags modifiers = NSEventModifierFlagCommand;
    if ([definition[@"shift"] boolValue]) {
        modifiers |= NSEventModifierFlagShift;
    }
    if ([definition[@"alt"] boolValue]) {
        modifiers |= NSEventModifierFlagOption;
    }
    if ([definition[@"control"] boolValue]) {
        modifiers |= NSEventModifierFlagControl;
    }
    item.keyEquivalentModifierMask = modifiers;
    return item;
}

static void BuildMenu(ShellApp *app, NSArray *customFileItems) {
    NSString *appName = [NSProcessInfo processInfo].processName;

    NSMenu *appMenu = [[NSMenu alloc] initWithTitle:appName];
    [appMenu addItem:MenuItem([@"Hide " stringByAppendingString:appName], @selector(hide:), @"h", 0)];
    [appMenu addItem:MenuItem(@"Hide Others", @selector(hideOtherApplications:), @"h", NSEventModifierFlagCommand | NSEventModifierFlagOption)];
    [appMenu addItem:MenuItem(@"Show All", @selector(unhideAllApplications:), @"", 0)];
    [appMenu addItem:[NSMenuItem separatorItem]];
    [appMenu addItem:MenuItem([@"Quit " stringByAppendingString:appName], @selector(terminate:), @"q", 0)];

    NSMenu *fileMenu = [[NSMenu alloc] initWithTitle:@"File"];
    // Custom commands manage their own enabled state. AppKit's default menu
    // validation would otherwise re-enable every item whose target implements
    // shellPerformCommand:, overriding both Disabled and browser state updates.
    fileMenu.autoenablesItems = NO;
    for (id value in customFileItems) {
        if (![value isKindOfClass:[NSDictionary class]]) {
            continue;
        }
        NSDictionary *definition = value;
        if ([definition[@"separator"] boolValue]) {
            [fileMenu addItem:[NSMenuItem separatorItem]];
            continue;
        }
        NSMenuItem *item = CommandMenuItem(app, definition);
        if (item != nil) {
            [fileMenu addItem:item];
        }
    }
    [fileMenu addItem:MenuItem(@"Close Window", @selector(performClose:), @"W", 0)];

    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    [editMenu addItem:MenuItem(@"Undo", @selector(undo:), @"z", 0)];
    [editMenu addItem:MenuItem(@"Redo", @selector(redo:), @"Z", 0)];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItem:MenuItem(@"Cut", @selector(cut:), @"x", 0)];
    [editMenu addItem:MenuItem(@"Copy", @selector(copy:), @"c", 0)];
    [editMenu addItem:MenuItem(@"Paste", @selector(paste:), @"v", 0)];
    [editMenu addItem:MenuItem(@"Select All", @selector(selectAll:), @"a", 0)];

    NSMenu *viewMenu = [[NSMenu alloc] initWithTitle:@"View"];
    [viewMenu addItem:MenuItem(@"Reload", @selector(shellReload:), @"r", 0)];
    [viewMenu addItem:[NSMenuItem separatorItem]];
    [viewMenu addItem:MenuItem(@"Actual Size", @selector(shellActualSize:), @"0", 0)];
    [viewMenu addItem:MenuItem(@"Zoom In", @selector(shellZoomIn:), @"+", 0)];
    [viewMenu addItem:MenuItem(@"Zoom Out", @selector(shellZoomOut:), @"-", 0)];
    [viewMenu addItem:[NSMenuItem separatorItem]];
    [viewMenu addItem:MenuItem(@"Enter Full Screen", @selector(toggleFullScreen:), @"f", NSEventModifierFlagCommand | NSEventModifierFlagControl)];

    NSMenu *windowMenu = [[NSMenu alloc] initWithTitle:@"Window"];
    [windowMenu addItem:MenuItem(@"Minimize", @selector(performMiniaturize:), @"m", 0)];
    [windowMenu addItem:MenuItem(@"Zoom", @selector(performZoom:), @"", 0)];

    NSMenu *menubar = [NSMenu new];

    for (NSMenu *menu in @[ appMenu, fileMenu, editMenu, viewMenu, windowMenu ]) {
        NSMenuItem *item = [NSMenuItem new];
        item.submenu = menu;
        [menubar addItem:item];
    }

    NSApp.mainMenu = menubar;
    NSApp.windowsMenu = windowMenu;
}

void ShellPickPaths(const char *title, const char *name, const char *extensions,
                    bool folder, bool multiple, bool save, uintptr_t ctx) {
    NSString *message = [NSString stringWithUTF8String:title];
    NSString *suggestion = [NSString stringWithUTF8String:name];
    NSString *suffixes = [NSString stringWithUTF8String:extensions];

    dispatch_async(dispatch_get_main_queue(), ^{
        if (gApp.shutdownStarted) {
            shellPickedPath(NULL, ctx);
            return;
        }
        NSSavePanel *panel;
        if (save) {
            panel = [NSSavePanel savePanel];
            if (suggestion.length) panel.nameFieldStringValue = suggestion;
        } else {
            NSOpenPanel *open = [NSOpenPanel openPanel];
            open.canChooseFiles = !folder;
            open.canChooseDirectories = folder;
            open.canCreateDirectories = folder;
            open.allowsMultipleSelection = multiple;
            panel = open;
        }
        if (message.length) panel.message = message;
        NSMutableArray<UTType *> *types = [NSMutableArray array];
        for (NSString *ext in [suffixes componentsSeparatedByString:@","]) {
            if (!ext.length) continue;
            UTType *type = [UTType typeWithFilenameExtension:ext];
            if (type) [types addObject:type];
        }
        if (types.count) panel.allowedContentTypes = types;

        void (^finish)(NSModalResponse) = ^(NSModalResponse response) {
            if (response == NSModalResponseOK) {
                NSArray<NSURL *> *urls = save ? @[panel.URL] : ((NSOpenPanel *)panel).URLs;
                for (NSURL *url in urls) shellPickedPath(url.fileSystemRepresentation, ctx);
            }
            shellPickedPath(NULL, ctx);
        };
        NSWindow *window = gApp.activeWindow.window;
        if (window) {
            [panel beginSheetModalForWindow:window completionHandler:finish];
        } else {
            finish([panel runModal]);
        }
    });
}

void ShellMessage(const char *title, const char *message, bool confirm, uintptr_t ctx) {
    NSString *heading = [NSString stringWithUTF8String:title];
    NSString *body = [NSString stringWithUTF8String:message];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gApp.shutdownStarted) {
            shellMessageDone(false, ctx);
            return;
        }
        NSAlert *alert = [NSAlert new];
        alert.messageText = heading ?: @"";
        alert.informativeText = body ?: @"";
        [alert addButtonWithTitle:@"OK"];
        if (confirm) [alert addButtonWithTitle:@"Cancel"];
        void (^finish)(NSModalResponse) = ^(NSModalResponse response) {
            shellMessageDone(response == NSAlertFirstButtonReturn, ctx);
        };
        NSWindow *window = gApp.activeWindow.window;
        if (window) {
            [alert beginSheetModalForWindow:window completionHandler:finish];
        } else {
            finish([alert runModal]);
        }
    });
}

void ShellScheduleNewWindows(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        shellDrainWindowRequests(0);
    });
}

// ShellAdoptHooks gives a window that just opened the Go side's hooks: its
// renderer gets the web view before the page loads.
static void ShellAdoptHooks(ShellWindow *window, uintptr_t hooks) {
    if (window == nil || hooks == 0) {
        return;
    }
    window.hooks = hooks;
    shellAttachRenderer(hooks, (__bridge void *)window.webView);
}

// Called on the main thread while draining window requests. The window
// takes the hooks when it opens.
int ShellOpenWindow(const char *url, uintptr_t hooks, bool auxiliary) {
    NSString *address = [NSString stringWithUTF8String:url];
    NSURL *target = address ? [NSURL URLWithString:address] : nil;

    if (gApp.shutdownStarted || target == nil || ![gApp isAppURL:target]) {
        return 0;
    }
    ShellWindow *window = [gApp openWindowWithURL:target];
    window.auxiliary = auxiliary;
    ShellAdoptHooks(window, hooks);
    return window != nil;
}

// ShellMenuChoice records the item the user picks in a context menu.
@interface ShellMenuChoice : NSObject
@property(copy) NSString *command;
@end

@implementation ShellMenuChoice
- (void)choose:(NSMenuItem *)item {
    self.command = item.representedObject;
}
@end

// ShellContextMenu pops up a menu at the mouse pointer, in the window
// beneath it, as Electron's Menu.popup does, and reports the chosen item's
// command (NULL when dismissed).
void ShellContextMenu(const char *items, uintptr_t ctx) {
    NSData *data = [[NSString stringWithUTF8String:items] dataUsingEncoding:NSUTF8StringEncoding];
    dispatch_async(dispatch_get_main_queue(), ^{
        id parsed = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
        if (gApp.shutdownStarted || ![parsed isKindOfClass:[NSArray class]]) {
            shellContextMenuDone(NULL, ctx);
            return;
        }

        ShellMenuChoice *choice = [ShellMenuChoice new];
        NSMenu *menu = [[NSMenu alloc] initWithTitle:@""];
        menu.autoenablesItems = NO;
        for (id value in parsed) {
            if (![value isKindOfClass:[NSDictionary class]]) {
                continue;
            }
            NSDictionary *definition = value;
            if ([definition[@"separator"] boolValue]) {
                [menu addItem:[NSMenuItem separatorItem]];
                continue;
            }
            NSString *title = definition[@"title"];
            NSString *command = definition[@"command"];
            if (![title isKindOfClass:[NSString class]] || ![command isKindOfClass:[NSString class]]) {
                continue;
            }
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:@selector(choose:) keyEquivalent:@""];
            item.target = choice;
            item.representedObject = command;
            item.enabled = ![definition[@"disabled"] boolValue];
            [menu addItem:item];
        }

        // Anchored to the web view under the pointer, the menu takes its
        // window's appearance; elsewhere it opens in screen coordinates.
        NSPoint location = [NSEvent mouseLocation];
        NSInteger number = [NSWindow windowNumberAtPoint:location belowWindowWithWindowNumber:0];
        ShellWindow *under = [gApp windowFor:[NSApp windowWithWindowNumber:number]];
        NSView *view = under.webView;
        if (view != nil) {
            location = [view convertPoint:[under.window convertPointFromScreen:location] fromView:nil];
        }
        BOOL picked = [menu popUpMenuPositioningItem:nil atLocation:location inView:view];

        // The item's action arrives as tracking ends; should it come later,
        // it is queued ahead of this report.
        void (^report)(void) = ^{
            shellContextMenuDone(choice.command.UTF8String, ctx);
        };
        if (picked && choice.command == nil) {
            dispatch_async(dispatch_get_main_queue(), report);
        } else {
            report();
        }
    });
}

// Called on the main thread while draining window requests.
int ShellShowWindow(const char *url) {
    NSString *address = [NSString stringWithUTF8String:url];
    NSURL *target = address ? [NSURL URLWithString:address] : nil;

    if (gApp.shutdownStarted || target == nil || ![gApp isAppURL:target]) {
        return 0;
    }
    [gApp showWindowWithURL:target];
    return 1;
}

void ShellQuit(void) {
    // Not in a block on the main queue: terminate: waits for the shutdown,
    // and the queue would stay blocked all that time.
    [NSApp performSelectorOnMainThread:@selector(terminate:) withObject:nil waitUntilDone:NO];
}

void ShellRun(
    const char *url,
    const char *title,
    int width,
    int height,
    int minWidth,
    int minHeight,
    int debug,
    int microphone,
    int titleBarOverlay,
    int titleBarHeight,
    const char *shellEnvironment,
    const char *fileMenu,
    uintptr_t shutdownContext,
    uintptr_t windowContext,
    const char *trayURL,
    const void *trayIcon,
    int trayIconLength,
    const char *trayTooltip,
    int trayWidth,
    int trayHeight,
    const char *trayEnvironment,
    int hidden,
    int zoomCommands,
    uintptr_t openContext
) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        // Without a window, only the menu bar item shows.
        [NSApp setActivationPolicy:hidden ? NSApplicationActivationPolicyAccessory : NSApplicationActivationPolicyRegular];

        ShellApp *app = [ShellApp new];
        app.baseURL = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
        app.title = [NSString stringWithUTF8String:title];
        app.width = width;
        app.height = height;
        app.minWidth = minWidth;
        app.minHeight = minHeight;
        app.debug = debug ? YES : NO;
        app.microphone = microphone ? YES : NO;
        app.titleBarOverlay = titleBarOverlay ? YES : NO;
        app.titleBarHeight = titleBarHeight;
        app.shellEnvironment = shellEnvironment != NULL ? [NSString stringWithUTF8String:shellEnvironment] : nil;
        app.zoomCommands = zoomCommands ? YES : NO;
        app.windows = [NSMutableArray array];
        app.commandItems = [NSMutableDictionary dictionary];
        app.commandDefaults = [NSMutableDictionary dictionary];
        app.downloads = [NSMapTable weakToStrongObjectsMapTable];
        app.shutdownContext = shutdownContext;
        app.openContext = openContext;

        gApp = app;
        [NSApp setDelegate:app];

        NSArray *customFileItems = @[];
        if (fileMenu != NULL && strlen(fileMenu) > 0) {
            NSData *data = [[NSString stringWithUTF8String:fileMenu]
                dataUsingEncoding:NSUTF8StringEncoding];
            id parsed = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
            if ([parsed isKindOfClass:[NSArray class]]) {
                customFileItems = parsed;
            }
        }
        BuildMenu(app, customFileItems);

        if (trayURL != NULL && trayIcon != NULL && trayIconLength > 0) {
            [app installTrayWithURL:[NSURL URLWithString:[NSString stringWithUTF8String:trayURL]]
                               icon:[NSData dataWithBytes:trayIcon length:trayIconLength]
                            tooltip:[NSString stringWithUTF8String:trayTooltip]
                               size:NSMakeSize(trayWidth, trayHeight)
                        environment:[NSString stringWithUTF8String:trayEnvironment]];
        }

        if (!hidden) {
            ShellWindow *first = [app openWindowWithURL:app.baseURL];
            if (first) {
                ShellAdoptHooks(first, windowContext);
            } else if (windowContext) {
                shellWindowClosed(windowContext);
            }
            [NSApp activateIgnoringOtherApps:YES];
        }

        [NSApp run];

        // The run loop was stopped by applicationShouldTerminate: — take the
        // windows down before control returns to Go.
        for (ShellWindow *window in [app.windows copy]) {
            if (!window.closed) {
                [window.window close];
            }
        }
        [app.windows removeAllObjects];
        [app closeTray];
        if (app.trayView != nil) {
            [app.trayView.webView.configuration.userContentController removeAllScriptMessageHandlers];
            [app.trayPanel close];
        }
        if (app.statusItem != nil) {
            [NSStatusBar.systemStatusBar removeStatusItem:app.statusItem];
        }
        NSApp.delegate = nil;
        gApp = nil;
    }
}
