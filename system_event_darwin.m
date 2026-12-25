#import "shell_app_darwin.h"

extern void shellSystemEvent(int event);

// Values match SystemEvent in system_event.go.
enum {
    ThemeChanged = 1, SessionLocked, SessionUnlocked, SessionConnected,
    SessionDisconnected, SystemSuspending, SystemResumed
};

@implementation ShellApp (SystemEvents)

- (void)observeSystemEvents {
    NSNotificationCenter *workspace = NSWorkspace.sharedWorkspace.notificationCenter;
    for (NSString *name in @[NSWorkspaceWillSleepNotification, NSWorkspaceDidWakeNotification,
                             NSWorkspaceSessionDidBecomeActiveNotification, NSWorkspaceSessionDidResignActiveNotification]) {
        [workspace addObserver:self selector:@selector(systemEvent:) name:name object:nil];
    }
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(systemEvent:)
                                              name:NSSystemColorsDidChangeNotification object:nil];
    // Lock and unlock are best-effort distributed notifications. They can
    // come from other processes and are never used for access control.
    for (NSString *name in @[@"com.apple.screenIsLocked", @"com.apple.screenIsUnlocked",
                             @"AppleInterfaceThemeChangedNotification"]) {
        [NSDistributedNotificationCenter.defaultCenter addObserver:self selector:@selector(systemEvent:)
            name:name object:nil suspensionBehavior:NSNotificationSuspensionBehaviorDeliverImmediately];
    }
}

- (void)stopSystemEvents {
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:self];
    [NSNotificationCenter.defaultCenter removeObserver:self name:NSSystemColorsDidChangeNotification object:nil];
    [NSDistributedNotificationCenter.defaultCenter removeObserver:self];
}

- (void)systemEvent:(NSNotification *)note {
    int event;
    if ([note.name isEqual:NSWorkspaceWillSleepNotification]) event = SystemSuspending;
    else if ([note.name isEqual:NSWorkspaceDidWakeNotification]) event = SystemResumed;
    else if ([note.name isEqual:NSWorkspaceSessionDidBecomeActiveNotification]) event = SessionConnected;
    else if ([note.name isEqual:NSWorkspaceSessionDidResignActiveNotification]) event = SessionDisconnected;
    else if ([note.name isEqual:@"com.apple.screenIsLocked"]) event = SessionLocked;
    else if ([note.name isEqual:@"com.apple.screenIsUnlocked"]) event = SessionUnlocked;
    else event = ThemeChanged;

    // A workspace notification can arrive on a different thread.
    dispatch_async(dispatch_get_main_queue(), ^{
        if (self == ShellCurrentApp() && !self.shutdownStarted) shellSystemEvent(event);
    });
}
@end
