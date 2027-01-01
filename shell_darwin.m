#import "shell_app_darwin.h"
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

#include <stdint.h>
#include <string.h>

extern void shellPickedPath(const char *path, uintptr_t ctx);
extern void shellMessageDone(bool ok, uintptr_t ctx);
extern void shellWindowClosed(uintptr_t ctx);
extern void shellOpenURLs(uintptr_t app, uintptr_t window, const char *urls);
extern void shellContextMenuDone(const char *command, uintptr_t ctx);
extern void shellShutdown(uintptr_t ctx);
extern void shellDidFinishLaunching(void);
extern void shellDisplaysChanged(void);
extern bool shellTrayClick(bool right);
extern void shellTrayCommand(const char *command);
extern void shellDrainMain(int stopping);

extern bool shellOpenAppWindow(bool initial);
void *ShellTitleContext = &ShellTitleContext;

// The application delegate lives for the whole run: NSApp.delegate is weak.
static ShellApp *gApp;

ShellApp *ShellCurrentApp(void) { return gApp; }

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

// A page has no way to drag out a real file in WebKit. This view adds the one
// that the page named in dragstart to the drag that WebKit begins.
@interface ShellWebView : WKWebView
@property(copy) NSString *draggedFile;
@property BOOL dragStays; // its image does not slide back if nothing takes it
@end

@implementation ShellWebView

- (void)addDraggedFileTo:(NSPasteboard *)pasteboard {
    NSString *path = self.draggedFile;
    self.draggedFile = nil;
    if (!path.isAbsolutePath) return;
    [pasteboard addTypes:@[NSPasteboardTypeFileURL] owner:nil];
    [pasteboard setString:[NSURL fileURLWithPath:path].absoluteString forType:NSPasteboardTypeFileURL];
}

// WebKit fills the pasteboard again once the session has begun.
- (void)addDraggedFileToSession {
    dispatch_async(dispatch_get_main_queue(), ^{
        [self addDraggedFileTo:[NSPasteboard pasteboardWithName:NSPasteboardNameDrag]];
    });
}

- (NSDraggingSession *)prepare:(NSDraggingSession *)session {
    if (self.dragStays) session.animatesToStartingPositionsOnCancelOrFail = NO;
    return session;
}

- (NSDraggingSession *)beginDraggingSessionWithItems:(NSArray<NSDraggingItem *> *)items
                                               event:(NSEvent *)event
                                              source:(id<NSDraggingSource>)source {
    [self addDraggedFileToSession];
    return [self prepare:[super beginDraggingSessionWithItems:items event:event source:source]];
}

#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 270000
- (NSDraggingSession *)beginDraggingSessionWithItems:(NSArray<NSDraggingItem *> *)items
                                             gesture:(NSGestureRecognizer *)gesture
                                              source:(id<NSDraggingSource>)source API_AVAILABLE(macos(27.0)) {
    [self addDraggedFileToSession];
    return [self prepare:[super beginDraggingSessionWithItems:items gesture:gesture source:source]];
}
#endif

// WebKit of macOS 26 still begins its drags here, with the pasteboard filled.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
#pragma clang diagnostic ignored "-Wdeprecated-implementations"
- (void)dragImage:(NSImage *)image
               at:(NSPoint)point
           offset:(NSSize)offset
            event:(NSEvent *)event
       pasteboard:(NSPasteboard *)pasteboard
           source:(id)source
        slideBack:(BOOL)slideBack {
    [self addDraggedFileTo:pasteboard];
    [super dragImage:image at:point offset:offset event:event pasteboard:pasteboard source:source slideBack:slideBack && !self.dragStays];
}
#pragma clang diagnostic pop

@end

@implementation ShellWindow

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
    if (self.closed) return;
    if ([message.name isEqualToString:@"shellConsole"]) {
        [self receiveConsoleMessage:message];
        return;
    }
    if ([message.name isEqualToString:@"shellTitleBar"]) {
        [self publishTitleBarMetrics];
        return;
    }

    if ([message.name isEqualToString:@"shellDrag"]) {
        // Embedded frames can reach the handler too, but may not name files.
        NSDictionary *drag = message.body;
        if (message.frameInfo.mainFrame && [drag isKindOfClass:[NSDictionary class]]) {
            ShellWebView *view = (ShellWebView *)self.webView;
            id file = drag[@"file"], stays = drag[@"stays"];
            view.draggedFile = [file isKindOfClass:[NSString class]] ? file : nil;
            view.dragStays = [stays isKindOfClass:[NSNumber class]] && [stays boolValue];
        }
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
    if (!self.overlay || self.closed) {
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
    if (self.external || command.length == 0) {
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
    if (self.app.zoomCommands && !self.external) {
        [self dispatchCommand:@"zoom-in"];
        return;
    }
    self.webView.pageZoom = MIN(self.webView.pageZoom * 1.1, 3.0);
}

- (void)shellZoomOut:(id)sender {
    if (self.app.zoomCommands && !self.external) {
        [self dispatchCommand:@"zoom-out"];
        return;
    }
    self.webView.pageZoom = MAX(self.webView.pageZoom / 1.1, 0.5);
}

- (void)shellActualSize:(id)sender {
    if (self.app.zoomCommands && !self.external) {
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
    if (self.focusEvents && self.hooks) shellFocusChanged(self.hooks, true);
}

- (void)windowDidResignKey:(NSNotification *)notification {
    if (self.focusEvents && self.hooks) shellFocusChanged(self.hooks, false);
}

- (BOOL)windowShouldClose:(NSWindow *)sender {
    if (!self.hideOnClose || self.app.shutdownStarted) return YES;
    [sender orderOut:nil];
    [self updateMouseHandling];
    return NO;
}

- (void)windowDidMove:(NSNotification *)notification {
    if (self.keepInWorkArea && !self.settingFrame && NSEvent.pressedMouseButtons) {
        [self keepInsideWorkArea];
    }
}

- (void)windowWillEnterFullScreen:(NSNotification *)notification {
    self.restoreFrame = self.window.frame;
}

- (void)windowDidExitFullScreen:(NSNotification *)notification {
    [self restoreBounds];
}

- (void)windowDidFailToEnterFullScreen:(NSWindow *)window {
    [self restoreBounds];
}

- (void)restoreBounds {
    if (self.restoreChanged) [self.window setFrame:self.restoreFrame display:YES];
    self.restoreChanged = NO;
    self.restoreFrame = NSZeroRect;
}

- (void)windowWillClose:(NSNotification *)notification {
    if (self.closed) {
        return;
    }
    self.closed = YES;
    [self.mouseTimer invalidate];
    self.mouseTimer = nil;
    [self.responseTimer invalidate];
    self.responseTimer = nil;
    [self clearBadge];
    if (self.hooks) {
        shellWindowClosed(self.hooks);
        self.hooks = 0;
    }

    [self.webView removeObserver:self forKeyPath:@"title" context:ShellTitleContext];
    self.webView.navigationDelegate = nil;
    self.webView.UIDelegate = nil;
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

    if (self.ownTitle || self.external) return;
    NSString *title = self.webView.title;
    self.window.title = title.length > 0 ? title : self.app.title;
}

#pragma mark - Navigation

static NSInteger EffectivePort(NSURL *url) {
    if (url.port) return url.port.integerValue;
    if ([url.scheme.lowercaseString isEqual:@"http"]) return 80;
    if ([url.scheme.lowercaseString isEqual:@"https"]) return 443;
    return 0;
}

static BOOL SameOrigin(NSURL *base, NSURL *url) {
    return [base.scheme.lowercaseString isEqual:url.scheme.lowercaseString] &&
           [base.host.lowercaseString isEqual:url.host.lowercaseString] &&
           EffectivePort(base) == EffectivePort(url);
}

- (BOOL)allowsURL:(NSURL *)url {
    if (!self.external) return [self.app isAppURL:url];
    // loadHTMLString:baseURL:nil is used only for the shell's status pages.
    if (!self.externalURL) return [url.absoluteString isEqual:@"about:blank"];
    if ([url.scheme isEqual:@"blob"]) {
        url = [NSURL URLWithString:[url.absoluteString substringFromIndex:5]];
    }
    return !url.user && !url.password && SameOrigin(self.externalURL, url);
}

- (void)openOutside:(NSURL *)url {
    // Embedded sites may open ordinary web links, never arbitrary OS handlers.
    if (self.external && (!url.host.length || url.user || url.password ||
        ![@[@"http", @"https"] containsObject:url.scheme.lowercaseString])) return;
    [NSWorkspace.sharedWorkspace openURL:url];
}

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

    if ([self allowsURL:url]) {
        [webView loadRequest:navigationAction.request];
    } else {
        [self openOutside:url];
    }

    return nil;
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationAction:(WKNavigationAction *)navigationAction
                    decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    // Anchors with a download attribute (including blob: URLs built by the
    // page) become WKDownloads instead of navigations.
    if (navigationAction.shouldPerformDownload && !self.external) {
        decisionHandler(WKNavigationActionPolicyDownload);
        return;
    }

    NSURL *url = navigationAction.request.URL;
    BOOL isMainFrame = navigationAction.targetFrame != nil && navigationAction.targetFrame.mainFrame;

    // Cover redirects and JS-driven navigations (navigationType Other), not
    // just clicked links: any of them leaving the app's origin would otherwise
    // take over the window with no toolbar or way back.
    if (url != nil && isMainFrame && ![self allowsURL:url]) {
        [self openOutside:url];
        decisionHandler(WKNavigationActionPolicyCancel);
        return;
    }

    decisionHandler(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationResponse:(WKNavigationResponse *)navigationResponse
                      decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
    if (self.external && navigationResponse.forMainFrame && ![self allowsURL:navigationResponse.response.URL]) {
        [self openOutside:navigationResponse.response.URL];
        decisionHandler(WKNavigationResponsePolicyCancel);
        return;
    }
    // Server responses the web view cannot render (archives, binaries, ...)
    // and explicit attachments (Content-Disposition) become downloads instead
    // of dead navigations.
    BOOL attachment = NO;

    if ([navigationResponse.response isKindOfClass:[NSHTTPURLResponse class]]) {
        NSString *disposition = ((NSHTTPURLResponse *)navigationResponse.response).allHeaderFields[@"Content-Disposition"];
        attachment = [disposition.lowercaseString hasPrefix:@"attachment"];
    }

    if (navigationResponse.forMainFrame && (attachment || !navigationResponse.canShowMIMEType)) {
        decisionHandler(self.external ? WKNavigationResponsePolicyCancel : WKNavigationResponsePolicyDownload);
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
    NSInteger port = origin.port ?: ([origin.protocol isEqual:@"https"] ? 443 : 80);
    BOOL appOrigin = [origin.protocol.lowercaseString isEqual:base.scheme.lowercaseString] &&
                     [origin.host.lowercaseString isEqual:base.host.lowercaseString] &&
                     port == EffectivePort(base);
    BOOL allowed = !self.external && self.microphone && type == WKMediaCaptureTypeMicrophone && frame.isMainFrame && appOrigin;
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

- (void)applicationDidChangeScreenParameters:(NSNotification *)notification {
    if (!self.shutdownStarted) shellDisplaysChanged();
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
    if (self.statusItem != nil) return NO;
    for (ShellWindow *window in self.windows) {
        if (!window.closed) return NO;
    }
    return YES;
}

// Reopening from Finder, Spotlight or the Dock restores a hidden main window.
// A tray app can also reopen after its last window was destroyed.
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)visible {
    if (self.shutdownStarted) return YES;
    ShellWindow *front = [self ordinaryWindowForLinks:YES];
    if ((front.hideOnClose && !front.window.visible && !front.window.miniaturized) ||
        (self.statusItem && !visible)) {
        if (front) [front present:YES];
        else shellOpenAppWindow(false);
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
    shellDrainMain(1);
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
    return SameOrigin(self.baseURL, url);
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

- (void)shellCloseWindow:(id)sender {
    [NSApp sendAction:@selector(performClose:) to:nil from:sender];
}

- (void)shellCloseAll:(id)sender {
    // Use the same delegate path as the red close button, including HideOnClose.
    for (ShellWindow *window in self.windows.copy) {
        if (!window.closed && !window.auxiliary && !window.floating) {
            [window.window performClose:sender];
        }
    }
}

- (BOOL)commandEnabled:(NSString *)command forWindow:(ShellWindow *)window {
    NSNumber *enabled = window.commandStates[command] ?: self.commandDefaults[command];
    return window != nil && !window.external && enabled.boolValue;
}

// Leave the application menu's built-in Hide and Quit actions under AppKit's
// automatic validation while honoring the page's state for custom items.
- (BOOL)validateMenuItem:(NSMenuItem *)item {
    return item.action != @selector(shellPerformCommand:) ||
        [self commandEnabled:item.representedObject forWindow:self.activeWindow];
}

- (void)showCommandStatesOf:(ShellWindow *)window {
    [self.commandItems enumerateKeysAndObjectsUsingBlock:^(NSString *command, NSMenuItem *item, BOOL *stop) {
        item.enabled = [self commandEnabled:command forWindow:window];
    }];
}

// webViewFor: creates the web view of a window or the tray panel: the
// controller answers its dialogs and navigations and receives command states.
- (WKWebView *)webViewFor:(ShellWindow *)controller frame:(NSRect)frame environment:(NSString *)environment {
    WKWebViewConfiguration *configuration = [WKWebViewConfiguration new];

    if (controller.external) {
        configuration.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
    }
    configuration.preferences.elementFullscreenEnabled = YES;
    if (self.debug) {
        [configuration.preferences setValue:@YES forKey:@"developerExtrasEnabled"];
    }

    WKWebView *webView = [[ShellWebView alloc] initWithFrame:frame configuration:configuration];

    // Match the initial page and overscroll area to the host, including
    // the clear background of a floating window or tray panel.
    webView.underPageBackgroundColor = controller.window.backgroundColor;
    @try {
        [webView setValue:@NO forKey:@"drawsBackground"];
    } @catch (NSException *exception) {
    }

    webView.inspectable = self.debug;

    controller.webView = webView;
    controller.commandStates = [NSMutableDictionary dictionary];
    webView.UIDelegate = controller;
    webView.navigationDelegate = controller;
    if (controller.external) return webView;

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
    // Report every drag, so that the file of a canceled one is forgotten.
    NSString *dragScript = @"window.addEventListener('dragstart',(event)=>{"
        "const data=event.defaultPrevented?null:event.dataTransfer;"
        "window.webkit.messageHandlers.shellDrag.postMessage({file:data?.getData('application/x-shell-file')||'',"
        "stays:!!data?.types.includes('application/x-shell-tear-off')});"
    "});";
    [userContent addScriptMessageHandler:controller name:@"shellDrag"];
    [userContent addUserScript:[[WKUserScript alloc]
        initWithSource:dragScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart
        forMainFrameOnly:YES]];
    [userContent addScriptMessageHandler:controller name:@"shellCommandState"];
    [userContent addUserScript:[[WKUserScript alloc]
        initWithSource:commandStateScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart
        forMainFrameOnly:YES]];

    return webView;
}

// Floating windows are positioned by the app. An auxiliary window may
// influence cascading but never receives ShowWindow or OS links.
- (ShellWindow *)ordinaryWindowForLinks:(BOOL)links {
    ShellWindow *active = self.activeWindow;
    if (active && !active.floating && (!links || !active.auxiliary)) return active;
    for (ShellWindow *w in self.windows.reverseObjectEnumerator) {
        if (!w.closed && !w.floating && (!links || !w.auxiliary)) return w;
    }
    return nil;
}

- (ShellWindow *)referenceWindow {
    return [self ordinaryWindowForLinks:NO];
}

- (ShellWindow *)raiseMainWindow {
    ShellWindow *front = [self ordinaryWindowForLinks:YES];
    [front present:YES];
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

- (void)installTrayWithIcon:(NSData *)iconData tooltip:(NSString *)tooltip {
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
    button.action = @selector(handleTrayAction:);
    // Like a menu, open on mouse down.
    [button sendActionOn:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown];
}

- (void)prepareTrayWithURL:(NSURL *)url size:(NSSize)size environment:(NSString *)environment {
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
    controller.microphone = self.microphone;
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

- (void)trayCommand:(NSMenuItem *)item {
    if (!self.shutdownStarted) shellTrayCommand([item.representedObject UTF8String]);
}

- (void)handleTrayAction:(id)sender {
    NSEvent *event = NSApp.currentEvent;
    BOOL context = event.type == NSEventTypeRightMouseDown ||
                   (event.type == NSEventTypeLeftMouseDown && (event.modifierFlags & NSEventModifierFlagControl));
    [self handleTrayClick:context];
}

- (void)handleTrayClick:(BOOL)context {
    if (self.shutdownStarted) return;
    if (context && self.trayMenu.numberOfItems) {
        [self closeTray];
        NSStatusBarButton *button = self.statusItem.button;
        CGFloat y = button.flipped ? NSMaxY(button.bounds) : NSMinY(button.bounds);
        button.highlighted = YES;
        [self.trayMenu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, y) inView:button];
        button.highlighted = NO;
    } else if (!shellTrayClick(context)) {
        [self toggleTrayPopover];
    }
}

- (BOOL)toggleTrayPopover {
    if (self.shutdownStarted || self.statusItem == nil) return NO;
    if (self.prepareTrayPopover != nil) {
        self.prepareTrayPopover(self);
        self.prepareTrayPopover = nil;
    }
    if (self.trayPanel.visible) {
        [self closeTray];
    } else {
        [self openTray];
    }
    return YES;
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

// SetSymbol gives an item the icon that the application wants for it. macOS 27
// hides the images of menus unless an item asks for its own. The property is
// set by its name, for SDKs that do not have it yet.
static void SetSymbol(NSMenuItem *item, id name) {
    if (![name isKindOfClass:[NSString class]] || ![name length]) {
        return;
    }
    item.image = [NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
    if ([item respondsToSelector:NSSelectorFromString(@"setPreferredImageVisibility:")]) {
        [item setValue:@1 forKey:@"preferredImageVisibility"]; // NSMenuItemImageVisibilityVisible
    }
}

// ShellMenuItem is a command of the shell itself, with an icon. AppKit only
// gives one to the items with an action that it knows. As with those, the
// system decides whether it shows.
static NSMenuItem *ShellMenuItem(NSString *title, SEL action, NSString *key, NSEventModifierFlags modifiers, NSString *symbol) {
    NSMenuItem *item = MenuItem(title, action, key, modifiers);
    item.image = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:nil];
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
    SetSymbol(item, definition[@"symbol"]);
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

static void AddCommands(ShellApp *app, NSMenu *menu, NSArray *definitions) {
    for (id value in definitions) {
        if (![value isKindOfClass:[NSDictionary class]]) {
            continue;
        }
        NSDictionary *definition = value;
        if ([definition[@"separator"] boolValue]) {
            [menu addItem:[NSMenuItem separatorItem]];
            continue;
        }
        NSMenuItem *item = CommandMenuItem(app, definition);
        if (item != nil) {
            if (menu.autoenablesItems) item.target = app;
            [menu addItem:item];
        }
    }
}

static void BuildMenu(ShellApp *app, NSArray *customAppItems, NSArray *customFileItems, BOOL closeCommands) {
    NSString *appName = [NSProcessInfo processInfo].processName;

    NSMenu *appMenu = [[NSMenu alloc] initWithTitle:appName];
    AddCommands(app, appMenu, customAppItems);
    if (appMenu.numberOfItems && !appMenu.itemArray.lastObject.isSeparatorItem) {
        [appMenu addItem:[NSMenuItem separatorItem]];
    }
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
    AddCommands(app, fileMenu, customFileItems);
    if (closeCommands) {
        // AppKit inserts an Option-only Close All next to performClose:.
        // Forward that action so the two commands always appear separately.
        NSMenuItem *close = ShellMenuItem(@"Close Window", @selector(shellCloseWindow:), @"W", 0, @"xmark");
        close.target = app;
        [fileMenu addItem:close];
        NSMenuItem *closeAll = ShellMenuItem(@"Close All", @selector(shellCloseAll:), @"w",
            NSEventModifierFlagCommand | NSEventModifierFlagOption, @"xmark.rectangle");
        closeAll.target = app;
        [fileMenu addItem:closeAll];
    } else {
        [fileMenu addItem:MenuItem(@"Close Window", @selector(performClose:), @"W", 0)];
    }

    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    [editMenu addItem:MenuItem(@"Undo", @selector(undo:), @"z", 0)];
    [editMenu addItem:MenuItem(@"Redo", @selector(redo:), @"Z", 0)];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItem:MenuItem(@"Cut", @selector(cut:), @"x", 0)];
    [editMenu addItem:MenuItem(@"Copy", @selector(copy:), @"c", 0)];
    [editMenu addItem:MenuItem(@"Paste", @selector(paste:), @"v", 0)];
    [editMenu addItem:MenuItem(@"Select All", @selector(selectAll:), @"a", 0)];

    NSMenu *viewMenu = [[NSMenu alloc] initWithTitle:@"View"];
    [viewMenu addItem:ShellMenuItem(@"Reload", @selector(shellReload:), @"r", 0, @"arrow.clockwise")];
    [viewMenu addItem:[NSMenuItem separatorItem]];
    [viewMenu addItem:ShellMenuItem(@"Actual Size", @selector(shellActualSize:), @"0", 0, @"1.magnifyingglass")];
    [viewMenu addItem:ShellMenuItem(@"Zoom In", @selector(shellZoomIn:), @"+", 0, @"plus.magnifyingglass")];
    [viewMenu addItem:ShellMenuItem(@"Zoom Out", @selector(shellZoomOut:), @"-", 0, @"minus.magnifyingglass")];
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

void ShellScheduleMain(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        shellDrainMain(0);
    });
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

static NSMenu *PopupMenu(NSArray *definitions, id target, SEL action) {
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@""];
    menu.autoenablesItems = NO;
    for (id value in definitions) {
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
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:action keyEquivalent:@""];
        item.target = target;
        item.representedObject = command;
        item.enabled = ![definition[@"disabled"] boolValue];
        SetSymbol(item, definition[@"symbol"]);
        [menu addItem:item];
    }

    return menu;
}

static NSArray *MenuDefinitions(const char *json) {
    NSData *data = [@(json) dataUsingEncoding:NSUTF8StringEncoding];
    id items = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    return [items isKindOfClass:NSArray.class] ? items : @[];
}

void ShellSetTrayMenu(const char *items) {
    gApp.trayMenu = PopupMenu(MenuDefinitions(items), gApp, @selector(trayCommand:));
}

bool ShellToggleTrayPopover(void) {
    return [gApp toggleTrayPopover];
}

// ShellContextMenu pops up a menu at the mouse pointer, in the window
// beneath it, as Electron's Menu.popup does, and reports the chosen item's
// command (NULL when dismissed).
void ShellContextMenu(const char *items, uintptr_t ctx) {
    NSArray *parsed = MenuDefinitions(items);
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gApp.shutdownStarted || !parsed.count) {
            shellContextMenuDone(NULL, ctx);
            return;
        }

        ShellMenuChoice *choice = [ShellMenuChoice new];
        NSMenu *menu = PopupMenu(parsed, choice, @selector(choose:));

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

bool ShellRaiseMainWindow(void) {
    return !gApp.shutdownStarted && [gApp raiseMainWindow] != nil;
}

void ShellQuit(void) {
    // Not in a block on the main queue: terminate: waits for the shutdown,
    // and the queue would stay blocked all that time.
    [NSApp performSelectorOnMainThread:@selector(terminate:) withObject:nil waitUntilDone:NO];
}

bool ShellRun(const ShellAppOptions *o) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:o->hidden ? NSApplicationActivationPolicyAccessory : NSApplicationActivationPolicyRegular];

        ShellApp *app = [ShellApp new];
        app.baseURL = [NSURL URLWithString:@(o->url)];
        if (!app.baseURL) return false;
        app.title = @(o->title);
        app.debug = o->debug;
        app.microphone = o->microphone;
        app.titleBarHeight = o->titleBarHeight;
        app.shellEnvironment = @(o->environment);
        app.zoomCommands = o->zoomCommands;
        app.windows = [NSMutableArray array];
        app.commandItems = [NSMutableDictionary dictionary];
        app.commandDefaults = [NSMutableDictionary dictionary];
        app.downloads = [NSMapTable weakToStrongObjectsMapTable];
        app.shutdownContext = o->shutdownContext;
        app.openContext = o->openContext;

        gApp = app;
        NSApp.delegate = app;
        BuildMenu(app, MenuDefinitions(o->appMenu), MenuDefinitions(o->fileMenu), o->closeCommands);

        // Start loading the visible page before the hidden tray web view.
        bool ok = o->hidden || shellOpenAppWindow(true);
        if (ok && o->trayIconLength > 0) {
            ShellSetTrayMenu(o->trayMenu);
            [app installTrayWithIcon:[NSData dataWithBytes:o->trayIcon length:o->trayIconLength]
                             tooltip:@(o->trayTooltip)];
            ok = app.statusItem != nil;
            if (ok) {
                NSURL *url = [NSURL URLWithString:@(o->trayURL)];
                NSSize size = NSMakeSize(o->trayWidth, o->trayHeight);
                NSString *environment = @(o->trayEnvironment);
                if (o->preloadTrayPopover) {
                    [app prepareTrayWithURL:url size:size environment:environment];
                } else {
                    app.prepareTrayPopover = ^(ShellApp *owner) {
                        [owner prepareTrayWithURL:url size:size environment:environment];
                    };
                }
            }
        }

        if (ok && !o->hidden) [NSApp activateIgnoringOtherApps:YES];
        if (o->systemEvents) [app observeSystemEvents];
        if (ok) [NSApp run];
        if (o->systemEvents) [app stopSystemEvents];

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
        return ok;
    }
}
