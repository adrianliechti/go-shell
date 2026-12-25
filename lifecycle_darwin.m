#import "shell_app_darwin.h"

extern void shellPageEvent(uintptr_t ctx, int kind, const char *url, const char *detail);
extern void shellConsoleMessage(uintptr_t ctx, const char *body);

// Values match PageEventKind in page_event.go.
enum { PageLoaded = 1, PageLoadFailed, PageCrashed, PageUnresponsive };

@implementation ShellWindow (PageEvents)

// Only the isolated content world gets a native message handler. The page
// can provide untrusted text, never invoke a host command through it.
- (void)installConsole:(NSString *)script {
    WKUserContentController *content = self.webView.configuration.userContentController;
    WKContentWorld *world = WKContentWorld.defaultClientWorld;
    [content addScriptMessageHandler:self contentWorld:world name:@"shellConsole"];
    NSString *relay = @"addEventListener('shell:console', ({detail}) => {"
        "if (typeof detail === 'string' && detail.length <= 65536)"
        "  webkit.messageHandlers.shellConsole.postMessage(detail);"
    "});";
    [content addUserScript:[[WKUserScript alloc] initWithSource:relay
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES inContentWorld:world]];
    [content addUserScript:[[WKUserScript alloc] initWithSource:script
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES]];
}

- (void)receiveConsoleMessage:(WKScriptMessage *)message {
    if (self.hooks && message.frameInfo.isMainFrame && [message.body isKindOfClass:NSString.class]) {
        shellConsoleMessage(self.hooks, [message.body UTF8String]);
    }
}

- (void)reportPage:(int)kind url:(NSURL *)url detail:(NSString *)detail {
    if (!self.pageEvents || !self.hooks || self.closed || self.app.shutdownStarted) return;
    if (![url.scheme isEqual:@"http"] && ![url.scheme isEqual:@"https"]) return;
    shellPageEvent(self.hooks, kind, url.absoluteString.UTF8String, detail.UTF8String);
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {
    [self reportPage:PageLoaded url:webView.URL detail:nil];
}

- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation
     withError:(NSError *)error {
    [self webView:webView didFailNavigation:navigation withError:error];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation
     withError:(NSError *)error {
    // WebKit cancels superseded requests and navigations we hand to the OS.
    if (([error.domain isEqual:NSURLErrorDomain] && error.code == NSURLErrorCancelled) ||
        ([error.domain isEqual:@"WebKitErrorDomain"] && error.code == 102)) return;
    NSURL *url = error.userInfo[NSURLErrorFailingURLErrorKey] ?: self.externalURL ?: webView.URL;
    [self reportPage:PageLoadFailed url:url detail:error.localizedDescription];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView {
    [self.responseTimer invalidate];
    self.responseTimer = nil;
    [self reportPage:PageCrashed url:self.pageURL ?: webView.URL detail:@"WebKit web content process exited"];
}

// WebKit has no public unresponsive delegate. Send at most one outstanding
// no-op to a visible page. A new navigation retires the old probe, and a
// response permits a future incident to be reported.
- (void)webView:(WKWebView *)webView didCommitNavigation:(WKNavigation *)navigation {
    if (!self.pageEvents) return;
    [self.responseTimer invalidate];
    self.responseTimer = nil;
    self.waitingSince = 0;
    self.unresponsive = NO;
    self.pageURL = webView.URL;
    if (![webView.URL.scheme isEqual:@"http"] && ![webView.URL.scheme isEqual:@"https"]) return;
    __weak ShellWindow *owner = self;
    self.responseTimer = [NSTimer scheduledTimerWithTimeInterval:2 repeats:YES block:^(NSTimer *timer) {
        [owner checkResponse:timer];
    }];
    self.responseTimer.tolerance = 0.25;
}

- (void)checkResponse:(NSTimer *)timer {
    NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
    if (!self.window.visible || self.window.miniaturized || self.window.attachedSheet || self.app.shutdownStarted) {
        if (self.waitingSince) self.waitingSince = now;
        return;
    }
    if (self.waitingSince) {
        if (now - self.waitingSince > 5 && !self.unresponsive) {
            self.unresponsive = YES;
            [self reportPage:PageUnresponsive url:self.pageURL detail:@"WebKit page stopped responding"];
        }
        return;
    }

    self.waitingSince = now;
    __weak ShellWindow *owner = self;
    [self.webView evaluateJavaScript:@"void 0" inFrame:nil inContentWorld:WKContentWorld.defaultClientWorld
        completionHandler:^(id value, NSError *error) {
            ShellWindow *window = owner;
            if (window.responseTimer == timer) {
                window.waitingSince = 0;
                window.unresponsive = NO;
            }
        }];
}

@end
