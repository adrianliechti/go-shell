#import "shell_app_darwin.h"
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

extern void shellDragEnded(uintptr_t ctx, bool taken);
extern char *shellDragWrite(uintptr_t ctx, int n, const char *path);
extern void shellDragReleased(uintptr_t ctx);

// ShellFileDrag promises files that another app asks for after the drop. The
// pasteboard keeps it until the next drag, as the app can still ask then.
@interface ShellFileDrag : NSObject <NSDraggingSource, NSFilePromiseProviderDelegate>
@property uintptr_t ctx;
@property(copy) NSArray<NSString *> *names;
@property(strong) NSOperationQueue *queue;
@property(weak) NSView *view;
@end

@implementation ShellFileDrag

- (NSDragOperation)draggingSession:(NSDraggingSession *)session
    sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    return context == NSDraggingContextOutsideApplication ? NSDragOperationCopy : NSDragOperationNone;
}

- (void)draggingSession:(NSDraggingSession *)session
           endedAtPoint:(NSPoint)point
              operation:(NSDragOperation)operation {
    // AppKit keeps the mouse-up of a drag. Without one WebKit takes the
    // button to be down still.
    NSWindow *window = self.view.window;
    [self.view mouseUp:[NSEvent mouseEventWithType:NSEventTypeLeftMouseUp
                                          location:[window convertPointFromScreen:point]
                                     modifierFlags:0
                                         timestamp:NSProcessInfo.processInfo.systemUptime
                                      windowNumber:window.windowNumber
                                           context:nil
                                       eventNumber:0
                                        clickCount:0
                                          pressure:0]];
    shellDragEnded(self.ctx, operation != NSDragOperationNone);
}

- (NSString *)filePromiseProvider:(NSFilePromiseProvider *)provider fileNameForType:(NSString *)type {
    return self.names[[provider.userInfo[@"index"] intValue]];
}

- (void)filePromiseProvider:(NSFilePromiseProvider *)provider
          writePromiseToURL:(NSURL *)url
          completionHandler:(void (^)(NSError *))done {
    char *failed = shellDragWrite(self.ctx, [provider.userInfo[@"index"] intValue], url.fileSystemRepresentation);
    if (!failed) return done(nil);
    done([NSError errorWithDomain:@"Shell" code:1 userInfo:@{ NSLocalizedDescriptionKey: @(failed) ?: @"" }]);
    free(failed);
}

// Writing can take a while. Keep it off the main thread.
- (NSOperationQueue *)operationQueueForFilePromiseProvider:(NSFilePromiseProvider *)provider {
    return self.queue;
}

- (void)dealloc {
    shellDragReleased(self.ctx);
}

@end

// The window that the mouse went down in, even if the pointer has left it.
static ShellWindow *DraggedFrom(ShellApp *app) {
    NSEvent *event = NSApp.currentEvent;
    BOOL pressed = event.type == NSEventTypeLeftMouseDown || event.type == NSEventTypeLeftMouseDragged;
    return (pressed ? [app windowFor:event.window] : nil) ?: app.activeWindow;
}

void ShellDragFiles(const char *names, const void *image, size_t length, uintptr_t ctx) {
    ShellFileDrag *drag = [ShellFileDrag new];
    drag.ctx = ctx;
    drag.names = [@(names) componentsSeparatedByString:@"/"];
    drag.queue = [NSOperationQueue new];
    drag.queue.maxConcurrentOperationCount = 4;

    ShellWindow *owner = DraggedFrom(ShellCurrentApp());
    NSWindow *window = owner.window;
    NSView *view = drag.view = owner.webView;
    if (!view || !(NSEvent.pressedMouseButtons & 1)) {
        shellDragEnded(ctx, false);
        return;
    }

    NSMutableArray<NSDraggingItem *> *items = [NSMutableArray array];
    for (NSString *name in drag.names) {
        UTType *type = [UTType typeWithFilenameExtension:name.pathExtension] ?: UTTypeData;
        NSFilePromiseProvider *file = [[NSFilePromiseProvider alloc] initWithFileType:type.identifier delegate:drag];
        file.userInfo = @{ @"index": @(items.count), @"drag": drag }; // the delegate alone is not retained
        NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:file];
        [items addObject:item];
        if (items.count > 1) { // AppKit shows how many there are
            [item setDraggingFrame:items.firstObject.draggingFrame contents:nil];
            continue;
        }
        NSImage *picture = length ? [[NSImage alloc] initWithData:[NSData dataWithBytes:image length:length]] : nil;
        CGFloat edge = 120;
        if (!picture.valid) {
            picture = [NSWorkspace.sharedWorkspace iconForContentType:type];
            edge = 64;
        }
        NSSize size = picture.size;
        CGFloat scale = edge / MAX(1, MAX(size.width, size.height));
        NSPoint at = [view convertPoint:window.mouseLocationOutsideOfEventStream fromView:nil];
        size = NSMakeSize(size.width * scale, size.height * scale);
        [item setDraggingFrame:NSMakeRect(at.x - size.width / 2, at.y - size.height / 2, size.width, size.height)
                      contents:picture];
    }
    NSEvent *event = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged
                                        location:window.mouseLocationOutsideOfEventStream
                                   modifierFlags:0
                                       timestamp:NSProcessInfo.processInfo.systemUptime
                                    windowNumber:window.windowNumber
                                         context:nil
                                     eventNumber:0
                                      clickCount:1
                                        pressure:1];
    [view beginDraggingSessionWithItems:items event:event source:drag];
}
