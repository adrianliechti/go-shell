#import "shell_app_darwin.h"

// Desktop geometry uses AppKit points measured from the primary screen's
// top left. AppKit itself measures from its bottom left.
static CGFloat ScreenTop(void) {
    return NSMaxY(NSScreen.screens.firstObject.frame);
}

ShellFrame ShellScreenFrame(NSRect r) {
    return (ShellFrame){ lround(NSMinX(r)), lround(ScreenTop() - NSMaxY(r)),
                         lround(NSWidth(r)), lround(NSHeight(r)) };
}

static NSRect CocoaFrame(ShellFrame f) {
    return NSMakeRect(f.x, ScreenTop() - f.y - f.height, f.width, f.height);
}

// Borderless document windows should still accept keyboard input. AppKit
// requires a nonactivating panel to leave another app's focus untouched.
@interface ShellDocumentWindow : NSWindow
@end

@implementation ShellDocumentWindow
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return YES; }
- (void)zoom:(id)sender {
    ShellWindow *owner = (ShellWindow *)self.delegate;
    NSRect before = self.frame;
    [super zoom:sender];
    if (self.zoomed) {
        owner.restoreFrame = before;
    } else {
        [owner restoreBounds];
    }
}
@end

@interface ShellPassivePanel : NSPanel
@end

@implementation ShellPassivePanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

static NSWindow *NewWindow(const ShellWindowOptions *o) {
    NSWindowStyleMask style = NSWindowStyleMaskBorderless;
    if (!o->frameless) {
        style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable;
        if (!o->fixed) style |= NSWindowStyleMaskResizable;
        // Include this before restoring placement so that the title bar
        // doesn't shrink the content on every launch.
        if (o->overlay) style |= NSWindowStyleMaskFullSizeContentView;
    }
    if (o->noActivate) style |= NSWindowStyleMaskNonactivatingPanel;

    Class cls = o->noActivate ? ShellPassivePanel.class : ShellDocumentWindow.class;
    NSWindow *window = [[cls alloc] initWithContentRect:NSMakeRect(0, 0, o->width, o->height)
                                             styleMask:style backing:NSBackingStoreBuffered defer:NO];
    window.releasedWhenClosed = NO;
    window.title = @(o->title);
    window.tabbingMode = NSWindowTabbingModeDisallowed;
    if (o->transparent) {
        window.backgroundColor = NSColor.clearColor;
        window.opaque = NO;
        window.hasShadow = NO;
    } else if (o->background) {
        uint32_t rgb = o->background;
        window.backgroundColor = [NSColor colorWithSRGBRed:((rgb >> 16) & 255) / 255.0
                                                    green:((rgb >> 8) & 255) / 255.0
                                                     blue:(rgb & 255) / 255.0 alpha:1.0];
    } else {
        window.backgroundColor = NSColor.windowBackgroundColor;
    }
    if (o->noActivate) window.hidesOnDeactivate = NO;
    if (o->alwaysOnTop) window.level = NSFloatingWindowLevel;
    if (o->skipTaskbar) {
        window.excludedFromWindowsMenu = YES;
        window.collectionBehavior = NSWindowCollectionBehaviorTransient | NSWindowCollectionBehaviorIgnoresCycle;
    }

    NSSize minimum = window.minSize, maximum = window.maxSize;
    if (o->minWidth > 0) minimum.width = o->minWidth;
    if (o->minHeight > 0) minimum.height = o->minHeight;
    if (o->maxWidth > 0) maximum.width = o->maxWidth;
    if (o->maxHeight > 0) maximum.height = o->maxHeight;
    window.minSize = minimum;
    window.maxSize = maximum;
    return window;
}

static void PlaceWindow(ShellApp *app, NSWindow *window, const ShellWindowOptions *o) {
    ShellWindow *front = o->floating ? nil : app.referenceWindow;
    if (!front) {
        [window center];
        if (!o->floating && !o->noSavedPlacement && !o->positioned) {
            [window setFrameAutosaveName:[app.title stringByAppendingString:@"Window"]];
        }
    } else {
        NSRect frame = front.window.frame;
        if (!o->sized) [window setFrame:frame display:NO];
        NSPoint next = [window cascadeTopLeftFromPoint:NSMakePoint(NSMinX(frame), NSMaxY(frame))];
        [window cascadeTopLeftFromPoint:next];
    }
    if (o->positioned) [window setFrameTopLeftPoint:NSMakePoint(o->x, ScreenTop() - o->y)];
    // Restoring or cascading may have inherited a size outside our limits.
    NSRect frame = window.frame;
    CGFloat width = MAX(window.minSize.width, MIN(window.maxSize.width, NSWidth(frame)));
    CGFloat height = MAX(window.minSize.height, MIN(window.maxSize.height, NSHeight(frame)));
    if (width != NSWidth(frame) || height != NSHeight(frame)) {
        [window setFrame:NSMakeRect(NSMinX(frame), NSMaxY(frame) - height, width, height) display:NO];
    }
}

uintptr_t ShellOpenWindow(const ShellWindowOptions *o) {
    ShellApp *app = ShellCurrentApp();
    if (!app || app.shutdownStarted) return 0;
    NSURL *url = o->external ? nil : [NSURL URLWithString:@(o->url)];
    if (!o->external && (!url || ![app isAppURL:url])) return 0;

    NSWindow *window = NewWindow(o);
    if (!window) return 0;
    PlaceWindow(app, window, o);

    ShellWindow *controller = [ShellWindow new];
    controller.app = app;
    controller.window = window;
    controller.hooks = o->hooks;
    controller.auxiliary = o->auxiliary;
    controller.floating = o->floating;
    controller.hideOnClose = o->hideOnClose;
    controller.ownTitle = o->ownTitle;
    controller.overlay = o->overlay;
    controller.microphone = o->microphone;
    controller.skipTaskbar = o->skipTaskbar;
    controller.noActivate = o->noActivate;
    controller.keepInWorkArea = o->keepInWorkArea;
    controller.insets = o->insets;
    controller.focusEvents = o->focusEvents;
    controller.pageEvents = o->pageEvents;
    controller.external = o->external;
    window.delegate = controller;

    WKWebView *webView = [app webViewFor:controller frame:window.contentView.bounds environment:app.shellEnvironment];
    if (o->consoleScript) [controller installConsole:@(o->consoleScript)];
    if (o->overlay) {
        ShellConfigureTitleBar(window, webView, app.titleBarHeight);
        [webView.configuration.userContentController addScriptMessageHandler:controller name:@"shellTitleBar"];
    }
    [webView addObserver:controller forKeyPath:@"title" options:0 context:ShellTitleContext];
    [app.windows addObject:controller];

    window.contentView = webView;
    if (o->hooks) shellAttachWindow(o->hooks, (uintptr_t)(__bridge void *)window, (__bridge void *)webView);
    // The first load can synchronously start WebKit's network process.
    // Order the fully configured window in before that work.
    if (!o->hidden) [controller present:!o->noActivate];
    if (o->external) {
        [webView loadHTMLString:@(o->loading) baseURL:nil];
    } else if (app.openContext && !NSApp.running) {
        app.launchWindow = controller;
    } else {
        [webView loadRequest:[NSURLRequest requestWithURL:url]];
    }

    if (o->overlay) {
        [controller publishTitleBarMetrics];
        __weak ShellWindow *opening = controller;
        dispatch_async(dispatch_get_main_queue(), ^{ [opening publishTitleBarMetrics]; });
    }
    return (uintptr_t)(__bridge void *)window;
}

@implementation ShellWindow (Controls)

- (void)present:(BOOL)activate {
    [self.app closeTray];
    if (self.app.statusItem && !self.skipTaskbar && NSApp.activationPolicy != NSApplicationActivationPolicyRegular) {
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    }
    if (self.window.miniaturized) [self.window deminiaturize:nil];
    if (activate && !self.noActivate) {
        [NSApp unhide:nil];
        [NSApp activateIgnoringOtherApps:YES];
        [self.window makeKeyAndOrderFront:nil];
    } else {
        [self.window orderFrontRegardless];
    }
    [self updateMouseHandling];
}

- (void)keepInsideWorkArea {
    NSScreen *screen = self.window.screen;
    for (NSScreen *candidate in NSScreen.screens) {
        if (NSPointInRect(NSEvent.mouseLocation, candidate.frame)) {
            screen = candidate;
            break;
        }
    }
    if (!screen) return;
    NSRect work = screen.visibleFrame, frame = self.window.frame;
    NSPoint origin = frame.origin;
    origin.x = MAX(NSMinX(work) - self.insets.left,
                   MIN(origin.x, NSMaxX(work) + self.insets.right - NSWidth(frame)));
    origin.y = MIN(NSMaxY(work) + self.insets.top - NSHeight(frame),
                   MAX(origin.y, NSMinY(work) - self.insets.bottom));
    if (!NSEqualPoints(origin, frame.origin)) {
        self.settingFrame = YES;
        [self.window setFrameOrigin:origin];
        self.settingFrame = NO;
    }
}

// An ignored window receives no pointer events. Poll only while it has
// interactive regions. A drag stays with the window that saw mouse-down.
- (void)followPointer {
    if (NSEvent.pressedMouseButtons) return;
    NSPoint p = NSEvent.mouseLocation;
    NSRect frame = self.window.frame;
    p = NSMakePoint(p.x - NSMinX(frame), NSMaxY(frame) - p.y);
    BOOL pass = YES;
    for (NSValue *v in self.regions) {
        if (NSPointInRect(p, v.rectValue)) {
            pass = NO;
            break;
        }
    }
    if (pass != self.window.ignoresMouseEvents) self.window.ignoresMouseEvents = pass;
}

- (void)updateMouseHandling {
    [self.mouseTimer invalidate];
    self.mouseTimer = nil;
    if (!self.clickThrough || !self.regions.count) {
        self.window.ignoresMouseEvents = self.clickThrough;
        return;
    }
    if (!self.window.visible) return;
    [self followPointer];
    __weak ShellWindow *owner = self;
    self.mouseTimer = [NSTimer timerWithTimeInterval:0.016 repeats:YES block:^(NSTimer *timer) {
        [owner followPointer];
    }];
    [NSRunLoop.mainRunLoop addTimer:self.mouseTimer forMode:NSRunLoopCommonModes];
}

// The Dock has one tile per app. A closing window must not clear a badge
// subsequently set by a different window.
- (void)clearBadge {
    if (self.app.badgeOwner != self) return;
    self.app.badgeOwner = nil;
    NSApp.dockTile.contentView = nil;
    [NSApp.dockTile display];
}
@end

// Window handles are dereferenced only after macControl checks liveness
// on the same thread that releases the window.
static ShellWindow *Controller(uintptr_t handle) {
    NSWindow *window = (__bridge NSWindow *)(void *)handle;
    return (ShellWindow *)window.delegate;
}

void ShellWindowShow(uintptr_t handle, bool activate) {
    [Controller(handle) present:activate];
}

void ShellWindowHide(uintptr_t handle) {
    ShellWindow *c = Controller(handle);
    [c.window orderOut:nil];
    [c updateMouseHandling];
}

void ShellWindowClose(uintptr_t handle) {
    [Controller(handle).window close]; // bypass the user's HideOnClose
}

bool ShellWindowVisible(uintptr_t handle) {
    NSWindow *window = Controller(handle).window;
    return window.visible || window.miniaturized;
}

ShellFrame ShellWindowBounds(uintptr_t handle) {
    ShellWindow *c = Controller(handle);
    return ShellScreenFrame(NSIsEmptyRect(c.restoreFrame) ? c.window.frame : c.restoreFrame);
}

void ShellWindowSetBounds(uintptr_t handle, ShellFrame frame) {
    ShellWindow *c = Controller(handle);
    if (!NSIsEmptyRect(c.restoreFrame)) {
        c.restoreFrame = CocoaFrame(frame);
        c.restoreChanged = YES;
        return;
    }
    c.settingFrame = YES;
    [c.window setFrame:CocoaFrame(frame) display:c.window.visible];
    c.settingFrame = NO;
}

void ShellWindowClickThrough(uintptr_t handle, bool enabled) {
    ShellWindow *c = Controller(handle);
    c.clickThrough = enabled;
    [c updateMouseHandling];
}

void ShellWindowRegions(uintptr_t handle, const ShellFrame *regions, size_t count) {
    NSMutableArray *values = [NSMutableArray arrayWithCapacity:count];
    for (size_t i = 0; i < count; i++) {
        ShellFrame r = regions[i];
        [values addObject:[NSValue valueWithRect:NSMakeRect(r.x, r.y, r.width, r.height)]];
    }
    ShellWindow *c = Controller(handle);
    c.regions = values;
    [c updateMouseHandling];
}

bool ShellWindowBadge(uintptr_t handle, const void *png, size_t len, const char *description) {
    ShellWindow *c = Controller(handle);
    if (len == 0) {
        [c clearBadge];
        return true;
    }
    if (c.skipTaskbar) return false;
    NSImage *icon = [[NSImage alloc] initWithData:[NSData dataWithBytes:png length:len]];
    if (!icon) return false;

    NSDockTile *tile = NSApp.dockTile;
    NSSize size = tile.size;
    NSImageView *view = [[NSImageView alloc] initWithFrame:NSMakeRect(0, 0, size.width, size.height)];
    view.image = NSApp.applicationIconImage;
    view.imageScaling = NSImageScaleProportionallyUpOrDown;
    CGFloat edge = size.width * 0.42;
    NSImageView *badge = [[NSImageView alloc] initWithFrame:NSMakeRect(size.width - edge, 0, edge, edge)];
    badge.image = icon;
    badge.imageScaling = NSImageScaleProportionallyUpOrDown;
    badge.accessibilityLabel = @(description);
    [view addSubview:badge];
    tile.contentView = view;
    c.app.badgeOwner = c;
    [tile display];
    return true;
}

bool ShellWindowNavigate(uintptr_t handle, const char *address) {
    ShellWindow *c = Controller(handle);
    NSURL *url = [NSURL URLWithString:@(address)];
    if (!c.external || !url.host.length || url.user || url.password ||
        !([url.scheme isEqual:@"http"] || [url.scheme isEqual:@"https"])) return false;
    c.externalURL = url;
    return [c.webView loadRequest:[NSURLRequest requestWithURL:url]] != nil;
}

void ShellWindowStatus(uintptr_t handle, const char *html) {
    ShellWindow *c = Controller(handle);
    c.externalURL = nil;
    [c.webView loadHTMLString:@(html) baseURL:nil];
}
