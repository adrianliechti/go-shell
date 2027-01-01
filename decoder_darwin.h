#pragma once
#include "video_darwin.h"

// ShellDecoded is a decoded picture or audio. ShellDecodedTake copies what ref
// holds and releases it.
typedef struct {
    int width, height, stride, wide; // wide: 16-bit samples
    double sampleRate;
    int channels, frames;
    void *ref;
} ShellDecoded;

int ShellCanDecode(const char *codec);
// ShellDecoderCreate returns NULL, and the status, when it can't.
void *ShellDecoderCreate(ShellTrack t, int depth, int lowLatency, int fullRange, int *status);
// ShellDecoderDecode decodes a sample to at most one frame (whose ref is
// NULL without one). opusFrames is how many frames an Opus packet has.
int ShellDecoderDecode(void *decoder, ShellSample s, int opusFrames, ShellDecoded *out);
void ShellDecoderFlush(void *decoder);
void ShellDecoderRelease(void *decoder);
void ShellDecodedTake(ShellDecoded f, void *dst);
