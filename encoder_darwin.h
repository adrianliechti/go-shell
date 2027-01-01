#pragma once
#include <stdint.h>

typedef struct {
    int profile; // 66, 77 or 100
    int width, height;
    int32_t timescale;
    int bitrate, constant;
    double framerate;
    int lowLatency, fullRange;
} ShellEncoding;

// ShellPacket is an encoded picture; its pointers are valid until the next
// call for its encoder.
typedef struct {
    const uint8_t *data, *config;
    int size, configSize;
    int64_t pts;
    int sync;
} ShellPacket;

// ShellEncoderCreate returns NULL, and the status, when it can't.
void *ShellEncoderCreate(ShellEncoding e, int *status);
int ShellEncoderEncode(void *encoder, const uint8_t *pixels, int stride, int64_t pts, uint32_t duration, int key);
int ShellEncoderFlush(void *encoder);
// ShellEncoderNext takes the next encoded picture, 0 without one.
int ShellEncoderNext(void *encoder, ShellPacket *out);
void ShellEncoderRelease(void *encoder);
