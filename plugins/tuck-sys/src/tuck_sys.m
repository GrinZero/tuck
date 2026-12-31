#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>
#import <objc/message.h>
#import <objc/runtime.h>

#include <math.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

static char *tuck_strdup_nsstring(NSString *str, const char *fallback) {
    const char *cstr = str ? [str UTF8String] : NULL;
    if (!cstr) {
        cstr = fallback ? fallback : "";
    }
    return strdup(cstr);
}

// =========================================================================
// 1. KeepAwake (IOKit IOPMAssertion + IOPowerSources)
// =========================================================================

int32_t tuck_iopm_acquire(const char *assertion_type, const char *reason, uint32_t *out_id) {
    if (!assertion_type || !reason || !out_id) {
        return -1;
    }
    CFStringRef cfType = CFStringCreateWithCString(kCFAllocatorDefault, assertion_type, kCFStringEncodingUTF8);
    CFStringRef cfReason = CFStringCreateWithCString(kCFAllocatorDefault, reason, kCFStringEncodingUTF8);
    if (!cfType || !cfReason) {
        if (cfType) CFRelease(cfType);
        if (cfReason) CFRelease(cfReason);
        return -2;
    }
    IOPMAssertionID aid = kIOPMNullAssertionID;
    IOReturn ret = IOPMAssertionCreateWithName(cfType, kIOPMAssertionLevelOn, cfReason, &aid);
    CFRelease(cfType);
    CFRelease(cfReason);
    if (ret == kIOReturnSuccess) {
        *out_id = (uint32_t)aid;
    }
    return (int32_t)ret;
}

int32_t tuck_iopm_release(uint32_t assertion_id) {
    if (assertion_id == 0) {
        return 0;
    }
    return (int32_t)IOPMAssertionRelease((IOPMAssertionID)assertion_id);
}

void tuck_iops_read_power(int32_t *has_battery, int32_t *percent, int32_t *on_ac) {
    if (!has_battery || !percent || !on_ac) {
        return;
    }
    *has_battery = 0;
    *percent = 100;
    *on_ac = 1;

    CFTypeRef blob = IOPSCopyPowerSourcesInfo();
    if (!blob) {
        return;
    }
    CFArrayRef sources = IOPSCopyPowerSourcesList(blob);
    if (!sources) {
        CFRelease(blob);
        return;
    }
    CFIndex count = CFArrayGetCount(sources);
    for (CFIndex i = 0; i < count; i++) {
        CFTypeRef ps = CFArrayGetValueAtIndex(sources, i);
        if (!ps) {
            continue;
        }
        CFDictionaryRef desc = IOPSGetPowerSourceDescription(blob, ps);
        if (!desc || CFGetTypeID(desc) != CFDictionaryGetTypeID()) {
            continue;
        }
        CFTypeRef state = CFDictionaryGetValue(desc, CFSTR(kIOPSPowerSourceStateKey));
        if (state && CFGetTypeID(state) == CFStringGetTypeID()) {
            if (CFEqual(state, CFSTR(kIOPSBatteryPowerValue))) {
                *on_ac = 0;
            } else if (CFEqual(state, CFSTR(kIOPSACPowerValue))) {
                *on_ac = 1;
            }
        }
        CFTypeRef curCap = CFDictionaryGetValue(desc, CFSTR(kIOPSCurrentCapacityKey));
        CFTypeRef maxCap = CFDictionaryGetValue(desc, CFSTR(kIOPSMaxCapacityKey));
        if (curCap && maxCap &&
            CFGetTypeID(curCap) == CFNumberGetTypeID() &&
            CFGetTypeID(maxCap) == CFNumberGetTypeID()) {
            int cur = 0, maxVal = 0;
            if (CFNumberGetValue((CFNumberRef)curCap, kCFNumberIntType, &cur) &&
                CFNumberGetValue((CFNumberRef)maxCap, kCFNumberIntType, &maxVal) &&
                maxVal > 0) {
                *has_battery = 1;
                long long pctLL = ((long long)cur * 100LL) / (long long)maxVal;
                int pct = (int)pctLL;
                if (pct < 0) pct = 0;
                if (pct > 100) pct = 100;
                *percent = pct;
            }
        }
    }
    CFRelease(sources);
    CFRelease(blob);
}

// =========================================================================
// 2. Capture & Pin (ScreenCaptureAccess + Window Snap + NSPasteboard)
// =========================================================================

int32_t tuck_capture_preflight_access(void) {
    if (@available(macOS 10.15, *)) {
        return CGPreflightScreenCaptureAccess() ? 1 : 0;
    }
    return 1;
}

char *tuck_capture_list_windows_json(void) {
    @autoreleasepool {
        CFArrayRef list = NULL;
        @try {
            list = CGWindowListCopyWindowInfo(
                kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
                kCGNullWindowID
            );
            if (!list) {
                return strdup("[]");
            }
            NSMutableArray *result = [NSMutableArray array];
            NSArray *arr = (__bridge NSArray *)list;
            for (id winObj in arr) {
                if (![winObj isKindOfClass:[NSDictionary class]]) {
                    continue;
                }
                NSDictionary *win = (NSDictionary *)winObj;
                id layerObj = win[(id)kCGWindowLayer];
                if (![layerObj isKindOfClass:[NSNumber class]] || [(NSNumber *)layerObj intValue] != 0) {
                    continue;
                }
                id alphaObj = win[(id)kCGWindowAlpha];
                if ([alphaObj isKindOfClass:[NSNumber class]] && [(NSNumber *)alphaObj doubleValue] <= 0.01) {
                    continue;
                }
                id boundsObj = win[(id)kCGWindowBounds];
                CGRect rect = CGRectZero;
                if (![boundsObj isKindOfClass:[NSDictionary class]] ||
                    !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &rect)) {
                    continue;
                }
                if (!isfinite(rect.origin.x) || !isfinite(rect.origin.y) ||
                    !isfinite(rect.size.width) || !isfinite(rect.size.height)) {
                    continue;
                }
                if (rect.size.width < 80 || rect.size.height < 60) {
                    continue;
                }
                id ownerObj = win[(id)kCGWindowOwnerName];
                id titleObj = win[(id)kCGWindowName];
                NSString *owner = [ownerObj isKindOfClass:[NSString class]] ? (NSString *)ownerObj : @"";
                NSString *title = [titleObj isKindOfClass:[NSString class]] ? (NSString *)titleObj : @"";
                [result addObject:@{
                    @"owner": owner,
                    @"title": title,
                    @"x": @((int)rect.origin.x),
                    @"y": @((int)rect.origin.y),
                    @"width": @((int)rect.size.width),
                    @"height": @((int)rect.size.height),
                }];
            }
            NSData *data = [NSJSONSerialization dataWithJSONObject:result options:0 error:nil];
            if (!data) {
                return strdup("[]");
            }
            NSString *str = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
            return tuck_strdup_nsstring(str, "[]");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("[]");
        } @finally {
            if (list) {
                CFRelease(list);
            }
        }
    }
}

int32_t tuck_capture_copy_png_clipboard(const void *bytes, uint64_t len) {
    if (!bytes || len == 0 || len > (256ULL * 1024ULL * 1024ULL)) {
        return 0;
    }
    @autoreleasepool {
        @try {
            NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)len];
            if (!data) {
                return 0;
            }
            NSPasteboard *pb = [NSPasteboard generalPasteboard];
            if (!pb) {
                return 0;
            }
            [pb clearContents];
            BOOL ok = [pb setData:data forType:NSPasteboardTypePNG];
            return ok ? 1 : 0;
        } @catch (NSException *ex) {
            (void)ex;
            return 0;
        }
    }
}

void tuck_free_cstring(char *ptr) {
    if (ptr) {
        free(ptr);
    }
}

// =========================================================================
// 3. macOS TCC Permission Requests & App Bundle File-URL Drag Verification
// =========================================================================

int32_t tuck_permission_accessibility_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

int32_t tuck_permission_request_accessibility(void) {
    @autoreleasepool {
        @try {
            NSDictionary *opts = @{(__bridge id)kAXTrustedCheckOptionPrompt: @YES};
            Boolean trusted = AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
            return trusted ? 1 : 0;
        } @catch (NSException *ex) {
            (void)ex;
            return 0;
        }
    }
}

// Returns 1 = granted, 0 = denied, 2 = unknown.
int32_t tuck_permission_input_monitoring_status(void) {
    if (@available(macOS 10.15, *)) {
        IOHIDAccessType access = IOHIDCheckAccess(kIOHIDRequestTypeListenEvent);
        if (access == kIOHIDAccessTypeGranted) {
            return 1;
        }
        if (access == kIOHIDAccessTypeDenied) {
            return 0;
        }
        return 2;
    }
    return 1;
}

int32_t tuck_permission_request_input_monitoring(void) {
    if (@available(macOS 10.15, *)) {
        bool ok = IOHIDRequestAccess(kIOHIDRequestTypeListenEvent);
        if (ok) {
            return 1;
        }
        return IOHIDCheckAccess(kIOHIDRequestTypeListenEvent) == kIOHIDAccessTypeGranted ? 1 : 0;
    }
    return 1;
}

char *tuck_app_bundle_path_cstring(void) {
    @autoreleasepool {
        @try {
            NSString *bundlePath = [[NSBundle mainBundle] bundlePath];
            if (bundlePath && [bundlePath hasSuffix:@".app"]) {
                return tuck_strdup_nsstring(bundlePath, "");
            }
            return strdup("");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("");
        }
    }
}

// Verifies AppKit file-URL drag pasteboard payload on an isolated private NSPasteboard
// (never touches generalPasteboard or TCC). Mirrors NSDraggingItem(pasteboardWriter: NSURL).
char *tuck_probe_file_url_pasteboard_json(const char *path_utf8) {
    @autoreleasepool {
        NSPasteboard *pb = nil;
        @try {
            if (!path_utf8 || path_utf8[0] == '\0') {
                return strdup("{\"ok\":false,\"error\":\"empty path\"}");
            }
            NSString *path = [NSString stringWithUTF8String:path_utf8];
            if (!path || path.length == 0) {
                return strdup("{\"ok\":false,\"error\":\"invalid utf8 path\"}");
            }
            NSURL *url = [NSURL fileURLWithPath:path];
            if (!url) {
                return strdup("{\"ok\":false,\"error\":\"failed to build NSURL\"}");
            }

            pb = [NSPasteboard pasteboardWithUniqueName];
            if (!pb) {
                return strdup("{\"ok\":false,\"error\":\"pasteboardWithUniqueName returned nil\"}");
            }
            [pb clearContents];
            BOOL wrote = [pb writeObjects:@[url]];

            NSMutableArray<NSString *> *typesOut = [NSMutableArray array];
            for (id t in (pb.types ?: @[])) {
                if ([t isKindOfClass:[NSString class]]) {
                    [typesOut addObject:(NSString *)t];
                }
            }
            NSString *fileURLString = [pb stringForType:NSPasteboardTypeFileURL] ?: @"";
            NSArray<NSURL *> *readURLs = [pb readObjectsForClasses:@[[NSURL class]]
                                                           options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
            NSString *resolvedPath = (readURLs.count > 0 && readURLs.firstObject.path) ? readURLs.firstObject.path : @"";
            BOOL hasFileURL = fileURLString.length > 0 && [fileURLString hasPrefix:@"file://"];
            NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:path];
            NSSize iconSize = icon ? icon.size : NSZeroSize;
            int iconW = isfinite(iconSize.width) ? (int)iconSize.width : 0;
            int iconH = isfinite(iconSize.height) ? (int)iconSize.height : 0;

            NSDictionary *payload = @{
                @"ok": [NSNumber numberWithBool:(BOOL)(wrote && hasFileURL && resolvedPath.length > 0)],
                @"wrote": [NSNumber numberWithBool:wrote],
                @"has_file_url": [NSNumber numberWithBool:hasFileURL],
                @"file_url": fileURLString,
                @"resolved_path": resolvedPath,
                @"types": typesOut,
                @"icon_width": @(iconW),
                @"icon_height": @(iconH),
            };
            NSData *jsonData = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
            if (!jsonData) {
                return strdup("{\"ok\":false,\"error\":\"json encode failed\"}");
            }
            NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
            return tuck_strdup_nsstring(jsonStr, "{\"ok\":false}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{\"ok\":false,\"error\":\"native exception\"}");
        } @finally {
            if (pb) {
                @try {
                    [pb releaseGlobally];
                } @catch (NSException *ex) {
                    (void)ex;
                }
                pb = nil;
            }
        }
    }
}

// =========================================================================
// 4. Native NSDraggingSource Enhancement for .app Bundle Drag Capsules
//    + Live AppKit NSWindow Synthetic-NSEvent Drag E2E Verifier
// =========================================================================

typedef NSDragOperation (*TuckOrigDragMaskIMP)(id, SEL, NSDraggingSession *, NSDraggingContext);
static TuckOrigDragMaskIMP gOrigNsgoDragMaskIMP = NULL;

static BOOL tuckSessionCarriesAppBundle(NSDraggingSession *session) {
    @try {
        if (!session) return NO;
        NSPasteboard *pb = session.draggingPasteboard;
        if (!pb) return NO;
        NSString *urlStr = [pb stringForType:NSPasteboardTypeFileURL];
        if ([urlStr isKindOfClass:[NSString class]] && ([urlStr hasSuffix:@".app"] || [urlStr hasSuffix:@".app/"])) {
            return YES;
        }
        NSArray<NSURL *> *urls = [pb readObjectsForClasses:@[[NSURL class]]
                                                   options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
        for (NSURL *u in urls) {
            if (u.path && [u.path hasSuffix:@".app"]) {
                return YES;
            }
        }
        return NO;
    } @catch (NSException *ex) {
        (void)ex;
        return NO;
    }
}

static NSDragOperation tuckWrappedDragMask(id self, SEL _cmd, NSDraggingSession *session, NSDraggingContext context) {
    @try {
        NSDragOperation mask = NSDragOperationCopy | NSDragOperationLink;
        if (gOrigNsgoDragMaskIMP) {
            mask = gOrigNsgoDragMaskIMP(self, _cmd, session, context);
        }
        // For .app bundle drags where Move is intentionally disabled, include NSDragOperationGeneric
        // alongside Copy | Link so macOS System Settings NSTableView drop validators accept Copy or Generic
        // without ever offering NSDragOperationMove (which could move /Applications/Tuck.app out of /Applications).
        if (tuckSessionCarriesAppBundle(session) && ((mask & NSDragOperationMove) == 0)) {
            mask |= (NSDragOperationCopy | NSDragOperationLink | NSDragOperationGeneric);
        }
        return mask;
    } @catch (NSException *ex) {
        (void)ex;
        return NSDragOperationCopy;
    }
}

static BOOL tuckIgnoreModifierKeysForDrag(id self, SEL _cmd, NSDraggingSession *session) {
    (void)self;
    (void)_cmd;
    return tuckSessionCarriesAppBundle(session);
}

int32_t tuck_drag_install_app_source_support(void) {
    __block int32_t ok = 0;
    void (^installBlock)(void) = ^{
        @autoreleasepool {
            @try {
                static BOOL installed = NO;
                if (installed) {
                    ok = 1;
                    return;
                }
                Class cls = NSClassFromString(@"NsgoView");
                if (!cls) {
                    return;
                }
                class_addProtocol(cls, @protocol(NSDraggingSource));

                SEL maskSel = @selector(draggingSession:sourceOperationMaskForDraggingContext:);
                Method m = class_getInstanceMethod(cls, maskSel);
                if (m) {
                    gOrigNsgoDragMaskIMP = (TuckOrigDragMaskIMP)method_getImplementation(m);
                    method_setImplementation(m, (IMP)tuckWrappedDragMask);
                } else {
                    class_addMethod(cls, maskSel, (IMP)tuckWrappedDragMask, "Q@:@q");
                }

                SEL ignoreSel = @selector(ignoreModifierKeysForDraggingSession:);
                if (!class_getInstanceMethod(cls, ignoreSel)) {
                    class_addMethod(cls, ignoreSel, (IMP)tuckIgnoreModifierKeysForDrag, "B@:@");
                }
                installed = YES;
                ok = 1;
            } @catch (NSException *ex) {
                (void)ex;
                ok = 0;
            }
        }
    };

    if ([NSThread isMainThread]) {
        installBlock();
    } else if (NSApp != nil) {
        dispatch_sync(dispatch_get_main_queue(), installBlock);
    }
    return ok;
}

// --- Isolated Live AppKit NSWindow Drop Target (identical to macOS System Settings Privacy list) ---

@interface TuckMockDraggingInfo : NSObject <NSDraggingInfo>
@property (nonatomic, strong) NSPasteboard *mockPasteboard;
@property (nonatomic, assign) NSDragOperation mockSourceMask;
@property (nonatomic, strong) NSWindow *mockDestWindow;
@property (nonatomic, assign) NSPoint mockLocation;
@property (nonatomic, strong) id mockSource;
@end

@implementation TuckMockDraggingInfo
- (NSWindow *)draggingDestinationWindow { return self.mockDestWindow; }
- (NSDragOperation)draggingSourceOperationMask { return self.mockSourceMask; }
- (NSPoint)draggingLocation { return self.mockLocation; }
- (NSPoint)draggedImageLocation { return self.mockLocation; }
- (NSImage *)draggedImage { return nil; }
- (NSPasteboard *)draggingPasteboard { return self.mockPasteboard; }
- (id)draggingSource { return self.mockSource; }
- (NSInteger)draggingSequenceNumber { return 1; }
- (void)slideDraggedImageTo:(NSPoint)screenPoint { (void)screenPoint; }
- (NSArray<NSString *> *)namesOfPromisedFilesDroppedAtDestination:(NSURL *)dropDestination {
    (void)dropDestination;
    return @[];
}
- (void)enumerateDraggingItemsWithOptions:(NSDraggingItemEnumerationOptions)enumOpts
                                  forView:(NSView *)view
                                  classes:(NSArray<Class> *)classArray
                            searchOptions:(NSDictionary<NSPasteboardReadingOptionKey, id> *)searchOptions
                               usingBlock:(void (^)(NSDraggingItem *, NSInteger, BOOL *))block {
    (void)enumOpts; (void)view; (void)classArray; (void)searchOptions; (void)block;
}
- (NSDraggingFormation)draggingFormation { return NSDraggingFormationNone; }
- (void)setDraggingFormation:(NSDraggingFormation)draggingFormation { (void)draggingFormation; }
- (BOOL)animatesToDestination { return NO; }
- (void)setAnimatesToDestination:(BOOL)animatesToDestination { (void)animatesToDestination; }
- (NSInteger)numberOfValidItemsForDrop { return 1; }
- (void)setNumberOfValidItemsForDrop:(NSInteger)numberOfValidItemsForDrop { (void)numberOfValidItemsForDrop; }
- (NSSpringLoadingHighlight)springLoadingHighlight { return NSSpringLoadingHighlightNone; }
- (void)resetSpringLoading {}
@end

@interface TuckSystemSettingsDropTargetView : NSView <NSDraggingDestination>
@property (nonatomic, copy) NSString *droppedAppPath;
@property (nonatomic, assign) NSDragOperation lastEnteredOp;
@property (nonatomic, assign) BOOL didPerformDrop;
@end

@implementation TuckSystemSettingsDropTargetView
- (instancetype)initWithFrame:(NSRect)frameRect {
    self = [super initWithFrame:frameRect];
    if (self) {
        // Exact drag types registered by macOS System Settings -> Privacy & Security lists.
        [self registerForDraggedTypes:@[@"NSFilenamesPboardType", NSPasteboardTypeFileURL]];
    }
    return self;
}

- (NSArray<NSURL *> *)extractAppURLsFromInfo:(id<NSDraggingInfo>)sender {
    NSPasteboard *pb = [sender draggingPasteboard];
    if (!pb) return @[];
    NSMutableArray<NSURL *> *out = [NSMutableArray array];
    NSArray<NSURL *> *urls = [pb readObjectsForClasses:@[[NSURL class]]
                                               options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
    for (NSURL *u in urls) {
        if (u.path && [u.path hasSuffix:@".app"]) {
            [out addObject:u];
        }
    }
    if (out.count == 0) {
        id plist = [pb propertyListForType:@"NSFilenamesPboardType"];
        if ([plist isKindOfClass:[NSArray class]]) {
            for (id item in (NSArray *)plist) {
                if ([item isKindOfClass:[NSString class]] && [(NSString *)item hasSuffix:@".app"]) {
                    [out addObject:[NSURL fileURLWithPath:(NSString *)item]];
                }
            }
        }
    }
    return out;
}

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    NSDragOperation mask = [sender draggingSourceOperationMask];
    NSArray<NSURL *> *apps = [self extractAppURLsFromInfo:sender];
    if (apps.count == 0) {
        self.lastEnteredOp = NSDragOperationNone;
        return NSDragOperationNone;
    }
    // System Settings accepts Copy or Generic (never requires Move).
    if (mask & NSDragOperationCopy) {
        self.lastEnteredOp = NSDragOperationCopy;
        return NSDragOperationCopy;
    }
    if (mask & NSDragOperationGeneric) {
        self.lastEnteredOp = NSDragOperationGeneric;
        return NSDragOperationGeneric;
    }
    self.lastEnteredOp = NSDragOperationNone;
    return NSDragOperationNone;
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    NSArray<NSURL *> *apps = [self extractAppURLsFromInfo:sender];
    if (apps.count == 0) {
        return NO;
    }
    self.droppedAppPath = apps.firstObject.path ?: @"";
    self.didPerformDrop = YES;
    return YES;
}
@end

typedef NSDraggingSession *(*TuckOrigBeginDragIMP)(id, SEL, NSArray<NSDraggingItem *> *, NSEvent *, id<NSDraggingSource>);
static TuckOrigBeginDragIMP gProbeOrigBeginDragIMP = NULL;
static BOOL gProbeInMouseDragged = NO;
static NSMutableDictionary *gProbeResult = nil;

static NSView *tuckFindViewByAccessibilityID(NSView *root, NSString *targetID) {
    if (!root || !targetID) return nil;
    if ([[root accessibilityIdentifier] isEqualToString:targetID]) {
        return root;
    }
    for (NSView *sub in root.subviews) {
        NSView *found = tuckFindViewByAccessibilityID(sub, targetID);
        if (found) return found;
    }
    return nil;
}

static NSDraggingSession *tuckProbeBeginDrag(
    id self,
    SEL _cmd,
    NSArray<NSDraggingItem *> *items,
    NSEvent *event,
    id<NSDraggingSource> source
) {
    NSDraggingSession *session = nil;
    @try {
        if (gProbeOrigBeginDragIMP) {
            session = gProbeOrigBeginDragIMP(self, _cmd, items, event, source);
        }

        if (gProbeResult) {
            NSPasteboard *pb = session ? session.draggingPasteboard : nil;
            NSDragOperation outsideMask = 0;
            if (session && source && [source respondsToSelector:@selector(draggingSession:sourceOperationMaskForDraggingContext:)]) {
                outsideMask = [source draggingSession:session sourceOperationMaskForDraggingContext:NSDraggingContextOutsideApplication];
            }
            NSMutableArray<NSString *> *pbTypes = [NSMutableArray array];
            for (id t in (pb.types ?: @[])) {
                if ([t isKindOfClass:[NSString class]]) {
                    [pbTypes addObject:(NSString *)t];
                }
            }
            NSString *fileURLStr = pb ? ([pb stringForType:NSPasteboardTypeFileURL] ?: @"") : @"";
            id filenamesObj = pb ? [pb propertyListForType:@"NSFilenamesPboardType"] : nil;
            NSArray<NSString *> *filenames = [filenamesObj isKindOfClass:[NSArray class]] ? (NSArray<NSString *> *)filenamesObj : @[];
            NSArray<NSURL *> *readURLs = pb ? [pb readObjectsForClasses:@[[NSURL class]]
                                                                options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}] : @[];
            NSString *resolvedPath = (readURLs.count > 0 && readURLs.firstObject.path) ? readURLs.firstObject.path : @"";

            // Feed the EXACT live NSDraggingSession pasteboard + mask into a real AppKit
            // System-Settings-identical NSDraggingDestination view registered for NSFilenamesPboardType + public.file-url.
            NSWindow *dropWin = [[NSWindow alloc] initWithContentRect:NSMakeRect(-2000, -2000, 320, 200)
                                                            styleMask:NSWindowStyleMaskBorderless
                                                              backing:NSBackingStoreBuffered
                                                                defer:NO];
            [dropWin setReleasedWhenClosed:NO];
            NSDragOperation enteredOp = NSDragOperationNone;
            BOOL dropOK = NO;
            NSString *droppedPath = @"";
            @try {
                TuckSystemSettingsDropTargetView *dropView = [[TuckSystemSettingsDropTargetView alloc] initWithFrame:NSMakeRect(0, 0, 320, 200)];
                [dropWin setContentView:dropView];

                TuckMockDraggingInfo *info = [[TuckMockDraggingInfo alloc] init];
                info.mockPasteboard = pb;
                info.mockSourceMask = outsideMask;
                info.mockDestWindow = dropWin;
                info.mockLocation = NSMakePoint(160, 100);
                info.mockSource = source;

                enteredOp = [dropView draggingEntered:info];
                dropOK = (enteredOp != NSDragOperationNone) && [dropView performDragOperation:info];
                droppedPath = dropView.droppedAppPath ?: @"";
            } @finally {
                [dropWin close];
            }

            NSEventType evType = event ? event.type : (NSEventType)0;
            gProbeResult[@"begin_drag_called"] = [NSNumber numberWithBool:YES];
            gProbeResult[@"called_synchronously_in_mouse_dragged"] = [NSNumber numberWithBool:(BOOL)(gProbeInMouseDragged && evType == NSEventTypeLeftMouseDragged)];
            gProbeResult[@"event_type"] = @((int)evType);
            gProbeResult[@"session_created"] = [NSNumber numberWithBool:(session != nil)];
            gProbeResult[@"item_count"] = @((int)items.count);
            gProbeResult[@"source_conforms_nsdraggingsource"] = [NSNumber numberWithBool:(source != nil && [source conformsToProtocol:@protocol(NSDraggingSource)])];
            gProbeResult[@"source_mask_outside_app"] = @((unsigned long long)outsideMask);
            gProbeResult[@"has_copy"] = [NSNumber numberWithBool:((outsideMask & NSDragOperationCopy) != 0)];
            gProbeResult[@"has_link"] = [NSNumber numberWithBool:((outsideMask & NSDragOperationLink) != 0)];
            gProbeResult[@"has_generic"] = [NSNumber numberWithBool:((outsideMask & NSDragOperationGeneric) != 0)];
            gProbeResult[@"has_move"] = [NSNumber numberWithBool:((outsideMask & NSDragOperationMove) != 0)];
            gProbeResult[@"pasteboard_types"] = pbTypes;
            gProbeResult[@"file_url"] = fileURLStr;
            gProbeResult[@"filenames"] = filenames;
            gProbeResult[@"resolved_app_path"] = resolvedPath;
            gProbeResult[@"drop_target_entered_op"] = @((unsigned long long)enteredOp);
            gProbeResult[@"drop_target_accepted"] = [NSNumber numberWithBool:dropOK];
            gProbeResult[@"dropped_app_path"] = droppedPath;
        }
    } @catch (NSException *ex) {
        (void)ex;
    }

    return session;
}

// Dispatches real synthetic NSEvent LeftMouseDown + LeftMouseDragged directly to the live
// NSWindow containing testID (without touching the physical cursor) and verifies the real
// AppKit NSDraggingSession + System-Settings-identical drop target acceptance.
char *tuck_verify_live_capsule_drag_json(const char *test_id_utf8, double drag_dx, double drag_dy) {
    if (!test_id_utf8 || test_id_utf8[0] == '\0') {
        return strdup("{\"ok\":false,\"error\":\"empty test_id\"}");
    }
    if (!isfinite(drag_dx) || !isfinite(drag_dy)) {
        return strdup("{\"ok\":false,\"error\":\"non-finite drag delta\"}");
    }
    NSString *targetID = [NSString stringWithUTF8String:test_id_utf8];
    if (!targetID || targetID.length == 0) {
        return strdup("{\"ok\":false,\"error\":\"invalid utf8 test_id\"}");
    }
    __block char *outCStr = NULL;

    void (^runBlock)(void) = ^{
        @autoreleasepool {
            @try {
                if (NSApp == nil) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"NSApp not initialized\"}");
                    return;
                }
                tuck_drag_install_app_source_support();

                NSWindow *targetWin = nil;
                NSView *capsuleView = nil;
                for (NSWindow *win in [NSApp windows]) {
                    if (!win.contentView) continue;
                    NSView *found = tuckFindViewByAccessibilityID(win.contentView, targetID);
                    if (found) {
                        targetWin = win;
                        capsuleView = found;
                        break;
                    }
                }
                if (!targetWin || !capsuleView) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"capsule NSView not found in live NSApp windows\"}");
                    return;
                }

                NSRect bounds = capsuleView.bounds;
                NSPoint localCenter = NSMakePoint(NSMidX(bounds), NSMidY(bounds));
                NSPoint winStart = [capsuleView convertPoint:localCenter toView:nil];
                NSPoint winDrag = NSMakePoint(winStart.x + drag_dx, winStart.y - drag_dy);

                NSView *rootView = targetWin.contentView.superview ?: targetWin.contentView;
                NSPoint rootStart = [rootView convertPoint:winStart fromView:nil];
                NSView *hitView = [targetWin.contentView hitTest:rootStart];
                NSString *hitClass = hitView ? NSStringFromClass([hitView class]) : @"";
                NSString *hitID = hitView ? ([hitView accessibilityIdentifier] ?: @"") : @"";
                NSRect winRect = [capsuleView convertRect:bounds toView:nil];

                Class nsgoViewCls = NSClassFromString(@"NsgoView");
                if (!nsgoViewCls) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"NsgoView class not found\"}");
                    return;
                }

                SEL beginSel = @selector(beginDraggingSessionWithItems:event:source:);
                Method origMethod = class_getInstanceMethod(nsgoViewCls, beginSel);
                if (!origMethod) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"beginDraggingSessionWithItems:event:source: method not found\"}");
                    return;
                }

                BOOL addedOnSubclass = class_addMethod(
                    nsgoViewCls,
                    beginSel,
                    (IMP)tuckProbeBeginDrag,
                    method_getTypeEncoding(origMethod)
                );
                Method subMethod = class_getInstanceMethod(nsgoViewCls, beginSel);
                if (addedOnSubclass) {
                    gProbeOrigBeginDragIMP = (TuckOrigBeginDragIMP)method_getImplementation(origMethod);
                } else {
                    gProbeOrigBeginDragIMP = (TuckOrigBeginDragIMP)method_setImplementation(subMethod, (IMP)tuckProbeBeginDrag);
                }

                gProbeResult = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"ok": [NSNumber numberWithBool:NO],
                    @"test_id": targetID,
                    @"capsule_class": NSStringFromClass([capsuleView class]) ?: @"",
                    @"hit_class": hitClass ?: @"",
                    @"hit_id": hitID ?: @"",
                    @"win_rect": [NSString stringWithFormat:@"%.1f,%.1f %.1fx%.1f", winRect.origin.x, winRect.origin.y, winRect.size.width, winRect.size.height],
                    @"begin_drag_called": [NSNumber numberWithBool:NO],
                    @"called_synchronously_in_mouse_dragged": [NSNumber numberWithBool:NO],
                }];

                @try {
                    static NSInteger gProbeEventSeq = 9000;
                    NSInteger downNum = ++gProbeEventSeq;
                    NSInteger dragNum = ++gProbeEventSeq;
                    NSInteger upNum = ++gProbeEventSeq;

                    NSTimeInterval ts = [[NSProcessInfo processInfo] systemUptime];
                    NSEvent *downEv = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown
                                                         location:winStart
                                                    modifierFlags:0
                                                        timestamp:ts
                                                     windowNumber:targetWin.windowNumber
                                                          context:nil
                                                      eventNumber:downNum
                                                       clickCount:1
                                                         pressure:1.0f];
                    NSEvent *dragEv = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged
                                                         location:winDrag
                                                    modifierFlags:0
                                                        timestamp:ts + 0.016
                                                     windowNumber:targetWin.windowNumber
                                                          context:nil
                                                      eventNumber:dragNum
                                                       clickCount:1
                                                         pressure:1.0f];
                    NSView *dispatchTarget = hitView ?: capsuleView;
                    [dispatchTarget mouseDown:downEv];
                    gProbeInMouseDragged = YES;
                    [dispatchTarget mouseDragged:dragEv];
                    gProbeInMouseDragged = NO;

                    if (![gProbeResult[@"begin_drag_called"] boolValue]) {
                        NSEvent *upEv = [NSEvent mouseEventWithType:NSEventTypeLeftMouseUp
                                                           location:winDrag
                                                      modifierFlags:0
                                                          timestamp:ts + 0.032
                                                       windowNumber:targetWin.windowNumber
                                                            context:nil
                                                        eventNumber:upNum
                                                         clickCount:1
                                                           pressure:0.0f];
                        [dispatchTarget mouseUp:upEv];
                    } else {
                        // Let AppKit's CoreDrag session drain cleanly on the runloop before the next test runs.
                        [[NSRunLoop currentRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.35]];
                    }
                } @catch (NSException *ex) {
                    if (gProbeResult) {
                        gProbeResult[@"error"] = ex.reason ?: @"native exception during drag probe";
                    }
                } @finally {
                    gProbeInMouseDragged = NO;
                    if (subMethod && gProbeOrigBeginDragIMP) {
                        method_setImplementation(subMethod, (IMP)gProbeOrigBeginDragIMP);
                    }
                    gProbeOrigBeginDragIMP = NULL;
                }

                BOOL ok = [gProbeResult[@"begin_drag_called"] boolValue] &&
                          [gProbeResult[@"called_synchronously_in_mouse_dragged"] boolValue] &&
                          [gProbeResult[@"session_created"] boolValue] &&
                          [gProbeResult[@"has_copy"] boolValue] &&
                          [gProbeResult[@"has_link"] boolValue] &&
                          [gProbeResult[@"has_generic"] boolValue] &&
                          ![gProbeResult[@"has_move"] boolValue] &&
                          [gProbeResult[@"drop_target_accepted"] boolValue];
                gProbeResult[@"ok"] = [NSNumber numberWithBool:ok];

                NSData *jsonData = [NSJSONSerialization dataWithJSONObject:gProbeResult options:0 error:nil];
                gProbeResult = nil;
                if (!jsonData) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"json encode failed\"}");
                    return;
                }
                NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
                outCStr = tuck_strdup_nsstring(jsonStr, "{\"ok\":false}");
            } @catch (NSException *ex) {
                (void)ex;
                gProbeResult = nil;
                outCStr = strdup("{\"ok\":false,\"error\":\"native exception\"}");
            }
        }
    };

    if ([NSThread isMainThread]) {
        runBlock();
    } else if (NSApp != nil) {
        dispatch_sync(dispatch_get_main_queue(), runBlock);
    } else {
        return strdup("{\"ok\":false,\"error\":\"NSApp not running\"}");
    }
    return outCStr ? outCStr : strdup("{\"ok\":false,\"error\":\"null result\"}");
}
