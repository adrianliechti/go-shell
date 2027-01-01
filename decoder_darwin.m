#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#import <VideoToolbox/VideoToolbox.h>
#import "decoder_darwin.h"
#import "format_darwin.h"

// A decoder gives its samples to VideoToolbox or AudioToolbox one at a
// time, and waits for what each decodes to.

@interface ShellDecoder : NSObject {
@public
    ShellTrack track; // config and codec: NULL
    VTDecompressionSessionRef session;
}
@property(nonatomic, strong) id format; // CMFormatDescriptionRef
@property(nonatomic, strong) NSData *config;
@property(nonatomic, strong) AVAudioConverter *audio;
@property(nonatomic) BOOL opus;
@property(nonatomic) int opusFrames;
@end

@implementation ShellDecoder
- (void)dealloc {
    if (session) {
        VTDecompressionSessionInvalidate(session);
        CFRelease(session);
    }
}
@end

static OSStatus OpenVideo(ShellDecoder *d, int depth, int lowLatency, int fullRange) {
    OSType pixels = depth > 8 ? (fullRange ? kCVPixelFormatType_420YpCbCr10BiPlanarFullRange : kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange)
                              : (fullRange ? kCVPixelFormatType_420YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange);
    NSDictionary *attrs = @{(__bridge NSString *)kCVPixelBufferPixelFormatTypeKey: @(pixels)};
    OSStatus status = VTDecompressionSessionCreate(NULL, (__bridge CMVideoFormatDescriptionRef)d.format, NULL,
                                                   (__bridge CFDictionaryRef)attrs, NULL, &d->session);
    if (status == noErr && lowLatency) {
        VTSessionSetProperty(d->session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
    }
    return status;
}

// OpenAudio makes the converter of a format. Opus packets of another length
// need another one.
static OSStatus OpenAudio(ShellDecoder *d, int opusFrames) {
    id desc = d.format;
    if (d.opus) {
        AudioStreamBasicDescription asbd = *CMAudioFormatDescriptionGetStreamBasicDescription((__bridge CMAudioFormatDescriptionRef)desc);
        asbd.mFramesPerPacket = opusFrames;
        CMAudioFormatDescriptionRef own = NULL;
        OSStatus status = CMAudioFormatDescriptionCreate(NULL, &asbd, 0, NULL, d.config.length, d.config.bytes, NULL, &own);
        if (status != noErr) return status;
        desc = (__bridge_transfer id)own;
    }
    AVAudioFormat *from = [[AVAudioFormat alloc] initWithCMAudioFormatDescription:(__bridge CMAudioFormatDescriptionRef)desc];
    AVAudioFormat *to = from ? [[AVAudioFormat alloc] initStandardFormatWithSampleRate:from.sampleRate channels:from.channelCount] : nil;
    d.audio = to ? [[AVAudioConverter alloc] initFromFormat:from toFormat:to] : nil;
    if (!d.audio) return kAudioConverterErr_FormatNotSupported;
    d.audio.primeMethod = AVAudioConverterPrimeMethod_None;
    if (d.config.length) d.audio.magicCookie = d.config;
    d.opusFrames = opusFrames;
    return noErr;
}

void *ShellDecoderCreate(ShellTrack t, int depth, int lowLatency, int fullRange, int *status) {
    @autoreleasepool {
        ShellDecoder *d = [ShellDecoder new];
        d->track = t;
        d.opus = t.codec && strcasecmp(t.codec, "opus") == 0;
        if (t.config && t.configSize > 0) d.config = [NSData dataWithBytes:t.config length:t.configSize];
        d->track.config = NULL;
        d->track.codec = NULL;
        CMFormatDescriptionRef format = t.video ? ShellVideoFormat(t) : ShellAudioFormat(t);
        if (!format) {
            *status = kCMFormatDescriptionError_InvalidParameter;
            return NULL;
        }
        d.format = (__bridge_transfer id)format;
        *status = t.video ? OpenVideo(d, depth, lowLatency, fullRange) : OpenAudio(d, 960);
        return *status == noErr ? (__bridge_retained void *)d : NULL;
    }
}

// Opens tells whether a decoder opens: in a virtual machine, VideoToolbox
// says it has hardware decoders that don't.
static BOOL Opens(ShellTrack t) {
    int status = 0;
    void *d = ShellDecoderCreate(t, 8, 0, 0, &status);
    if (d) ShellDecoderRelease(d);
    return d != NULL;
}

int ShellCanDecode(const char *codec) {
    if (!ShellDecodes(codec)) return 0;
    if (strncmp(codec, "vp09", 4) == 0) {
        static BOOL vp9;
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            static const uint8_t vpcC[] = {1, 0, 0, 0, 0, 10, 0x82, 1, 1, 1, 0, 0};
            vp9 = Opens((ShellTrack){.video = 1, .codec = "vp09", .config = vpcC, .configSize = sizeof vpcC, .timescale = 1000, .width = 320, .height = 180});
        });
        return vp9;
    }
    if (strncmp(codec, "av01", 4) == 0) {
        static BOOL av1;
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            // (with the sequence header of a stream of 322x182)
            static const uint8_t av1C[] = {0x81, 0, 0x0c, 0, 0x0a, 0x0e, 0, 0, 0, 4, 0x3d, 6, 0xd4, 0x6a, 0xf9, 0x10, 0x10, 0x10, 0x10, 0x40};
            av1 = Opens((ShellTrack){.video = 1, .codec = "av01", .config = av1C, .configSize = sizeof av1C, .timescale = 1000, .width = 322, .height = 182});
        });
        return av1;
    }
    return 1;
}

static OSStatus DecodeVideo(ShellDecoder *d, ShellSample s, ShellDecoded *out) {
    // The block buffer borrows the data: without the asynchronous flag, the
    // session is done with it when DecodeFrame returns.
    CMBlockBufferRef data = NULL;
    size_t size = s.size;
    OSStatus status = CMBlockBufferCreateWithMemoryBlock(NULL, (void *)s.data, size, kCFAllocatorNull, NULL, 0, size, 0, &data);
    if (status != noErr) return status;
    int32_t scale = (int32_t)MIN(MAX(d->track.timescale, 1), INT32_MAX);
    CMSampleTimingInfo timing = {
        .duration = s.duration ? CMTimeMake(s.duration, scale) : kCMTimeInvalid,
        .presentationTimeStamp = CMTimeMake(s.pts, scale),
        .decodeTimeStamp = kCMTimeInvalid,
    };
    CMSampleBufferRef sample = NULL;
    status = CMSampleBufferCreateReady(NULL, data, (__bridge CMFormatDescriptionRef)d.format, 1, 1, &timing, 1, &size, &sample);
    CFRelease(data);
    if (status != noErr) return status;
    __block OSStatus result = noErr;
    __block CVPixelBufferRef image = NULL;
    VTDecodeFrameFlags flags = s.preroll ? kVTDecodeFrame_DoNotOutputFrame : 0;
    status = VTDecompressionSessionDecodeFrameWithOutputHandler(d->session, sample, flags, NULL,
        ^(OSStatus err, VTDecodeInfoFlags info, CVImageBufferRef decoded, CMTime pts, CMTime duration) {
            if (err != noErr) {
                result = err;
            } else if (decoded && !(info & kVTDecodeInfo_FrameDropped) && !image) {
                image = CVPixelBufferRetain(decoded);
            }
        });
    VTDecompressionSessionWaitForAsynchronousFrames(d->session);
    CFRelease(sample);
    if (status == noErr) status = result;
    if (!image) return status;
    if (status != noErr || CVPixelBufferGetPlaneCount(image) != 2) {
        CVPixelBufferRelease(image);
        return status != noErr ? status : kVTPixelTransferNotSupportedErr;
    }
    out->width = (int)CVPixelBufferGetWidth(image);
    out->height = (int)CVPixelBufferGetHeight(image);
    OSType pixels = CVPixelBufferGetPixelFormatType(image);
    out->wide = pixels == kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange || pixels == kCVPixelFormatType_420YpCbCr10BiPlanarFullRange;
    out->stride = (out->width + 1) / 2 * 2 * (out->wide ? 2 : 1);
    out->ref = image;
    return noErr;
}

static OSStatus DecodeAudio(ShellDecoder *d, ShellSample s, int opusFrames, ShellDecoded *out) {
    if (d.opus && opusFrames != d.opusFrames) {
        OSStatus status = OpenAudio(d, opusFrames);
        if (status != noErr) return status;
    }
    AVAudioCompressedBuffer *input = [[AVAudioCompressedBuffer alloc] initWithFormat:d.audio.inputFormat packetCapacity:1 maximumPacketSize:s.size];
    AVAudioPCMBuffer *pcm = [[AVAudioPCMBuffer alloc] initWithPCMFormat:d.audio.outputFormat frameCapacity:8192];
    if (!input || !pcm) return kAudio_MemFullError;
    input.packetCount = 1;
    input.byteLength = (uint32_t)s.size;
    if (input.packetDescriptions) input.packetDescriptions[0] = (AudioStreamPacketDescription){0, 0, (UInt32)s.size};
    memcpy(input.data, s.data, s.size);
    __block BOOL sent = NO;
    NSError *error = nil;
    AVAudioConverterOutputStatus status = [d.audio convertToBuffer:pcm error:&error
        withInputFromBlock:^AVAudioBuffer *(AVAudioPacketCount requested, AVAudioConverterInputStatus *state) {
            *state = sent ? AVAudioConverterInputStatus_NoDataNow : AVAudioConverterInputStatus_HaveData;
            AVAudioBuffer *next = sent ? nil : input;
            sent = YES;
            return next;
        }];
    if (status == AVAudioConverterOutputStatus_Error) return error ? (OSStatus)error.code : kAudioConverterErr_UnspecifiedError;
    if (!pcm.frameLength || s.preroll) return noErr;
    out->sampleRate = pcm.format.sampleRate;
    out->channels = (int)pcm.format.channelCount;
    out->frames = (int)pcm.frameLength;
    out->ref = (__bridge_retained void *)pcm;
    return noErr;
}

int ShellDecoderDecode(void *ptr, ShellSample s, int opusFrames, ShellDecoded *out) {
    @autoreleasepool {
        ShellDecoder *d = (__bridge ShellDecoder *)ptr;
        return d->track.video ? DecodeVideo(d, s, out) : DecodeAudio(d, s, opusFrames, out);
    }
}

void ShellDecoderFlush(void *ptr) {
    @autoreleasepool {
        [((__bridge ShellDecoder *)ptr).audio reset];
    }
}

void ShellDecoderRelease(void *ptr) {
    @autoreleasepool {
        ShellDecoder *d = (__bridge_transfer ShellDecoder *)ptr;
        d = nil;
    }
}

void ShellDecodedTake(ShellDecoded f, void *dst) {
    @autoreleasepool {
        if (f.channels) {
            AVAudioPCMBuffer *pcm = (__bridge_transfer AVAudioPCMBuffer *)f.ref;
            for (int c = 0; c < f.channels; c++) {
                memcpy((float *)dst + c * f.frames, pcm.floatChannelData[c], f.frames * sizeof(float));
            }
            return;
        }
        CVPixelBufferRef image = f.ref;
        if (CVPixelBufferLockBaseAddress(image, kCVPixelBufferLock_ReadOnly) == kCVReturnSuccess) {
            uint8_t *to = dst;
            for (int plane = 0; plane < 2; plane++) {
                const uint8_t *from = CVPixelBufferGetBaseAddressOfPlane(image, plane);
                size_t stride = CVPixelBufferGetBytesPerRowOfPlane(image, plane);
                int rows = plane ? (f.height + 1) / 2 : f.height;
                for (int y = 0; y < rows; y++, to += f.stride) {
                    memcpy(to, from + y * stride, MIN((size_t)f.stride, stride));
                }
            }
            CVPixelBufferUnlockBaseAddress(image, kCVPixelBufferLock_ReadOnly);
        }
        CVPixelBufferRelease(image);
    }
}
