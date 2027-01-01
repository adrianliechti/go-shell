#pragma once
#import <CoreMedia/CoreMedia.h>
#include "video_darwin.h"

// The format descriptions of tracks; NULL for one that isn't decoded.
CMFormatDescriptionRef ShellVideoFormat(ShellTrack t);
CMFormatDescriptionRef ShellAudioFormat(ShellTrack t);
