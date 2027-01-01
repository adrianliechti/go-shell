#pragma once
#include <stdint.h>

typedef struct {
    int video;
    const char *codec;
    const uint8_t *config;
    int configSize;
    uint32_t timescale;
    int width, height;
    double sampleRate;
    int channels;
} ShellTrack;

typedef struct {
    const uint8_t *data;
    int size;
    int64_t dts, pts;
    uint32_t duration;
    int sync, preroll;
} ShellSample;

void *ShellVideoCreate(const ShellTrack *tracks, int count);
void ShellVideoEnqueue(void *video, int track, const ShellSample *samples, int count);
void ShellVideoFlush(void *video);
void ShellVideoReformat(void *video, int track, ShellTrack t);
void ShellVideoPlayback(void *video, double time, double rate, double volume, int muted);
void ShellVideoRelease(void *video);
// ShellVideoLayer is the video's display layer (borrowed), or NULL
// without video.
void *ShellVideoLayer(void *video);
int ShellDecodes(const char *codec);
