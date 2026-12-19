#import <Cocoa/Cocoa.h>
#import <AVFoundation/AVFoundation.h>
#import <QuartzCore/QuartzCore.h>
#import <Accelerate/Accelerate.h>
#import <IOSurface/IOSurface.h>
#import "surface_darwin.h"
#import "video_darwin.h"

// The web view remains responsible for pointer events, focus and scrolling.
@interface ShellOverlay : NSView
@end

@implementation ShellOverlay
- (NSView *)hitTest:(NSPoint)point { return nil; }
- (BOOL)isFlipped { return YES; }
@end

void *ShellOverlayCreate(void *webView) {
    NSView *view = (__bridge NSView *)webView;
    ShellOverlay *overlay = [[ShellOverlay alloc] initWithFrame:view.bounds];
    overlay.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    overlay.layer = [CALayer layer];
    overlay.layer.geometryFlipped = YES;
    overlay.layer.zPosition = 1;
    overlay.wantsLayer = YES;
    [view addSubview:overlay positioned:NSWindowAbove relativeTo:nil];
    return (__bridge_retained void *)overlay;
}

void ShellOverlayRelease(void *ptr) {
    ShellOverlay *overlay = (__bridge_transfer ShellOverlay *)ptr;
    [overlay removeFromSuperview];
}

@interface ShellSurface : NSObject
@property(nonatomic, weak) ShellOverlay *overlay;
@property(nonatomic, strong) CALayer *root;
@property(nonatomic, copy) dispatch_block_t pending;
@end
@implementation ShellSurface
@end

void *ShellSurfaceCreate(void *ptr) {
    ShellOverlay *overlay = (__bridge ShellOverlay *)ptr;
    ShellSurface *surface = [ShellSurface new];
    dispatch_async(dispatch_get_main_queue(), ^{
        surface.overlay = overlay;
        surface.root = [CALayer layer];
        surface.root.masksToBounds = YES;
        [overlay.layer addSublayer:surface.root];
    });
    return (__bridge_retained void *)surface;
}

static CGRect Frame(ShellRect r, CGFloat scale) {
    return CGRectMake(r.x / scale, r.y / scale, r.width / scale, r.height / scale);
}

static AVLayerVideoGravity Gravity(int fit) {
    switch (fit) {
    case 1: return AVLayerVideoGravityResizeAspectFill;
    case 2: return AVLayerVideoGravityResize;
    default: return AVLayerVideoGravityResizeAspect;
    }
}

void ShellSurfacePresent(void *ptr, ShellRect bounds, const ShellItem *items, int count) {
    @autoreleasepool {
        ShellSurface *surface = (__bridge ShellSurface *)ptr;
        // Keep only the most recent complete scene while AppKit is busy.
        // No pointers into Go memory survive this call. An item's content
        // is an IOSurface, or a video's display layer (NSNull: a video
        // without one).
        NSMutableArray *contents = [NSMutableArray arrayWithCapacity:count];
        NSMutableData *data = [NSMutableData dataWithLength:count * sizeof(ShellRect)];
        NSMutableData *fitData = [NSMutableData dataWithLength:count * sizeof(int)];
        ShellRect *rects = data.mutableBytes;
        int *fitList = fitData.mutableBytes;
        for (int i = 0; i < count; i++) {
            if (items[i].video) {
                id layer = (__bridge id)ShellVideoLayer(items[i].video);
                [contents addObject:layer ?: [NSNull null]];
            } else {
                [contents addObject:(__bridge id)items[i].buffer];
            }
            rects[i] = items[i].bounds;
            fitList[i] = items[i].fit;
        }
        @synchronized (surface) {
            BOOL scheduled = surface.pending != nil;
            __weak ShellSurface *weakSurface = surface;
            surface.pending = ^{
                ShellSurface *surface = weakSurface;
                CGFloat scale = surface.overlay.window.backingScaleFactor;
                if (scale <= 0) return;
                [CATransaction begin];
                [CATransaction setDisableActions:YES];
                CALayer *root = surface.root;
                root.frame = Frame(bounds, scale);
                // Image layers are reused in order; a video's display
                // layer moves to its place among them.
                NSMutableArray *plain = [NSMutableArray array];
                for (CALayer *layer in root.sublayers) {
                    if (![layer isKindOfClass:[AVSampleBufferDisplayLayer class]]) [plain addObject:layer];
                }
                NSMutableArray *next = [NSMutableArray arrayWithCapacity:count];
                NSUInteger reuse = 0;
                const ShellRect *frames = data.bytes;
                const int *fits = fitData.bytes;
                for (int i = 0; i < count; i++) {
                    id item = contents[i];
                    CALayer *layer;
                    if (item == [NSNull null]) {
                        continue;
                    } else if ([item isKindOfClass:[AVSampleBufferDisplayLayer class]]) {
                        AVSampleBufferDisplayLayer *video = item;
                        video.videoGravity = Gravity(fits[i]);
                        video.masksToBounds = fits[i] == 1;
                        layer = video;
                    } else {
                        layer = reuse < plain.count ? plain[reuse++] : [CALayer layer];
                        layer.contents = item;
                    }
                    layer.frame = Frame(frames[i], scale);
                    [next addObject:layer];
                }
                if (![root.sublayers isEqualToArray:next]) root.sublayers = next;
                [CATransaction commit];
            };
            if (!scheduled) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    dispatch_block_t draw;
                    @synchronized (surface) {
                        draw = surface.pending;
                        surface.pending = nil;
                    }
                    draw();
                });
            }
        }
    }
}

void ShellSurfaceRelease(void *ptr) {
    ShellSurface *surface = (__bridge_transfer ShellSurface *)ptr;
    dispatch_async(dispatch_get_main_queue(), ^{
        [surface.root removeFromSuperlayer];
    });
}

// Allocate and lock once for every batch of patches. IOSurface's aligned
// row stride can differ from that of the Go image.
void *ShellBufferCreate(int width, int height, void *previous) {
    @autoreleasepool {
        IOSurfaceRef buffer = IOSurfaceCreate((__bridge CFDictionaryRef)@{
            (__bridge NSString *)kIOSurfaceWidth: @(width),
            (__bridge NSString *)kIOSurfaceHeight: @(height),
            (__bridge NSString *)kIOSurfaceBytesPerElement: @4,
            (__bridge NSString *)kIOSurfacePixelFormat: @((uint32_t)'BGRA')
        });
        if (!buffer) return NULL;
        if (IOSurfaceLock(buffer, 0, NULL) != kIOReturnSuccess) {
            CFRelease(buffer);
            return NULL;
        }
        if (previous) {
            IOSurfaceRef old = previous;
            if (IOSurfaceLock(old, kIOSurfaceLockReadOnly, NULL) != kIOReturnSuccess) {
                IOSurfaceUnlock(buffer, 0, NULL);
                CFRelease(buffer);
                return NULL;
            }
            for (int y = 0; y < height; y++) {
                memcpy(IOSurfaceGetBaseAddress(buffer) + y * IOSurfaceGetBytesPerRow(buffer),
                       IOSurfaceGetBaseAddress(old) + y * IOSurfaceGetBytesPerRow(old), width * 4);
            }
            IOSurfaceUnlock(old, kIOSurfaceLockReadOnly, NULL);
        }
        return buffer;
    }
}

int ShellBufferWrite(void *ptr, ShellRect area, const uint8_t *pixels, int stride) {
    IOSurfaceRef buffer = ptr;
    size_t rowBytes = IOSurfaceGetBytesPerRow(buffer);
    void *dst = IOSurfaceGetBaseAddress(buffer) + area.y * rowBytes + area.x * 4;
    vImage_Buffer in = {(void *)pixels, area.height, area.width, stride};
    vImage_Buffer out = {dst, area.height, area.width, rowBytes};
    const uint8_t bgra[] = {2, 1, 0, 3};
    return vImagePermuteChannels_ARGB8888(&in, &out, bgra, kvImageDoNotTile) == kvImageNoError;
}

void ShellBufferFinish(void *buffer) { IOSurfaceUnlock(buffer, 0, NULL); }
void ShellBufferRelease(void *buffer) { CFRelease(buffer); }
