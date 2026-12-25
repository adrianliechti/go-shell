package shell

/*
#import <Cocoa/Cocoa.h>

static bool systemDarkMode(void) {
    @autoreleasepool {
        return [[NSUserDefaults.standardUserDefaults stringForKey:@"AppleInterfaceStyle"] isEqual:@"Dark"];
    }
}
*/
import "C"

func darkMode() bool { return bool(C.systemDarkMode()) }

//export shellSystemEvent
func shellSystemEvent(value C.int) {
	if fn := darwinApp.opts.OnSystemEvent; fn != nil {
		darwinApp.systemEvents.post(func() { fn(SystemEvent(value)) })
	}
}
