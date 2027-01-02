#import <AVFoundation/AVFoundation.h>
#import <CoreMedia/CoreMedia.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#import "format_darwin.h"

// A video's samples go to AVFoundation's renderers, which decode them
// (VideoToolbox, AudioToolbox) and present them on a synchronizer's
// clock: the frames in an AVSampleBufferDisplayLayer, which surfaces
// place among their layers, the audio through the default output.

static const CMVideoCodecType ShellVP9 = 'vp09';
static const CMVideoCodecType ShellAV1 = 'av01';

static BOOL IsCodec(const char *s, const char *prefix) {
    size_t n = strlen(prefix);
    return s && strncmp(s, prefix, n) == 0 && (!s[n] || (s[n] == '.' && s[n + 1]));
}

static BOOL Is(const char *s, const char *name) {
    return s && strcasecmp(s, name) == 0;
}

// VP9 decodes with Apple's supplemental decoder, once registered.
static void RegisterVP9(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{ VTRegisterSupplementalVideoDecoderIfAvailable(ShellVP9); });
}

static BOOL IsAAC(const char *c) {
    return IsCodec(c, "mp4a.40") || Is(c, "mp4a.66") || Is(c, "mp4a.67") || Is(c, "mp4a.68");
}

static BOOL IsMP3(const char *c) {
    return Is(c, "mp3") || Is(c, "mp4a.69") || Is(c, "mp4a.6b");
}

int ShellDecodes(const char *codec) {
    if (IsCodec(codec, "avc1") || IsCodec(codec, "avc3") || IsCodec(codec, "hvc1") || IsCodec(codec, "hev1")) return 1;
    if (IsCodec(codec, "vp09")) {
        RegisterVP9();
        return VTIsHardwareDecodeSupported(ShellVP9);
    }
    if (IsCodec(codec, "av01")) return VTIsHardwareDecodeSupported(ShellAV1);
    return IsAAC(codec) || IsMP3(codec) || Is(codec, "opus");
}

// The format description of a video track: its decoder configuration as
// the sample description's extension atom.
CMFormatDescriptionRef ShellVideoFormat(ShellTrack t) {
    if (!t.config || t.configSize <= 0) return NULL;
    CMVideoCodecType type;
    NSString *box;
    if (IsCodec(t.codec, "avc1") || IsCodec(t.codec, "avc3")) {
        type = kCMVideoCodecType_H264;
        box = @"avcC";
    } else if (IsCodec(t.codec, "hvc1") || IsCodec(t.codec, "hev1")) {
        type = kCMVideoCodecType_HEVC;
        box = @"hvcC";
    } else if (IsCodec(t.codec, "vp09")) {
        RegisterVP9();
        type = ShellVP9;
        box = @"vpcC";
    } else if (IsCodec(t.codec, "av01")) {
        type = ShellAV1;
        box = @"av1C";
    } else {
        return NULL;
    }
    NSDictionary *extensions = @{
        (__bridge NSString *)kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms:
            @{box: [NSData dataWithBytes:t.config length:t.configSize]},
    };
    CMFormatDescriptionRef desc = NULL;
    OSStatus status = CMVideoFormatDescriptionCreate(kCFAllocatorDefault, type, t.width, t.height,
                                                     (__bridge CFDictionaryRef)extensions, &desc);
    return status == noErr ? desc : NULL;
}

// The format description of an audio track: AAC (its ES_Descriptor is the
// magic cookie), MP3, or Opus (its OpusHead).
CMFormatDescriptionRef ShellAudioFormat(ShellTrack t) {
    AudioStreamBasicDescription asbd = {0};
    asbd.mSampleRate = t.sampleRate > 0 ? t.sampleRate : 44100;
    asbd.mChannelsPerFrame = MAX(t.channels, 1);
    BOOL cookie = NO;
    if (Is(t.codec, "opus")) {
        asbd.mFormatID = kAudioFormatOpus;
        asbd.mSampleRate = 48000;
        asbd.mFramesPerPacket = 960; // (20 ms, what streams use)
        cookie = YES;
    } else if (IsAAC(t.codec)) {
        if (Is(t.codec, "mp4a.40.5")) {
            asbd.mFormatID = kAudioFormatMPEG4AAC_HE;
            asbd.mFramesPerPacket = 2048;
        } else if (Is(t.codec, "mp4a.40.29")) {
            asbd.mFormatID = kAudioFormatMPEG4AAC_HE_V2;
            asbd.mFramesPerPacket = 2048;
        } else {
            asbd.mFormatID = kAudioFormatMPEG4AAC;
            asbd.mFramesPerPacket = 1024;
        }
        cookie = YES;
    } else if (IsMP3(t.codec)) {
        asbd.mFormatID = kAudioFormatMPEGLayer3;
        asbd.mFramesPerPacket = asbd.mSampleRate < 32000 ? 576 : 1152; // (MPEG-2's frames are half as long)
    } else {
        return NULL;
    }
    size_t size = cookie && t.config && t.configSize > 0 ? (size_t)t.configSize : 0;
    CMFormatDescriptionRef desc = NULL;
    OSStatus status = CMAudioFormatDescriptionCreate(kCFAllocatorDefault, &asbd, 0, NULL, size, size ? t.config : NULL, NULL, &desc);
    return status == noErr ? desc : NULL;
}

@interface ShellVideoTrack : NSObject
@property(nonatomic) BOOL video;
@property(nonatomic) int32_t timescale;
@property(nonatomic, strong) id format; // CMFormatDescriptionRef, nil: not decoded
@end
@implementation ShellVideoTrack
@end

static ShellVideoTrack *NewTrack(ShellTrack t) {
    ShellVideoTrack *track = [ShellVideoTrack new];
    track.video = t.video != 0;
    track.timescale = (int32_t)MIN(MAX(t.timescale, 1), INT32_MAX);
    CMFormatDescriptionRef format = track.video ? ShellVideoFormat(t) : ShellAudioFormat(t);
    if (format) track.format = (__bridge_transfer id)format;
    return track;
}

// SampleBuffer copies a sample (valid during the call) into a sample buffer.
static CMSampleBufferRef SampleBuffer(ShellSample s, ShellVideoTrack *track) {
    if (!track.format || !s.data || s.size <= 0) return NULL;
    CMBlockBufferRef block = NULL;
    if (CMBlockBufferCreateWithMemoryBlock(kCFAllocatorDefault, NULL, s.size, kCFAllocatorDefault, NULL, 0, s.size,
                                           kCMBlockBufferAssureMemoryNowFlag, &block) != kCMBlockBufferNoErr) {
        return NULL;
    }
    if (CMBlockBufferReplaceDataBytes(s.data, block, 0, s.size) != kCMBlockBufferNoErr) {
        CFRelease(block);
        return NULL;
    }
    CMSampleTimingInfo timing = {
        .duration = CMTimeMake(s.duration, track.timescale),
        .presentationTimeStamp = CMTimeMake(s.pts, track.timescale),
        .decodeTimeStamp = CMTimeMake(s.dts, track.timescale),
    };
    size_t size = s.size;
    CMSampleBufferRef buffer = NULL;
    OSStatus status = CMSampleBufferCreateReady(kCFAllocatorDefault, block, (__bridge CMFormatDescriptionRef)track.format,
                                                1, 1, &timing, 1, &size, &buffer);
    CFRelease(block);
    if (status != noErr) return NULL;
    if (track.video) {
        if (!s.sync || s.preroll) {
            CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(buffer, true);
            if (attachments && CFArrayGetCount(attachments) > 0) {
                CFMutableDictionaryRef dict = (CFMutableDictionaryRef)CFArrayGetValueAtIndex(attachments, 0);
                if (!s.sync) CFDictionarySetValue(dict, kCMSampleAttachmentKey_NotSync, kCFBooleanTrue);
                if (s.preroll) CFDictionarySetValue(dict, kCMSampleAttachmentKey_DoNotDisplay, kCFBooleanTrue);
            }
        }
    } else if (s.preroll) {
        // decoded (the next frame overlaps it), not heard
        CFDictionaryRef trim = CMTimeCopyAsDictionary(timing.duration, kCFAllocatorDefault);
        CMSetAttachment(buffer, kCMSampleBufferAttachmentKey_TrimDurationAtStart, trim, kCMAttachmentMode_ShouldNotPropagate);
        CFRelease(trim);
    }
    return buffer;
}

@interface ShellVideo : NSObject
@property(nonatomic, strong) AVSampleBufferDisplayLayer *layer;
@property(nonatomic, strong) AVSampleBufferAudioRenderer *audio;
@property(nonatomic, strong) AVSampleBufferRenderSynchronizer *synchronizer;
// The renderers are fed and driven on this queue, in the order of calls.
@property(nonatomic, strong) dispatch_queue_t queue;
@property(nonatomic, strong) NSArray<ShellVideoTrack *> *tracks; // (guarded by self)
@property(nonatomic) float rate;
@property(nonatomic) BOOL closed;
@end
@implementation ShellVideo
- (ShellVideoTrack *)track:(int)index {
    @synchronized (self) {
        return index >= 0 && index < (int)self.tracks.count ? self.tracks[index] : nil;
    }
}
@end

void *ShellVideoCreate(const ShellTrack *tracks, int count) {
    @autoreleasepool {
        ShellVideo *v = [ShellVideo new];
        v.queue = dispatch_queue_create("go-shell.video", DISPATCH_QUEUE_SERIAL);
        v.synchronizer = [AVSampleBufferRenderSynchronizer new];
        NSMutableArray *list = [NSMutableArray arrayWithCapacity:count];
        BOOL hasVideo = NO, hasAudio = NO;
        for (int i = 0; i < count; i++) {
            ShellVideoTrack *t = NewTrack(tracks[i]);
            hasVideo = hasVideo || (t.format && t.video);
            hasAudio = hasAudio || (t.format && !t.video);
            [list addObject:t];
        }
        v.tracks = list;
        if (hasVideo) {
            // (on a Go thread, which has no run loop to commit an implicit
            // transaction)
            [CATransaction begin];
            [CATransaction setDisableActions:YES];
            v.layer = [AVSampleBufferDisplayLayer layer];
            v.layer.videoGravity = AVLayerVideoGravityResizeAspect;
            [CATransaction commit];
            [v.synchronizer addRenderer:v.layer.sampleBufferRenderer];
        }
        if (hasAudio) {
            v.audio = [AVSampleBufferAudioRenderer new];
            [v.synchronizer addRenderer:v.audio];
        }
        return (__bridge_retained void *)v;
    }
}

void ShellVideoEnqueue(void *ptr, int index, const ShellSample *samples, int count) {
    @autoreleasepool {
        ShellVideo *v = (__bridge ShellVideo *)ptr;
        ShellVideoTrack *track = [v track:index];
        if (!track.format) return;
        NSMutableArray *buffers = [NSMutableArray arrayWithCapacity:count];
        for (int i = 0; i < count; i++) {
            CMSampleBufferRef b = SampleBuffer(samples[i], track);
            if (b) [buffers addObject:(__bridge_transfer id)b];
        }
        BOOL video = track.video;
        dispatch_async(v.queue, ^{
            if (v.closed) return;
            if (video && v.layer) {
                AVSampleBufferVideoRenderer *r = v.layer.sampleBufferRenderer;
                if (r.status == AVQueuedSampleBufferRenderingStatusFailed) [r flush]; // (start again at the next key frame)
                for (id b in buffers) [r enqueueSampleBuffer:(__bridge CMSampleBufferRef)b];
            } else if (!video && v.audio) {
                if (v.audio.status == AVQueuedSampleBufferRenderingStatusFailed) [v.audio flush];
                for (id b in buffers) [v.audio enqueueSampleBuffer:(__bridge CMSampleBufferRef)b];
            }
        });
    }
}

void ShellVideoFlush(void *ptr) {
    ShellVideo *v = (__bridge ShellVideo *)ptr;
    dispatch_async(v.queue, ^{
        if (v.closed) return;
        [v.layer.sampleBufferRenderer flush];
        [v.audio flush];
    });
}

void ShellVideoReformat(void *ptr, int index, ShellTrack t) {
    @autoreleasepool {
        ShellVideo *v = (__bridge ShellVideo *)ptr;
        ShellVideoTrack *next = NewTrack(t);
        @synchronized (v) {
            if (index < 0 || index >= (int)v.tracks.count || v.tracks[index].video != next.video) return;
            NSMutableArray *tracks = [v.tracks mutableCopy];
            tracks[index] = next;
            v.tracks = tracks;
        }
    }
}

// A clock that runs on, as the caller's does, is left alone.
void ShellVideoPlayback(void *ptr, double time, double rate, double volume, int muted) {
    ShellVideo *v = (__bridge ShellVideo *)ptr;
    dispatch_async(v.queue, ^{
        if (v.closed) return;
        v.audio.volume = (float)volume;
        v.audio.muted = muted != 0;
        float r = (float)rate;
        double now = CMTimeGetSeconds([v.synchronizer currentTime]);
        if (r != v.rate || r == 0 || !isfinite(now) || fabs(now - time) > 0.1) {
            [v.synchronizer setRate:r time:CMTimeMakeWithSeconds(time, 90000)];
            v.rate = r;
        }
    });
}

void *ShellVideoLayer(void *ptr) {
    ShellVideo *v = (__bridge ShellVideo *)ptr;
    return (__bridge void *)v.layer;
}

void ShellVideoRelease(void *ptr) {
    ShellVideo *v = (__bridge_transfer ShellVideo *)ptr;
    dispatch_async(v.queue, ^{
        if (v.closed) return;
        v.closed = YES;
        [v.synchronizer setRate:0 time:kCMTimeZero];
        if (v.layer) {
            [v.layer.sampleBufferRenderer flush];
            [v.synchronizer removeRenderer:v.layer.sampleBufferRenderer atTime:kCMTimeZero completionHandler:nil];
        }
        if (v.audio) {
            [v.audio flush];
            [v.synchronizer removeRenderer:v.audio atTime:kCMTimeZero completionHandler:nil];
        }
    });
    if (v.layer) {
        dispatch_async(dispatch_get_main_queue(), ^{ [v.layer removeFromSuperlayer]; });
    }
}
