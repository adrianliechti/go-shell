#pragma once

#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>

// The strings and icon bytes are borrowed for the duration of the call.
typedef struct {
    const char *url, *title, *environment, *appMenu, *fileMenu;
    bool debug, hidden, zoomCommands, closeCommands, microphone;
    int titleBarHeight;
    uintptr_t shutdownContext, openContext;

    const char *trayURL, *trayTooltip, *trayEnvironment, *trayMenu;
    const void *trayIcon;
    size_t trayIconLength;
    int trayWidth, trayHeight;
    bool preloadTrayPopover, systemEvents;
} ShellAppOptions;

typedef struct {
    int x, y, width, height;
} ShellFrame;

typedef struct {
    int top, right, bottom, left;
} ShellInsets;

typedef struct {
    uintptr_t hooks;
    const char *url, *title, *loading, *consoleScript;
    uint32_t background;
    int width, height, minWidth, minHeight, maxWidth, maxHeight;
    bool sized, ownTitle, fixed, overlay, microphone;
    bool auxiliary, hideOnClose, focusEvents, pageEvents;
    bool keepInWorkArea, noSavedPlacement;
    ShellInsets insets;
    bool positioned;
    int x, y;
    bool floating, hidden, frameless, transparent, alwaysOnTop, skipTaskbar, noActivate;
    bool external;
} ShellWindowOptions;

bool ShellRun(const ShellAppOptions *options);
void ShellScheduleMain(void);
void ShellQuit(void);
void ShellPickPaths(const char *title, const char *name, const char *extensions, bool folder, bool multiple, bool save, uintptr_t ctx);
void ShellMessage(const char *title, const char *message, bool confirm, uintptr_t ctx);
void ShellSetTrayMenu(const char *items);
bool ShellToggleTrayPopover(void);
void ShellContextMenu(const char *items, uintptr_t ctx);
void ShellDragFiles(const char *names, const void *image, size_t length, uintptr_t ctx);

uintptr_t ShellOpenWindow(const ShellWindowOptions *options);
bool ShellRaiseMainWindow(void);
void ShellWindowShow(uintptr_t window, bool activate);
void ShellWindowHide(uintptr_t window);
void ShellWindowClose(uintptr_t window);
bool ShellWindowVisible(uintptr_t window);
ShellFrame ShellWindowBounds(uintptr_t window);
void ShellWindowSetBounds(uintptr_t window, ShellFrame frame);
void ShellWindowClickThrough(uintptr_t window, bool enabled);
void ShellWindowRegions(uintptr_t window, const ShellFrame *regions, size_t count);
bool ShellWindowBadge(uintptr_t window, const void *png, size_t len, const char *description);
bool ShellWindowNavigate(uintptr_t window, const char *url);
void ShellWindowStatus(uintptr_t window, const char *html);
