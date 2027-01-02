#import <CoreMedia/CoreMedia.h>
#import <Foundation/Foundation.h>
#import <VideoToolbox/VideoToolbox.h>
#import "encoder_darwin.h"

@interface ShellEncoded : NSObject
@property(nonatomic, strong) NSData *data, *config;
@property(nonatomic) int64_t pts;
@property(nonatomic) BOOL sync;
@end
@implementation ShellEncoded
@end

// An encoder waits for each picture, so its packets and error are only
// touched between calls and, before they return, by the session's handler.
@interface ShellEncoder : NSObject {
@public
    ShellEncoding opts;
    VTCompressionSessionRef session;
    OSStatus error;
}
@property(nonatomic, strong) NSMutableArray<ShellEncoded *> *packets;
@property(nonatomic, strong) ShellEncoded *current; // whose pointers the caller has
@end

@implementation ShellEncoder
- (void)dealloc {
    if (session) {
        VTCompressionSessionInvalidate(session);
        CFRelease(session);
    }
}

- (void)add:(CMSampleBufferRef)buffer {
    CMBlockBufferRef block = CMSampleBufferGetDataBuffer(buffer);
    CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(buffer);
    if (!block || !format) {
        error = kVTVideoEncoderMalfunctionErr;
        return;
    }
    size_t size = CMBlockBufferGetDataLength(block);
    NSMutableData *data = [NSMutableData dataWithLength:size];
    OSStatus status = CMBlockBufferCopyDataBytes(block, 0, size, data.mutableBytes);
    if (status != noErr) {
        error = status;
        return;
    }
    ShellEncoded *p = [ShellEncoded new];
    p.data = data;
    p.pts = CMTimeConvertScale(CMSampleBufferGetPresentationTimeStamp(buffer), opts.timescale, kCMTimeRoundingMethod_RoundHalfAwayFromZero).value;
    p.sync = YES;
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(buffer, false);
    if (attachments && CFArrayGetCount(attachments) > 0) {
        NSDictionary *first = (__bridge NSDictionary *)CFArrayGetValueAtIndex(attachments, 0);
        p.sync = ![first[(__bridge NSString *)kCMSampleAttachmentKey_NotSync] boolValue];
    }
    if (p.sync) {
        NSDictionary *atoms = (__bridge NSDictionary *)CMFormatDescriptionGetExtension(format, kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms);
        p.config = atoms[@"avcC"];
    }
    @synchronized(self) {
        [self.packets addObject:p];
    }
}
@end

void *ShellEncoderCreate(ShellEncoding opts, int *status) {
    @autoreleasepool {
        ShellEncoder *e = [ShellEncoder new];
        e->opts = opts;
        e.packets = [NSMutableArray new];
        OSType pixels = opts.fullRange ? kCVPixelFormatType_420YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
        NSDictionary *attrs = @{
            (__bridge NSString *)kCVPixelBufferPixelFormatTypeKey: @(pixels),
            (__bridge NSString *)kCVPixelBufferWidthKey: @(opts.width),
            (__bridge NSString *)kCVPixelBufferHeightKey: @(opts.height),
        };
        *status = VTCompressionSessionCreate(NULL, opts.width, opts.height, kCMVideoCodecType_H264, NULL,
                                             (__bridge CFDictionaryRef)attrs, NULL, NULL, NULL, &e->session);
        if (*status != noErr) return NULL;
        CFStringRef profile = opts.profile == 100  ? kVTProfileLevel_H264_High_AutoLevel
                              : opts.profile == 77 ? kVTProfileLevel_H264_Main_AutoLevel
                                                   : kVTProfileLevel_H264_Baseline_AutoLevel;
        // Not every encoder has each property; without one, what it makes
        // is still right, but for the order of its pictures.
        VTSessionSetProperty(e->session, kVTCompressionPropertyKey_ProfileLevel, profile);
        VTSessionSetProperty(e->session, kVTCompressionPropertyKey_RealTime, opts.lowLatency ? kCFBooleanTrue : kCFBooleanFalse);
        VTSessionSetProperty(e->session, kVTCompressionPropertyKey_ExpectedFrameRate, (__bridge CFNumberRef) @(opts.framerate));
        VTSessionSetProperty(e->session, kVTCompressionPropertyKey_MaxKeyFrameInterval, (__bridge CFNumberRef) @(INT32_MAX));
        VTSessionSetProperty(e->session, kVTCompressionPropertyKey_AverageBitRate, (__bridge CFNumberRef) @(opts.bitrate));
        if (opts.constant) { // no more than its share of bytes in any second
            NSArray *limits = @[ @(opts.bitrate / 8), @1 ];
            VTSessionSetProperty(e->session, kVTCompressionPropertyKey_DataRateLimits, (__bridge CFArrayRef)limits);
        }
        *status = VTSessionSetProperty(e->session, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
        if (*status == noErr) *status = VTCompressionSessionPrepareToEncodeFrames(e->session);
        return *status == noErr ? (__bridge_retained void *)e : NULL;
    }
}

int ShellEncoderEncode(void *ptr, const uint8_t *pixels, int stride, int64_t pts, uint32_t duration, int key) {
    @autoreleasepool {
        ShellEncoder *e = (__bridge ShellEncoder *)ptr;
        int w = e->opts.width, h = e->opts.height;
        CVPixelBufferRef image = NULL;
        CVPixelBufferPoolRef pool = VTCompressionSessionGetPixelBufferPool(e->session);
        if (!pool) return kCVReturnAllocationFailed;
        OSStatus status = CVPixelBufferPoolCreatePixelBuffer(NULL, pool, &image);
        if (status != kCVReturnSuccess) return status;
        status = CVPixelBufferLockBaseAddress(image, 0);
        if (status != kCVReturnSuccess) {
            CVPixelBufferRelease(image);
            return status;
        }
        if (CVPixelBufferGetPlaneCount(image) != 2) status = kCVReturnInvalidPixelBufferAttributes;
        for (int plane = 0; plane < 2 && status == noErr; plane++) {
            uint8_t *to = CVPixelBufferGetBaseAddressOfPlane(image, plane);
            size_t pitch = CVPixelBufferGetBytesPerRowOfPlane(image, plane);
            size_t rows = plane ? h / 2 : h;
            if (!to || pitch < (size_t)w || CVPixelBufferGetHeightOfPlane(image, plane) < rows) {
                status = kCVReturnInvalidPixelBufferAttributes;
                break;
            }
            const uint8_t *from = pixels + (plane ? (size_t)h * stride : 0);
            for (size_t y = 0; y < rows; y++) memcpy(to + y * pitch, from + y * stride, w);
        }
        CVPixelBufferUnlockBaseAddress(image, 0);
        if (status != noErr) {
            CVPixelBufferRelease(image);
            return status;
        }
        NSDictionary *props = key ? @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES} : nil;
        CMTime at = CMTimeMake(pts, e->opts.timescale);
        e->error = noErr;
        status = VTCompressionSessionEncodeFrameWithOutputHandler(e->session, image, at, CMTimeMake(duration, e->opts.timescale),
            (__bridge CFDictionaryRef)props, NULL, ^(OSStatus err, VTEncodeInfoFlags info, CMSampleBufferRef buffer) {
                if (err != noErr) {
                    e->error = err;
                } else if (buffer && CMSampleBufferDataIsReady(buffer)) {
                    [e add:buffer];
                }
            });
        CVPixelBufferRelease(image);
        if (status != noErr) return status;
        status = VTCompressionSessionCompleteFrames(e->session, at);
        return status != noErr ? status : e->error;
    }
}

int ShellEncoderFlush(void *ptr) {
    @autoreleasepool {
        ShellEncoder *e = (__bridge ShellEncoder *)ptr;
        e->error = noErr;
        OSStatus status = VTCompressionSessionCompleteFrames(e->session, kCMTimeInvalid);
        return status != noErr ? status : e->error;
    }
}

int ShellEncoderNext(void *ptr, ShellPacket *out) {
    @autoreleasepool {
        ShellEncoder *e = (__bridge ShellEncoder *)ptr;
        @synchronized(e) {
            e.current = e.packets.firstObject;
            if (!e.current) return 0;
            [e.packets removeObjectAtIndex:0];
        }
        ShellEncoded *p = e.current;
        *out = (ShellPacket){
            .data = p.data.bytes, .size = (int)p.data.length,
            .config = p.config.bytes, .configSize = (int)p.config.length,
            .pts = p.pts, .sync = p.sync,
        };
        return 1;
    }
}

void ShellEncoderRelease(void *ptr) {
    @autoreleasepool {
        ShellEncoder *e = (__bridge_transfer ShellEncoder *)ptr;
        e = nil;
    }
}
