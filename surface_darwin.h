#include <stdint.h>

typedef struct {
    int x, y, width, height;
} ShellRect;

// An item shows a buffer, or a video's frames (video, fitted by fit:
// 0 contain, 1 cover, 2 fill).
typedef struct {
    ShellRect bounds;
    void *buffer;
    void *video;
    int fit;
} ShellItem;

void *ShellOverlayCreate(void *webView);
void ShellOverlayRelease(void *overlay);
void *ShellSurfaceCreate(void *overlay);
void ShellSurfacePresent(void *surface, ShellRect bounds, const ShellItem *items, int count);
void ShellSurfaceRelease(void *surface);
void *ShellBufferCreate(int width, int height, void *previous);
int ShellBufferWrite(void *buffer, ShellRect area, const uint8_t *pixels, int stride);
void ShellBufferFinish(void *buffer);
void ShellBufferRelease(void *buffer);
