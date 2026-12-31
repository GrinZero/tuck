#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ImageIO/ImageIO.h>
#import <QuartzCore/QuartzCore.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>

#include <math.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// =========================================================================
// Shared Helpers: Screen Recording Access, Clipboard, Color & Event Queues
// =========================================================================

static NSCondition *gCapturePinCond = nil;
static NSMutableArray<NSString *> *gCaptureEventQueue = nil;
static NSMutableArray<NSString *> *gPinEventQueue = nil;
static atomic_bool gCapturePinWakeFlag = false;
static atomic_uint_fast64_t gExportFileSeq = 0;
static const NSUInteger kTuckMaxCaptureEvents = 256;

static void tuckEnsureQueues(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gCapturePinCond = [[NSCondition alloc] init];
        gCaptureEventQueue = [NSMutableArray array];
        gPinEventQueue = [NSMutableArray array];
    });
}

static void tuckPushCaptureEvent(NSDictionary *payload) {
    if (!payload) return;
    @try {
        tuckEnsureQueues();
        NSData *data = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
        if (!data) return;
        NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        if (!json) return;
        [gCapturePinCond lock];
        @try {
            if (gCaptureEventQueue.count >= kTuckMaxCaptureEvents) {
                [gCaptureEventQueue removeObjectAtIndex:0];
            }
            [gCaptureEventQueue addObject:json];
            [gCapturePinCond signal];
        } @finally {
            [gCapturePinCond unlock];
        }
    } @catch (NSException *ex) {
        (void)ex;
    }
}

static void tuckPushPinEvent(NSDictionary *payload) {
    if (!payload) return;
    @try {
        tuckEnsureQueues();
        NSData *data = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
        if (!data) return;
        NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        if (!json) return;
        [gCapturePinCond lock];
        @try {
            if (gPinEventQueue.count >= kTuckMaxCaptureEvents) {
                [gPinEventQueue removeObjectAtIndex:0];
            }
            [gPinEventQueue addObject:json];
            [gCapturePinCond signal];
        } @finally {
            [gCapturePinCond unlock];
        }
    } @catch (NSException *ex) {
        (void)ex;
    }
}

void tuck_capture_wake_events(void) {
    @try {
        tuckEnsureQueues();
        [gCapturePinCond lock];
        @try {
            atomic_store(&gCapturePinWakeFlag, true);
            [gCapturePinCond broadcast];
        } @finally {
            [gCapturePinCond unlock];
        }
    } @catch (NSException *ex) {
        (void)ex;
    }
}

int32_t tuck_capture_wait_events(int32_t timeout_ms) {
    @autoreleasepool {
        @try {
            tuckEnsureQueues();
            BOOL hasEvents = NO;
            [gCapturePinCond lock];
            @try {
                if (gCaptureEventQueue.count == 0 && gPinEventQueue.count == 0 && !atomic_load(&gCapturePinWakeFlag)) {
                    if (timeout_ms < 0) {
                        [gCapturePinCond wait];
                    } else if (timeout_ms > 0) {
                        int32_t boundedMs = timeout_ms > 3600000 ? 3600000 : timeout_ms;
                        NSDate *until = [NSDate dateWithTimeIntervalSinceNow:(double)boundedMs / 1000.0];
                        [gCapturePinCond waitUntilDate:until];
                    }
                }
                hasEvents = (gCaptureEventQueue.count > 0 || gPinEventQueue.count > 0);
                atomic_store(&gCapturePinWakeFlag, false);
            } @finally {
                [gCapturePinCond unlock];
            }
            return hasEvents ? 1 : 0;
        } @catch (NSException *ex) {
            (void)ex;
            return 0;
        }
    }
}

static NSColor *tuckColorFromHex(NSString *hex, CGFloat alpha) {
    if (!isfinite(alpha)) alpha = 1.0;
    if (alpha < 0.0) alpha = 0.0;
    if (alpha > 1.0) alpha = 1.0;
    if (!hex || ![hex isKindOfClass:[NSString class]]) {
        return [NSColor colorWithSRGBRed:1.0 green:0.36 blue:0.45 alpha:alpha];
    }
    NSString *clean = [[hex stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]]
        stringByReplacingOccurrencesOfString:@"#" withString:@""];
    if (clean.length != 6) {
        return [NSColor colorWithSRGBRed:1.0 green:0.36 blue:0.45 alpha:alpha];
    }
    unsigned int val = 0;
    NSScanner *sc = [NSScanner scannerWithString:clean];
    if (![sc scanHexInt:&val]) {
        return [NSColor colorWithSRGBRed:1.0 green:0.36 blue:0.45 alpha:alpha];
    }
    CGFloat r = ((val >> 16) & 0xFF) / 255.0;
    CGFloat g = ((val >> 8) & 0xFF) / 255.0;
    CGFloat b = (val & 0xFF) / 255.0;
    return [NSColor colorWithSRGBRed:r green:g blue:b alpha:alpha];
}

static NSArray<NSString *> *tuckPaletteHexes(BOOL isDark) {
    return @[
        @"#FF5C72",
        @"#FFB84D",
        @"#38D9A9",
        @"#4CC9FF",
        @"#A78BFA",
        isDark ? @"#F8FAFC" : @"#1E293B",
    ];
}

static CGFloat tuckStrokeWidthForIndex(NSInteger idx) {
    if (idx <= 0) return 2.0;
    if (idx == 1) return 3.5;
    return 5.5;
}

static CGFloat tuckFontSizeForIndex(NSInteger idx) {
    if (idx <= 0) return 15.0;
    if (idx == 1) return 20.0;
    return 27.0;
}

static NSScreen *tuckScreenUnderMouse(void) {
    NSPoint mouse = [NSEvent mouseLocation];
    for (NSScreen *sc in [NSScreen screens]) {
        if (NSPointInRect(mouse, sc.frame)) {
            return sc;
        }
    }
    return [NSScreen mainScreen] ?: [[NSScreen screens] firstObject];
}

static CGFloat tuckPrimaryScreenHeight(void) {
    NSScreen *primary = [[NSScreen screens] firstObject];
    return primary ? primary.frame.size.height : 1080.0;
}

static CGRect tuckScreenToCGRect(NSScreen *screen) {
    CGFloat primaryH = tuckPrimaryScreenHeight();
    NSRect sf = screen.frame;
    return CGRectMake(sf.origin.x, primaryH - (sf.origin.y + sf.size.height), sf.size.width, sf.size.height);
}

static CGImageRef tuckCaptureScreenViaSCKit(CGDirectDisplayID targetID, CGFloat scale, NSArray<NSNumber *> *excludeWinIDs) CF_RETURNS_RETAINED {
    if (@available(macOS 14.0, *)) {
        if (!CGPreflightScreenCaptureAccess()) {
            return NULL;
        }
        if (!isfinite(scale) || scale <= 0.0 || scale > 8.0) {
            scale = 2.0;
        }

        __block CGImageRef captured = NULL;
        __block BOOL timedOut = NO;
        NSLock *capLock = [[NSLock alloc] init];
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);

        [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                   onScreenWindowsOnly:YES
                                                     completionHandler:^(SCShareableContent *content, NSError *err) {
            @autoreleasepool {
                @try {
                    if (err || !content) {
                        dispatch_semaphore_signal(sem);
                        return;
                    }
                    SCDisplay *matchedDisplay = nil;
                    for (SCDisplay *d in content.displays) {
                        if (d.displayID == targetID) {
                            matchedDisplay = d;
                            break;
                        }
                    }
                    if (!matchedDisplay) {
                        matchedDisplay = content.displays.firstObject;
                    }
                    if (!matchedDisplay || matchedDisplay.width <= 0 || matchedDisplay.height <= 0) {
                        dispatch_semaphore_signal(sem);
                        return;
                    }
                    NSMutableArray<SCWindow *> *excluded = [NSMutableArray array];
                    if (excludeWinIDs.count > 0) {
                        NSSet<NSNumber *> *exSet = [NSSet setWithArray:excludeWinIDs];
                        for (SCWindow *w in content.windows) {
                            if ([exSet containsObject:@(w.windowID)]) {
                                [excluded addObject:w];
                            }
                        }
                    }
                    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:matchedDisplay excludingWindows:excluded];
                    SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
                    long long wPx = llround((double)matchedDisplay.width * (double)scale);
                    long long hPx = llround((double)matchedDisplay.height * (double)scale);
                    if (wPx < 1) wPx = 1;
                    if (hPx < 1) hPx = 1;
                    if (wPx > 16384) wPx = 16384;
                    if (hPx > 16384) hPx = 16384;
                    cfg.width = (size_t)wPx;
                    cfg.height = (size_t)hPx;
                    cfg.showsCursor = NO;
                    cfg.scalesToFit = NO;
                    [SCScreenshotManager captureImageWithFilter:filter
                                                  configuration:cfg
                                              completionHandler:^(CGImageRef image, NSError *capErr) {
                        [capLock lock];
                        if (!timedOut && !capErr && image) {
                            captured = CGImageRetain(image);
                        }
                        [capLock unlock];
                        dispatch_semaphore_signal(sem);
                    }];
                } @catch (NSException *ex) {
                    (void)ex;
                    dispatch_semaphore_signal(sem);
                }
            }
        }];

        dispatch_time_t timeout = dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1200 * NSEC_PER_MSEC));
        if (dispatch_semaphore_wait(sem, timeout) != 0) {
            [capLock lock];
            timedOut = YES;
            CGImageRef orphan = captured;
            captured = NULL;
            [capLock unlock];
            if (orphan) {
                CGImageRelease(orphan);
            }
            return NULL;
        }
        [capLock lock];
        CGImageRef result = captured;
        captured = NULL;
        [capLock unlock];
        return result;
    }
    return NULL;
}

static CGImageRef tuckCaptureScreenViaCLI(CGRect cgRect) CF_RETURNS_RETAINED {
    @autoreleasepool {
        @try {
            if (!isfinite(cgRect.origin.x) || !isfinite(cgRect.origin.y) ||
                !isfinite(cgRect.size.width) || !isfinite(cgRect.size.height) ||
                cgRect.size.width < 1.0 || cgRect.size.height < 1.0) {
                return NULL;
            }
            NSString *tmpPath = [NSTemporaryDirectory() stringByAppendingPathComponent:
                [NSString stringWithFormat:@"tuck-freeze-%d-%llu.png", getpid(), (unsigned long long)arc4random()]];
            NSTask *task = [[NSTask alloc] init];
            task.executableURL = [NSURL fileURLWithPath:@"/usr/sbin/screencapture"];
            task.arguments = @[
                @"-x",
                @"-R",
                [NSString stringWithFormat:@"%d,%d,%d,%d",
                    (int)llround(cgRect.origin.x),
                    (int)llround(cgRect.origin.y),
                    (int)llround(cgRect.size.width),
                    (int)llround(cgRect.size.height)],
                @"-t", @"png",
                tmpPath,
            ];
            NSError *launchErr = nil;
            if (![task launchAndReturnError:&launchErr]) {
                return NULL;
            }
            [task waitUntilExit];
            if (task.terminationStatus != 0) {
                [[NSFileManager defaultManager] removeItemAtPath:tmpPath error:nil];
                return NULL;
            }
            NSData *pngData = [NSData dataWithContentsOfFile:tmpPath];
            [[NSFileManager defaultManager] removeItemAtPath:tmpPath error:nil];
            if (!pngData || pngData.length == 0) {
                return NULL;
            }
            CGDataProviderRef provider = CGDataProviderCreateWithCFData((__bridge CFDataRef)pngData);
            if (!provider) return NULL;
            CGImageRef img = CGImageCreateWithPNGDataProvider(provider, NULL, true, kCGRenderingIntentDefault);
            CGDataProviderRelease(provider);
            return img;
        } @catch (NSException *ex) {
            (void)ex;
            return NULL;
        }
    }
}

static NSData *tuckEncodeCGImagePNG(CGImageRef cgImage) {
    if (!cgImage) return nil;
    NSMutableData *outData = [NSMutableData data];
    CGImageDestinationRef dest = CGImageDestinationCreateWithData(
        (__bridge CFMutableDataRef)outData, CFSTR("public.png"), 1, NULL
    );
    if (dest) {
        CGImageDestinationAddImage(dest, cgImage, NULL);
        BOOL ok = CGImageDestinationFinalize(dest);
        CFRelease(dest);
        if (ok && outData.length > 0) {
            return outData;
        }
    }
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cgImage];
    if (!rep) return nil;
    return [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
}

static NSString *tuckWriteTempPNG(NSData *pngData) {
    if (!pngData || pngData.length == 0) return nil;
    uint64_t seq = atomic_fetch_add(&gExportFileSeq, 1) + 1;
    NSString *path = [NSTemporaryDirectory() stringByAppendingPathComponent:
        [NSString stringWithFormat:@"tuck-cap-export-%d-%llu.png", getpid(), (unsigned long long)seq]];
    if (![pngData writeToFile:path atomically:YES]) {
        return nil;
    }
    return path;
}

int32_t tuck_capture_request_access(void) {
    if (@available(macOS 10.15, *)) {
        return CGRequestScreenCaptureAccess() ? 1 : 0;
    }
    return 1;
}

int32_t tuck_capture_copy_text_clipboard(const char *utf8_text) {
    if (!utf8_text) return 0;
    @autoreleasepool {
        @try {
            NSString *str = [NSString stringWithUTF8String:utf8_text];
            if (!str) return 0;
            NSPasteboard *pb = [NSPasteboard generalPasteboard];
            if (!pb) return 0;
            [pb clearContents];
            return [pb setString:str forType:NSPasteboardTypeString] ? 1 : 0;
        } @catch (NSException *ex) {
            (void)ex;
            return 0;
        }
    }
}

uint8_t *tuck_capture_read_png_clipboard(uint64_t *out_len) {
    if (!out_len) return NULL;
    *out_len = 0;
    @autoreleasepool {
        @try {
            NSPasteboard *pb = [NSPasteboard generalPasteboard];
            if (!pb) return NULL;
            NSData *data = [pb dataForType:NSPasteboardTypePNG];
            if (!data || data.length == 0) {
                NSData *tiff = [pb dataForType:NSPasteboardTypeTIFF];
                if (tiff && tiff.length > 0 && tiff.length <= (256ULL * 1024ULL * 1024ULL)) {
                    NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:tiff];
                    if (rep) {
                        data = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                    }
                }
            }
            if (!data || data.length == 0 || data.length > (256ULL * 1024ULL * 1024ULL)) {
                return NULL;
            }
            uint8_t *buf = (uint8_t *)malloc(data.length);
            if (!buf) return NULL;
            memcpy(buf, data.bytes, data.length);
            *out_len = (uint64_t)data.length;
            return buf;
        } @catch (NSException *ex) {
            (void)ex;
            *out_len = 0;
            return NULL;
        }
    }
}

void tuck_free_buffer(void *ptr) {
    if (ptr) {
        free(ptr);
    }
}

// =========================================================================
// Data Models for Native Capture Overlay Annotations & Window Snap
// =========================================================================

typedef NS_ENUM(NSInteger, TuckCapPhase) {
    TuckCapPhaseSelecting = 0,
    TuckCapPhaseDraggingNew = 1,
    TuckCapPhaseSelected = 2,
    TuckCapPhaseMoving = 3,
    TuckCapPhaseResizing = 4,
    TuckCapPhaseDrawing = 5,
};

typedef NS_ENUM(NSInteger, TuckCapHandle) {
    TuckCapHandleNone = 0,
    TuckCapHandleBody = 1,
    TuckCapHandleNW = 2,
    TuckCapHandleN = 3,
    TuckCapHandleNE = 4,
    TuckCapHandleE = 5,
    TuckCapHandleSE = 6,
    TuckCapHandleS = 7,
    TuckCapHandleSW = 8,
    TuckCapHandleW = 9,
};

@interface TuckSnapWinInfo : NSObject
@property (nonatomic, copy) NSString *owner;
@property (nonatomic, copy) NSString *title;
@property (nonatomic, assign) CGRect localRect;
@end
@implementation TuckSnapWinInfo
@end

@interface TuckAnnotationObj : NSObject
@property (nonatomic, copy) NSString *tool; // rect, ellipse, arrow, pen, mosaic, text, number
@property (nonatomic, copy) NSString *colorHex;
@property (nonatomic, assign) CGFloat strokeWidth;
@property (nonatomic, assign) CGPoint startPt; // screen-local flipped view coordinates
@property (nonatomic, assign) CGPoint endPt;
@property (nonatomic, strong) NSMutableArray<NSValue *> *points;
@property (nonatomic, copy) NSString *text;
@property (nonatomic, assign) NSInteger number;
@property (nonatomic, assign) CGImageRef cachedMosaicImg;
@property (nonatomic, assign) CGRect cachedMosaicRect;
@property (nonatomic, assign) CGFloat cachedMosaicStep;
@end
@implementation TuckAnnotationObj
- (void)dealloc {
    if (_cachedMosaicImg) {
        CGImageRelease(_cachedMosaicImg);
        _cachedMosaicImg = NULL;
    }
}
@end

static NSArray<TuckSnapWinInfo *> *tuckCollectSnapWindowsForCGRect(CGRect screenCG, CGWindowID selfOverlayWinID) {
    if (!isfinite(screenCG.origin.x) || !isfinite(screenCG.origin.y) ||
        !isfinite(screenCG.size.width) || !isfinite(screenCG.size.height) ||
        screenCG.size.width <= 0.0 || screenCG.size.height <= 0.0) {
        return @[];
    }
    CFArrayRef list = CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
        kCGNullWindowID
    );
    if (!list) return @[];
    NSMutableArray<TuckSnapWinInfo *> *out = [NSMutableArray array];
    @try {
        NSArray *arr = (__bridge NSArray *)list;
        for (id winObj in arr) {
            if (![winObj isKindOfClass:[NSDictionary class]]) continue;
            NSDictionary *win = (NSDictionary *)winObj;
            id widObj = win[(id)kCGWindowNumber];
            if ([widObj isKindOfClass:[NSNumber class]] && selfOverlayWinID != 0 &&
                (CGWindowID)[(NSNumber *)widObj unsignedIntValue] == selfOverlayWinID) {
                continue;
            }
            id layerObj = win[(id)kCGWindowLayer];
            if (![layerObj isKindOfClass:[NSNumber class]] || [(NSNumber *)layerObj intValue] != 0) {
                continue;
            }
            id alphaObj = win[(id)kCGWindowAlpha];
            if ([alphaObj isKindOfClass:[NSNumber class]] && [(NSNumber *)alphaObj doubleValue] <= 0.01) {
                continue;
            }
            id boundsObj = win[(id)kCGWindowBounds];
            CGRect r = CGRectZero;
            if (![boundsObj isKindOfClass:[NSDictionary class]] ||
                !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &r)) {
                continue;
            }
            if (!isfinite(r.origin.x) || !isfinite(r.origin.y) ||
                !isfinite(r.size.width) || !isfinite(r.size.height)) {
                continue;
            }
            if (r.size.width < 32 || r.size.height < 32) {
                continue;
            }
            CGRect inter = CGRectIntersection(r, screenCG);
            if (CGRectIsNull(inter) || inter.size.width < 24 || inter.size.height < 24) {
                continue;
            }
            TuckSnapWinInfo *info = [[TuckSnapWinInfo alloc] init];
            id ownerObj = win[(id)kCGWindowOwnerName];
            id titleObj = win[(id)kCGWindowName];
            info.owner = [ownerObj isKindOfClass:[NSString class]] ? (NSString *)ownerObj : @"";
            info.title = [titleObj isKindOfClass:[NSString class]] ? (NSString *)titleObj : @"";
            info.localRect = CGRectMake(
                round(inter.origin.x - screenCG.origin.x),
                round(inter.origin.y - screenCG.origin.y),
                round(inter.size.width),
                round(inter.size.height)
            );
            [out addObject:info];
        }
    } @catch (NSException *ex) {
        (void)ex;
    } @finally {
        CFRelease(list);
    }
    return out;
}

// =========================================================================
// Shared CoreGraphics Annotation Renderer (Used for BOTH Live View & Retina Export!)
// =========================================================================

static CGFloat tuckAdaptiveMosaicStep(CGFloat width, CGFloat height, CGFloat requestedStep) {
    CGFloat step = isfinite(requestedStep) ? fmax(6.0, round(requestedStep)) : 10.0;
    if (!isfinite(width) || !isfinite(height) || width <= 0.0 || height <= 0.0) {
        return step;
    }
    const double kMaxBlocks = 65536.0;
    const double kMaxDim = 2048.0;
    double cols = ceil((double)width / (double)step);
    double rows = ceil((double)height / (double)step);
    if (cols * rows > kMaxBlocks || cols > kMaxDim || rows > kMaxDim) {
        double area = (double)width * (double)height;
        double est = ceil(sqrt(area / 60000.0));
        double estW = ceil((double)width / kMaxDim);
        double estH = ceil((double)height / kMaxDim);
        if (isfinite(est) && est > (double)step) {
            step = (CGFloat)est;
        }
        if (isfinite(estW) && estW > (double)step) {
            step = (CGFloat)estW;
        }
        if (isfinite(estH) && estH > (double)step) {
            step = (CGFloat)estH;
        }
        while (ceil((double)width / (double)step) * ceil((double)height / (double)step) > kMaxBlocks ||
               ceil((double)width / (double)step) > kMaxDim ||
               ceil((double)height / (double)step) > kMaxDim) {
            step = ceil(step * 1.05 + 1.0);
        }
    }
    return step;
}

static CGImageRef tuckBuildMosaicBlockImage(
    const uint8_t *rgbaPixels,
    size_t pixelW,
    size_t pixelH,
    size_t bytesPerRow,
    CGFloat backingScale,
    CGRect screenRect,
    CGFloat step,
    size_t cols,
    size_t rows
) CF_RETURNS_RETAINED {
    if (!rgbaPixels || pixelW == 0 || pixelH == 0 || bytesPerRow < pixelW * 4) return NULL;
    if (!isfinite(backingScale) || backingScale <= 0.0 || !isfinite(step) || step <= 0.0) return NULL;
    if (cols == 0 || rows == 0 || cols > 2048 || rows > 2048) return NULL;
    if (cols > SIZE_MAX / rows || (cols * rows) > SIZE_MAX / 4) return NULL;

    CGFloat x0 = screenRect.origin.x;
    CGFloat y0 = screenRect.origin.y;
    CGFloat x1 = CGRectGetMaxX(screenRect);
    CGFloat y1 = CGRectGetMaxY(screenRect);
    if (x1 <= x0 || y1 <= y0) return NULL;

    uint8_t *grid = (uint8_t *)malloc(cols * rows * 4);
    if (!grid) return NULL;

    for (size_t r = 0; r < rows; r++) {
        CGFloat by = y0 + (CGFloat)r * step;
        CGFloat bh = fmin(step, y1 - by);
        int py0 = (int)fmax(0, fmin((double)pixelH - 1, floor(by * backingScale)));
        int py1 = (int)fmax(py0 + 1, fmin((double)pixelH, ceil((by + bh) * backingScale)));
        if (py1 - py0 == 1 && pixelH >= 2) {
            if (py0 > 0) py0--;
            else py1++;
        }
        // Use exact full-pixel box averaging up to 64px blocks (eliminates 2x aliasing on 1px fine
        // patterns/text/checkerboards), and coprime odd stride 3 for giant blocks.
        int strideY = (py1 - py0 > 64) ? 3 : 1;
        uint8_t *dstRow = grid + r * cols * 4;
        for (size_t c = 0; c < cols; c++) {
            CGFloat bx = x0 + (CGFloat)c * step;
            CGFloat bw = fmin(step, x1 - bx);
            int px0 = (int)fmax(0, fmin((double)pixelW - 1, floor(bx * backingScale)));
            int px1 = (int)fmax(px0 + 1, fmin((double)pixelW, ceil((bx + bw) * backingScale)));
            if (px1 - px0 == 1 && pixelW >= 2) {
                if (px0 > 0) px0--;
                else px1++;
            }
            int strideX = (px1 - px0 > 64) ? 3 : 1;

            uint64_t sr = 0, sg = 0, sb = 0, cnt = 0;
            for (int py = py0; py < py1; py += strideY) {
                const uint8_t *srcRow = rgbaPixels + (size_t)py * bytesPerRow;
                for (int px = px0; px < px1; px += strideX) {
                    const uint8_t *p = srcRow + (size_t)px * 4;
                    sr += p[0];
                    sg += p[1];
                    sb += p[2];
                    cnt++;
                }
            }
            if (cnt == 0) {
                const uint8_t *p = rgbaPixels + (size_t)py0 * bytesPerRow + (size_t)px0 * 4;
                sr = p[0]; sg = p[1]; sb = p[2]; cnt = 1;
            }
            uint8_t *d = dstRow + c * 4;
            d[0] = (uint8_t)(sr / cnt);
            d[1] = (uint8_t)(sg / cnt);
            d[2] = (uint8_t)(sb / cnt);
            d[3] = 255;
        }
    }

    static CGColorSpaceRef sRGB = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{ sRGB = CGColorSpaceCreateWithName(kCGColorSpaceSRGB); });
    CGContextRef bctx = sRGB ? CGBitmapContextCreate(
        grid, cols, rows, 8, cols * 4, sRGB,
        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
    ) : NULL;
    CGImageRef img = bctx ? CGBitmapContextCreateImage(bctx) : NULL;
    if (bctx) CGContextRelease(bctx);
    free(grid);
    return img;
}

static size_t tuckDrawMosaicInContext(
    CGContextRef ctx,
    TuckAnnotationObj *a,
    const uint8_t *rgbaPixels,
    size_t pixelW,
    size_t pixelH,
    size_t bytesPerRow,
    CGFloat backingScale,
    CGRect localRect, // in flipped view coordinates (or offset-adjusted coordinates)
    CGPoint originShift, // 0 for live view, selRect.origin for cropped export
    CGFloat blockPt,
    CGFloat *outEffectiveStep
) {
    if (!ctx || !rgbaPixels || pixelW == 0 || pixelH == 0 || bytesPerRow < pixelW * 4) return 0;
    if (!isfinite(backingScale) || backingScale <= 0.0) return 0;
    if (!isfinite(localRect.origin.x) || !isfinite(localRect.origin.y) ||
        !isfinite(localRect.size.width) || !isfinite(localRect.size.height)) return 0;
    CGFloat x0 = floor(localRect.origin.x);
    CGFloat y0 = floor(localRect.origin.y);
    CGFloat x1 = ceil(CGRectGetMaxX(localRect));
    CGFloat y1 = ceil(CGRectGetMaxY(localRect));
    if (x1 <= x0 || y1 <= y0) return 0;

    // Adaptively scale block size for 6K/huge selections so 100% of the rect is always redacted
    // without ever returning early and leaving unredacted source pixels exposed.
    CGFloat step = tuckAdaptiveMosaicStep(x1 - x0, y1 - y0, blockPt);
    if (outEffectiveStep) {
        *outEffectiveStep = step;
    }
    size_t cols = (size_t)fmax(1.0, ceil((double)(x1 - x0) / (double)step));
    size_t rows = (size_t)fmax(1.0, ceil((double)(y1 - y0) / (double)step));
    CGRect screenRect = CGRectMake(x0 + originShift.x, y0 + originShift.y, x1 - x0, y1 - y0);

    CGImageRef mosaicImg = a ? a.cachedMosaicImg : NULL;
    if (!mosaicImg || !CGRectEqualToRect(a.cachedMosaicRect, screenRect) || fabs(a.cachedMosaicStep - step) > 0.1) {
        mosaicImg = tuckBuildMosaicBlockImage(rgbaPixels, pixelW, pixelH, bytesPerRow, backingScale, screenRect, step, cols, rows);
        if (a && mosaicImg) {
            if (a.cachedMosaicImg) CGImageRelease(a.cachedMosaicImg);
            a.cachedMosaicImg = CGImageRetain(mosaicImg);
            a.cachedMosaicRect = screenRect;
            a.cachedMosaicStep = step;
        }
    } else if (mosaicImg) {
        CGImageRetain(mosaicImg);
    }
    if (!mosaicImg) return 0;

    // Draw the compact block grid in one nearest-neighbor GPU blit (100x faster than N*M FillRects)
    // aligned to exact step-sized tiles clipped to drawRect so every pixel is 100% redacted.
    CGRect drawRect = CGRectMake(x0, y0, x1 - x0, y1 - y0);
    CGFloat gridW = (CGFloat)cols * step;
    CGFloat gridH = (CGFloat)rows * step;
    CGContextSaveGState(ctx);
    CGContextClipToRect(ctx, drawRect);
    CGContextTranslateCTM(ctx, drawRect.origin.x, drawRect.origin.y + drawRect.size.height);
    CGContextScaleCTM(ctx, 1.0, -1.0);
    CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
    CGContextDrawImage(ctx, CGRectMake(0, drawRect.size.height - gridH, gridW, gridH), mosaicImg);
    CGContextRestoreGState(ctx);
    CGImageRelease(mosaicImg);
    return cols * rows;
}

// Pure off-screen verification helper used by regression tests to prove 6K / large-selection
// mosaic redaction covers 100% of pixels (top, middle, and bottom-right) with zero unredacted leaks.
char *tuck_capture_verify_mosaic_coverage_json(int32_t logical_w, int32_t logical_h, double block_pt) {
    @autoreleasepool {
        uint8_t *srcPixels = NULL;
        uint8_t *dstPixels = NULL;
        CGColorSpaceRef cs = NULL;
        CGContextRef ctx = NULL;
        @try {
            if (logical_w < 16 || logical_h < 16 || logical_w > 8192 || logical_h > 8192) {
                return strdup("{\"ok\":false,\"error\":\"invalid dimensions\"}");
            }
            size_t w = (size_t)logical_w;
            size_t h = (size_t)logical_h;
            size_t bpr = w * 4;
            srcPixels = (uint8_t *)malloc(h * bpr);
            dstPixels = (uint8_t *)malloc(h * bpr);
            if (!srcPixels || !dstPixels) {
                return strdup("{\"ok\":false,\"error\":\"alloc failed\"}");
            }
            // High-contrast 1px black/white checkerboard in srcPixels (0 or 255 grayscale);
            // initialize dstPixels to vivid magenta sentinel (255,0,255) so ANY untouched pixel
            // AND any un-averaged 0/255 aliased pixel is immediately flagged as unredacted.
            for (size_t y = 0; y < h; y++) {
                uint8_t *srow = srcPixels + y * bpr;
                uint8_t *drow = dstPixels + y * bpr;
                for (size_t x = 0; x < w; x++) {
                    uint8_t v = ((x + y) & 1) ? 255 : 0;
                    srow[x * 4 + 0] = v; srow[x * 4 + 1] = v; srow[x * 4 + 2] = v; srow[x * 4 + 3] = 255;
                    drow[x * 4 + 0] = 255; drow[x * 4 + 1] = 0; drow[x * 4 + 2] = 255; drow[x * 4 + 3] = 255;
                }
            }
            cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
            ctx = CGBitmapContextCreate(dstPixels, w, h, 8, bpr, cs,
                                        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
            if (!ctx) {
                return strdup("{\"ok\":false,\"error\":\"CGBitmapContextCreate failed\"}");
            }
            CGContextTranslateCTM(ctx, 0, (CGFloat)h);
            CGContextScaleCTM(ctx, 1.0, -1.0);

            CGFloat effStep = 0;
            size_t blocks = tuckDrawMosaicInContext(
                ctx, nil, srcPixels, w, h, bpr, 1.0,
                CGRectMake(0, 0, (CGFloat)w, (CGFloat)h),
                CGPointZero, (CGFloat)block_pt, &effStep
            );

            size_t unredacted = 0;
            for (size_t y = 0; y < h; y++) {
                const uint8_t *drow = dstPixels + y * bpr;
                for (size_t x = 0; x < w; x++) {
                    uint8_t r = drow[x * 4 + 0];
                    uint8_t g = drow[x * 4 + 1];
                    uint8_t b = drow[x * 4 + 2];
                    BOOL sentinelLeft = (r == 255 && g == 0 && b == 255);
                    if (sentinelLeft || r == 0 || r == 255) {
                        unredacted++;
                    }
                }
            }
            const uint8_t *brPx = dstPixels + (h - 1) * bpr + (w - 1) * 4;
            BOOL bottomRightRedacted = !(brPx[0] == 255 && brPx[1] == 0 && brPx[2] == 255) &&
                                       (brPx[0] > 32 && brPx[0] < 224);
            BOOL ok = (unredacted == 0 && bottomRightRedacted && blocks > 0 && blocks <= 65536);
            NSDictionary *resp = @{
                @"ok": [NSNumber numberWithBool:ok],
                @"width": @(logical_w),
                @"height": @(logical_h),
                @"effective_step": @(effStep),
                @"blocks_drawn": @((unsigned long long)blocks),
                @"unredacted_pixels": @((unsigned long long)unredacted),
                @"bottom_right_redacted": [NSNumber numberWithBool:bottomRightRedacted],
            };
            NSData *json = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil];
            if (!json) return strdup("{\"ok\":false,\"error\":\"json encode failed\"}");
            NSString *str = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
            const char *cstr = str ? str.UTF8String : NULL;
            return strdup(cstr ?: "{\"ok\":false}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{\"ok\":false,\"error\":\"exception\"}");
        } @finally {
            if (ctx) CGContextRelease(ctx);
            if (cs) CGColorSpaceRelease(cs);
            if (dstPixels) free(dstPixels);
            if (srcPixels) free(srcPixels);
        }
    }
}

static void tuckDrawSingleAnnotation(
    CGContextRef ctx,
    TuckAnnotationObj *a,
    CGPoint originShift, // subtracted from annotation coordinates (0,0 in live view; selOrigin in cropped export)
    const uint8_t *rgbaPixels,
    size_t pixelW,
    size_t pixelH,
    size_t bytesPerRow,
    CGFloat backingScale
) {
    if (!ctx || !a) return;
    if (!isfinite(a.startPt.x) || !isfinite(a.startPt.y) || !isfinite(a.endPt.x) || !isfinite(a.endPt.y)) return;
    NSColor *col = tuckColorFromHex(a.colorHex, 1.0);
    CGFloat sw = (isfinite(a.strokeWidth) && a.strokeWidth > 0) ? a.strokeWidth : 3.5;
    CGPoint p0 = CGPointMake(a.startPt.x - originShift.x, a.startPt.y - originShift.y);
    CGPoint p1 = CGPointMake(a.endPt.x - originShift.x, a.endPt.y - originShift.y);

    CGContextSaveGState(ctx);
    CGContextSetStrokeColorWithColor(ctx, col.CGColor);
    CGContextSetFillColorWithColor(ctx, col.CGColor);
    CGContextSetLineWidth(ctx, sw);
    CGContextSetLineCap(ctx, kCGLineCapRound);
    CGContextSetLineJoin(ctx, kCGLineJoinRound);

    if ([a.tool isEqualToString:@"mosaic"]) {
        CGRect mr = CGRectMake(fmin(p0.x, p1.x), fmin(p0.y, p1.y), fabs(p1.x - p0.x), fabs(p1.y - p0.y));
        tuckDrawMosaicInContext(ctx, a, rgbaPixels, pixelW, pixelH, bytesPerRow, backingScale, mr, originShift, fmax(8.0, sw * 2.8), NULL);
    } else if ([a.tool isEqualToString:@"rect"]) {
        CGRect rr = CGRectMake(fmin(p0.x, p1.x), fmin(p0.y, p1.y), fabs(p1.x - p0.x), fabs(p1.y - p0.y));
        if (rr.size.width >= 1 && rr.size.height >= 1) {
            CGPathRef path = CGPathCreateWithRoundedRect(rr, fmin(4.0, fmin(rr.size.width, rr.size.height) * 0.25), fmin(4.0, fmin(rr.size.width, rr.size.height) * 0.25), NULL);
            CGContextAddPath(ctx, path);
            CGContextStrokePath(ctx);
            CGPathRelease(path);
        }
    } else if ([a.tool isEqualToString:@"ellipse"]) {
        CGRect er = CGRectMake(fmin(p0.x, p1.x), fmin(p0.y, p1.y), fabs(p1.x - p0.x), fabs(p1.y - p0.y));
        if (er.size.width >= 1 && er.size.height >= 1) {
            CGContextStrokeEllipseInRect(ctx, er);
        }
    } else if ([a.tool isEqualToString:@"arrow"]) {
        CGFloat dx = p1.x - p0.x;
        CGFloat dy = p1.y - p0.y;
        CGFloat len = hypot(dx, dy);
        if (len >= 2.0) {
            CGFloat ang = atan2(dy, dx);
            CGFloat headLen = fmax(14.0, sw * 4.4);
            if (headLen > len * 0.65) headLen = len * 0.65;
            CGFloat headHalfW = headLen * 0.42;
            CGPoint shaftEnd = CGPointMake(p1.x - cos(ang) * headLen * 0.72, p1.y - sin(ang) * headLen * 0.72);
            // Tapered crisp Snipaste-style shaft + filled triangle head
            CGContextMoveToPoint(ctx, p0.x, p0.y);
            CGContextAddLineToPoint(ctx, shaftEnd.x, shaftEnd.y);
            CGContextStrokePath(ctx);

            CGPoint baseCenter = CGPointMake(p1.x - cos(ang) * headLen, p1.y - sin(ang) * headLen);
            CGFloat perpX = -sin(ang) * headHalfW;
            CGFloat perpY = cos(ang) * headHalfW;
            CGContextMoveToPoint(ctx, p1.x, p1.y);
            CGContextAddLineToPoint(ctx, baseCenter.x + perpX, baseCenter.y + perpY);
            CGContextAddLineToPoint(ctx, shaftEnd.x, shaftEnd.y);
            CGContextAddLineToPoint(ctx, baseCenter.x - perpX, baseCenter.y - perpY);
            CGContextClosePath(ctx);
            CGContextFillPath(ctx);
        }
    } else if ([a.tool isEqualToString:@"pen"]) {
        if (a.points.count >= 2) {
            CGPoint first = a.points[0].pointValue;
            CGContextMoveToPoint(ctx, first.x - originShift.x, first.y - originShift.y);
            for (NSUInteger i = 1; i < a.points.count; i++) {
                CGPoint pt = a.points[i].pointValue;
                CGContextAddLineToPoint(ctx, pt.x - originShift.x, pt.y - originShift.y);
            }
            CGContextStrokePath(ctx);
        } else {
            CGContextMoveToPoint(ctx, p0.x, p0.y);
            CGContextAddLineToPoint(ctx, p1.x, p1.y);
            CGContextStrokePath(ctx);
        }
    } else if ([a.tool isEqualToString:@"number"]) {
        CGFloat r = 13.5;
        CGRect outer = CGRectMake(p0.x - r, p0.y - r, r * 2, r * 2);
        CGRect inner = CGRectInset(outer, 2.0, 2.0);
        CGContextSetShadowWithColor(ctx, CGSizeMake(0, 1.5), 4.0, [NSColor colorWithWhite:0 alpha:0.35].CGColor);
        CGContextSetFillColorWithColor(ctx, [NSColor whiteColor].CGColor);
        CGContextFillEllipseInRect(ctx, outer);
        CGContextSetShadowWithColor(ctx, CGSizeZero, 0, NULL);
        CGContextSetFillColorWithColor(ctx, col.CGColor);
        CGContextFillEllipseInRect(ctx, inner);

        // Determine contrast ink color for numeral
        NSColor *srgb = [col colorUsingColorSpace:[NSColorSpace sRGBColorSpace]];
        CGFloat luma = srgb ? (0.299 * srgb.redComponent + 0.587 * srgb.greenComponent + 0.114 * srgb.blueComponent) : 0.4;
        NSColor *ink = (luma > 0.78) ? tuckColorFromHex(@"#1E293B", 1.0) : [NSColor whiteColor];

        NSString *numStr = [NSString stringWithFormat:@"%ld", (long)MAX(1, a.number)];
        CGFloat fontSize = numStr.length >= 2 ? 11.5 : 13.5;
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:fontSize weight:NSFontWeightBold],
            NSForegroundColorAttributeName: ink,
        };
        NSSize sz = [numStr sizeWithAttributes:attrs];
        NSGraphicsContext *saved = [NSGraphicsContext currentContext];
        NSGraphicsContext *ngc = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
        if (ngc) {
            [NSGraphicsContext setCurrentContext:ngc];
            [numStr drawAtPoint:NSMakePoint(p0.x - sz.width * 0.5, p0.y - sz.height * 0.5 - 0.5) withAttributes:attrs];
            [NSGraphicsContext setCurrentContext:saved];
        }
    } else if ([a.tool isEqualToString:@"text"]) {
        NSString *txt = [a.text stringByTrimmingCharactersInSet:[NSCharacterSet newlineCharacterSet]];
        if (txt.length > 0) {
            CGFloat fontSize = 18.0;
            if (sw <= 2.2) fontSize = 15.0;
            else if (sw >= 5.0) fontSize = 27.0;
            else fontSize = 20.0;

            NSShadow *shadow = [[NSShadow alloc] init];
            shadow.shadowOffset = NSMakeSize(0, -1);
            shadow.shadowBlurRadius = 3.0;
            NSColor *srgb = [col colorUsingColorSpace:[NSColorSpace sRGBColorSpace]];
            CGFloat luma = srgb ? (0.299 * srgb.redComponent + 0.587 * srgb.greenComponent + 0.114 * srgb.blueComponent) : 0.4;
            shadow.shadowColor = (luma < 0.30)
                ? [NSColor colorWithWhite:1.0 alpha:0.65]
                : [NSColor colorWithWhite:0.0 alpha:0.65];

            NSDictionary *attrs = @{
                NSFontAttributeName: [NSFont systemFontOfSize:fontSize weight:NSFontWeightSemibold],
                NSForegroundColorAttributeName: col,
                NSShadowAttributeName: shadow,
            };
            NSGraphicsContext *saved = [NSGraphicsContext currentContext];
            NSGraphicsContext *ngc = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
            if (ngc) {
                [NSGraphicsContext setCurrentContext:ngc];
                [txt drawAtPoint:NSMakePoint(p0.x, p0.y) withAttributes:attrs];
                [NSGraphicsContext setCurrentContext:saved];
            }
        }
    }

    CGContextRestoreGState(ctx);
}

// =========================================================================
// Dual-Tier Floating Annotation HUD View (Tier 1 tools/actions + Tier 2 stroke/colors)
// =========================================================================

@class TuckCaptureOverlayView;

@interface TuckHUDButton : NSView
@property (nonatomic, copy) NSString *actionTag;
@property (nonatomic, copy) NSString *titleText;
@property (nonatomic, copy) NSString *glyphKind; // rect, ellipse, arrow, pen, mosaic, text, number, undo, redo, pin, save, cancel, copy, stroke, swatch
@property (nonatomic, assign) NSInteger paramIndex;
@property (nonatomic, copy) NSString *swatchHex;
@property (nonatomic, assign) BOOL active;
@property (nonatomic, assign) BOOL hovered;
@property (nonatomic, assign) BOOL isDark;
@property (nonatomic, assign) BOOL disabled;
@property (nonatomic, copy) void (^onClick)(void);
@end

@implementation TuckHUDButton {
    NSTrackingArea *_track;
}

- (BOOL)isFlipped { return YES; }

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_track) {
        [self removeTrackingArea:_track];
    }
    _track = [[NSTrackingArea alloc] initWithRect:self.bounds
                                          options:(NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect)
                                            owner:self
                                         userInfo:nil];
    [self addTrackingArea:_track];
}

- (void)mouseEntered:(NSEvent *)event {
    (void)event;
    self.hovered = YES;
    [self setNeedsDisplay:YES];
}

- (void)mouseExited:(NSEvent *)event {
    (void)event;
    self.hovered = NO;
    [self setNeedsDisplay:YES];
}

- (void)mouseDown:(NSEvent *)event {
    (void)event;
    if (!self.disabled && self.onClick) {
        self.onClick();
    }
}

- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    CGContextRef ctx = [[NSGraphicsContext currentContext] CGContext];
    if (!ctx) return;
    CGRect b = self.bounds;
    NSColor *cyan = tuckColorFromHex(@"#4CC9FF", 1.0);
    NSColor *lavender = tuckColorFromHex(@"#A78BFA", 1.0);
    NSColor *midColor = self.isDark ? tuckColorFromHex(@"#CBD5E1", self.disabled ? 0.32 : 0.92)
                                    : tuckColorFromHex(@"#334155", self.disabled ? 0.30 : 0.92);
    NSColor *hoverFill = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.10]
                                     : [NSColor colorWithWhite:0.0 alpha:0.07];

    // Special pill styles for Pin & Copy
    if ([self.glyphKind isEqualToString:@"copy"]) {
        NSColor *bg = self.hovered ? tuckColorFromHex(@"#67D5FF", 1.0) : cyan;
        NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:b xRadius:8 yRadius:8];
        [bg setFill];
        [pill fill];
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightBold],
            NSForegroundColorAttributeName: tuckColorFromHex(@"#09111F", 1.0),
        };
        NSString *lbl = @"✓ 复制";
        NSSize sz = [lbl sizeWithAttributes:attrs];
        [lbl drawAtPoint:NSMakePoint((b.size.width - sz.width) * 0.5, (b.size.height - sz.height) * 0.5 - 0.5) withAttributes:attrs];
        return;
    }

    if ([self.glyphKind isEqualToString:@"pin"]) {
        NSColor *bg = [lavender colorWithAlphaComponent:self.hovered ? 0.28 : 0.17];
        NSColor *bd = [lavender colorWithAlphaComponent:0.55];
        NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(b, 0.5, 0.5) xRadius:8 yRadius:8];
        [bg setFill];
        [pill fill];
        [bd setStroke];
        pill.lineWidth = 1.0;
        [pill stroke];
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: self.isDark ? tuckColorFromHex(@"#C4B5FD", 1.0) : tuckColorFromHex(@"#6D28D9", 1.0),
        };
        NSString *lbl = @"贴图";
        NSSize sz = [lbl sizeWithAttributes:attrs];
        [lbl drawAtPoint:NSMakePoint((b.size.width - sz.width) * 0.5, (b.size.height - sz.height) * 0.5 - 0.5) withAttributes:attrs];
        return;
    }

    if ([self.glyphKind isEqualToString:@"save"]) {
        if (self.hovered) {
            NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:b xRadius:8 yRadius:8];
            [hoverFill setFill];
            [pill fill];
        }
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightMedium],
            NSForegroundColorAttributeName: midColor,
        };
        NSString *lbl = @"保存";
        NSSize sz = [lbl sizeWithAttributes:attrs];
        [lbl drawAtPoint:NSMakePoint((b.size.width - sz.width) * 0.5, (b.size.height - sz.height) * 0.5 - 0.5) withAttributes:attrs];
        return;
    }

    if ([self.glyphKind isEqualToString:@"swatch"]) {
        CGFloat cx = b.size.width * 0.5;
        CGFloat cy = b.size.height * 0.5;
        CGFloat r = 8.0;
        if (self.active) {
            NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - r - 2.5, cy - r - 2.5, (r + 2.5) * 2, (r + 2.5) * 2)];
            [(self.isDark ? [NSColor whiteColor] : tuckColorFromHex(@"#0F172A", 1.0)) setStroke];
            ring.lineWidth = 1.8;
            [ring stroke];
        }
        NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - r, cy - r, r * 2, r * 2)];
        [tuckColorFromHex(self.swatchHex, 1.0) setFill];
        [dot fill];
        [(self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.25] : [NSColor colorWithWhite:0.0 alpha:0.18]) setStroke];
        dot.lineWidth = 1.0;
        [dot stroke];
        return;
    }

    if ([self.glyphKind isEqualToString:@"stroke"]) {
        if (self.active || self.hovered) {
            NSBezierPath *bg = [NSBezierPath bezierPathWithOvalInRect:NSInsetRect(b, 1, 1)];
            [(self.active ? [cyan colorWithAlphaComponent:0.20] : hoverFill) setFill];
            [bg fill];
        }
        CGFloat d = (self.paramIndex == 0) ? 5.0 : ((self.paramIndex == 1) ? 8.0 : 11.5);
        NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect((b.size.width - d) * 0.5, (b.size.height - d) * 0.5, d, d)];
        [(self.active ? cyan : midColor) setFill];
        [dot fill];
        return;
    }

    // Standard icon button background
    if (self.active) {
        NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(b, 0.5, 0.5) xRadius:8 yRadius:8];
        [[cyan colorWithAlphaComponent:0.18] setFill];
        [pill fill];
        [[cyan colorWithAlphaComponent:0.55] setStroke];
        pill.lineWidth = 1.0;
        [pill stroke];
    } else if (self.hovered && !self.disabled) {
        NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:b xRadius:8 yRadius:8];
        [hoverFill setFill];
        [pill fill];
    }

    NSColor *fg = self.active ? cyan : midColor;
    CGContextSaveGState(ctx);
    CGContextSetStrokeColorWithColor(ctx, fg.CGColor);
    CGContextSetFillColorWithColor(ctx, fg.CGColor);
    CGContextSetLineWidth(ctx, 1.7);
    CGContextSetLineCap(ctx, kCGLineCapRound);
    CGContextSetLineJoin(ctx, kCGLineJoinRound);

    CGFloat cx = b.size.width * 0.5;
    CGFloat cy = b.size.height * 0.5;

    if ([self.glyphKind isEqualToString:@"rect"]) {
        CGPathRef p = CGPathCreateWithRoundedRect(CGRectMake(cx - 6.5, cy - 5.5, 13, 11), 2, 2, NULL);
        CGContextAddPath(ctx, p);
        CGContextStrokePath(ctx);
        CGPathRelease(p);
    } else if ([self.glyphKind isEqualToString:@"ellipse"]) {
        CGContextStrokeEllipseInRect(ctx, CGRectMake(cx - 6.5, cy - 5.5, 13, 11));
    } else if ([self.glyphKind isEqualToString:@"arrow"]) {
        CGContextMoveToPoint(ctx, cx - 5.5, cy + 5.5);
        CGContextAddLineToPoint(ctx, cx + 5.5, cy - 5.5);
        CGContextMoveToPoint(ctx, cx + 0.5, cy - 5.5);
        CGContextAddLineToPoint(ctx, cx + 5.5, cy - 5.5);
        CGContextAddLineToPoint(ctx, cx + 5.5, cy - 0.5);
        CGContextStrokePath(ctx);
    } else if ([self.glyphKind isEqualToString:@"pen"]) {
        CGContextMoveToPoint(ctx, cx - 5.5, cy + 5.5);
        CGContextAddCurveToPoint(ctx, cx - 2.0, cy - 5.0, cx + 2.0, cy + 5.0, cx + 5.5, cy - 5.5);
        CGContextStrokePath(ctx);
    } else if ([self.glyphKind isEqualToString:@"mosaic"]) {
        CGFloat s = 4.2;
        CGFloat x0 = cx - s * 1.5;
        CGFloat y0 = cy - s * 1.5;
        for (int r = 0; r < 3; r++) {
            for (int c = 0; c < 3; c++) {
                if ((r + c) % 2 == 0) {
                    CGContextFillRect(ctx, CGRectMake(x0 + c * s, y0 + r * s, s - 0.6, s - 0.6));
                } else {
                    CGContextSetAlpha(ctx, 0.35);
                    CGContextFillRect(ctx, CGRectMake(x0 + c * s, y0 + r * s, s - 0.6, s - 0.6));
                    CGContextSetAlpha(ctx, 1.0);
                }
            }
        }
    } else if ([self.glyphKind isEqualToString:@"text"]) {
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:14 weight:NSFontWeightBold],
            NSForegroundColorAttributeName: fg,
        };
        NSSize sz = [@"T" sizeWithAttributes:attrs];
        [@"T" drawAtPoint:NSMakePoint(cx - sz.width * 0.5, cy - sz.height * 0.5 - 0.5) withAttributes:attrs];
    } else if ([self.glyphKind isEqualToString:@"number"]) {
        CGContextStrokeEllipseInRect(ctx, CGRectMake(cx - 7, cy - 7, 14, 14));
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:10 weight:NSFontWeightBold],
            NSForegroundColorAttributeName: fg,
        };
        NSSize sz = [@"1" sizeWithAttributes:attrs];
        [@"1" drawAtPoint:NSMakePoint(cx - sz.width * 0.5, cy - sz.height * 0.5 - 0.5) withAttributes:attrs];
    } else if ([self.glyphKind isEqualToString:@"undo"]) {
        CGContextMoveToPoint(ctx, cx - 5.5, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx - 1.5, cy - 5.0);
        CGContextMoveToPoint(ctx, cx - 5.5, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx - 1.5, cy + 2.0);
        CGContextMoveToPoint(ctx, cx - 5.0, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx + 2.5, cy - 1.5);
        CGContextAddArc(ctx, cx + 2.5, cy + 2.0, 3.5, -M_PI_2, M_PI_2, 0);
        CGContextAddLineToPoint(ctx, cx - 1.5, cy + 5.5);
        CGContextStrokePath(ctx);
    } else if ([self.glyphKind isEqualToString:@"redo"]) {
        CGContextMoveToPoint(ctx, cx + 5.5, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx + 1.5, cy - 5.0);
        CGContextMoveToPoint(ctx, cx + 5.5, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx + 1.5, cy + 2.0);
        CGContextMoveToPoint(ctx, cx + 5.0, cy - 1.5);
        CGContextAddLineToPoint(ctx, cx - 2.5, cy - 1.5);
        CGContextAddArc(ctx, cx - 2.5, cy + 2.0, 3.5, -M_PI_2, M_PI_2, 1);
        CGContextAddLineToPoint(ctx, cx + 1.5, cy + 5.5);
        CGContextStrokePath(ctx);
    } else if ([self.glyphKind isEqualToString:@"cancel"]) {
        CGContextMoveToPoint(ctx, cx - 4.5, cy - 4.5);
        CGContextAddLineToPoint(ctx, cx + 4.5, cy + 4.5);
        CGContextMoveToPoint(ctx, cx + 4.5, cy - 4.5);
        CGContextAddLineToPoint(ctx, cx - 4.5, cy + 4.5);
        CGContextStrokePath(ctx);
    }

    CGContextRestoreGState(ctx);
}
@end

@interface TuckCaptureHUDView : NSView
@property (nonatomic, assign) BOOL isDark;
@property (nonatomic, copy) NSString *activeTool; // "" means move/adjust mode
@property (nonatomic, assign) NSInteger strokeIndex;
@property (nonatomic, copy) NSString *colorHex;
@property (nonatomic, assign) BOOL canUndo;
@property (nonatomic, assign) BOOL canRedo;
@property (nonatomic, copy) void (^onSelectTool)(NSString *tool);
@property (nonatomic, copy) void (^onSelectStroke)(NSInteger idx);
@property (nonatomic, copy) void (^onSelectColor)(NSString *hex);
@property (nonatomic, copy) void (^onAction)(NSString *action);
- (void)syncUI;
@end

@implementation TuckCaptureHUDView {
    NSView *_tier1;
    NSView *_tier2;
    NSMutableArray<TuckHUDButton *> *_toolBtns;
    NSMutableArray<TuckHUDButton *> *_strokeBtns;
    NSMutableArray<TuckHUDButton *> *_swatchBtns;
    TuckHUDButton *_undoBtn;
    TuckHUDButton *_redoBtn;
    TuckHUDButton *_pinBtn;
    TuckHUDButton *_saveBtn;
    TuckHUDButton *_cancelBtn;
    TuckHUDButton *_copyBtn;
}

- (BOOL)isFlipped { return YES; }

- (instancetype)initWithIsDark:(BOOL)isDark {
    self = [super initWithFrame:NSMakeRect(0, 0, 562, 86)];
    if (!self) return nil;
    _isDark = isDark;
    _toolBtns = [NSMutableArray array];
    _strokeBtns = [NSMutableArray array];
    _swatchBtns = [NSMutableArray array];
    [self buildBars];
    return self;
}

- (void)buildBars {
    // Tier 1: Main HUD bar (562 x 44)
    _tier1 = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 562, 44)];
    _tier1.wantsLayer = YES;
    _tier1.layer.cornerRadius = 12;
    _tier1.layer.borderWidth = 1.0;
    [self addSubview:_tier1];

    CGFloat x = 8;
    NSArray<NSArray<NSString *> *> *tools = @[
        @[@"rect", @"矩形 (1)"],
        @[@"ellipse", @"椭圆 (2)"],
        @[@"arrow", @"箭头 (3)"],
        @[@"pen", @"画笔 (4)"],
        @[@"mosaic", @"马赛克 (5)"],
        @[@"text", @"文字 (6)"],
        @[@"number", @"序号 (7)"],
    ];
    __weak typeof(self) weakSelf = self;
    for (NSArray<NSString *> *t in tools) {
        NSString *toolKey = t[0];
        TuckHUDButton *btn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 32, 32)];
        btn.glyphKind = toolKey;
        btn.actionTag = toolKey;
        btn.toolTip = t[1];
        btn.onClick = ^{
            if (weakSelf.onSelectTool) weakSelf.onSelectTool(toolKey);
        };
        [_tier1 addSubview:btn];
        [_toolBtns addObject:btn];
        x += 34;
    }

    // Divider 1
    x += 4;
    NSView *div1 = [[NSView alloc] initWithFrame:NSMakeRect(x, 12, 1, 20)];
    div1.wantsLayer = YES;
    div1.identifier = @"hud-div";
    [_tier1 addSubview:div1];
    x += 7;

    // Undo / Redo
    _undoBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 30, 32)];
    _undoBtn.glyphKind = @"undo";
    _undoBtn.toolTip = @"撤销 (⌘Z)";
    _undoBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"undo"); };
    [_tier1 addSubview:_undoBtn];
    x += 32;

    _redoBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 30, 32)];
    _redoBtn.glyphKind = @"redo";
    _redoBtn.toolTip = @"重做 (⌘⇧Z)";
    _redoBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"redo"); };
    [_tier1 addSubview:_redoBtn];
    x += 34;

    // Divider 2
    NSView *div2 = [[NSView alloc] initWithFrame:NSMakeRect(x, 12, 1, 20)];
    div2.wantsLayer = YES;
    div2.identifier = @"hud-div";
    [_tier1 addSubview:div2];
    x += 8;

    // Pin button
    _pinBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 52, 32)];
    _pinBtn.glyphKind = @"pin";
    _pinBtn.toolTip = @"钉在桌面 (P / F3)";
    _pinBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"pin"); };
    [_tier1 addSubview:_pinBtn];
    x += 56;

    // Save button
    _saveBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 46, 32)];
    _saveBtn.glyphKind = @"save";
    _saveBtn.toolTip = @"保存截图 (⌘S)";
    _saveBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"save"); };
    [_tier1 addSubview:_saveBtn];
    x += 50;

    // Cancel button
    _cancelBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 30, 32)];
    _cancelBtn.glyphKind = @"cancel";
    _cancelBtn.toolTip = @"退出 (Esc / 右键)";
    _cancelBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"cancel"); };
    [_tier1 addSubview:_cancelBtn];
    x += 34;

    // Copy button (primary CTA)
    _copyBtn = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(x, 6, 66, 32)];
    _copyBtn.glyphKind = @"copy";
    _copyBtn.toolTip = @"复制到剪贴板 (Enter / 双击)";
    _copyBtn.onClick = ^{ if (weakSelf.onAction) weakSelf.onAction(@"copy"); };
    [_tier1 addSubview:_copyBtn];
    x += 74;

    _tier1.frame = NSMakeRect(0, 0, x, 44);

    // Tier 2: Stroke & 6-color bar aligned cleanly under Tier 1's 7 annotation tools (left=0, right=250 flush with div1)
    _tier2 = [[NSView alloc] initWithFrame:NSMakeRect(0, 50, 250, 34)];
    _tier2.wantsLayer = YES;
    _tier2.layer.cornerRadius = 10;
    _tier2.layer.borderWidth = 1.0;
    [self addSubview:_tier2];

    CGFloat sx = 8;
    for (NSInteger i = 0; i < 3; i++) {
        TuckHUDButton *sb = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(sx, 5, 24, 24)];
        sb.glyphKind = @"stroke";
        sb.paramIndex = i;
        sb.toolTip = (i == 0) ? @"细笔触" : ((i == 1) ? @"中笔触" : @"粗笔触");
        sb.onClick = ^{ if (weakSelf.onSelectStroke) weakSelf.onSelectStroke(i); };
        [_tier2 addSubview:sb];
        [_strokeBtns addObject:sb];
        sx += 24;
    }

    sx += 5;
    NSView *div3 = [[NSView alloc] initWithFrame:NSMakeRect(sx, 9, 1, 16)];
    div3.wantsLayer = YES;
    div3.identifier = @"hud-div";
    [_tier2 addSubview:div3];
    sx += 7;

    NSArray<NSString *> *hexes = tuckPaletteHexes(self.isDark);
    for (NSInteger i = 0; i < 6; i++) {
        TuckHUDButton *cb = [[TuckHUDButton alloc] initWithFrame:NSMakeRect(sx, 5, 24, 24)];
        cb.glyphKind = @"swatch";
        cb.paramIndex = i;
        cb.swatchHex = hexes[i];
        cb.onClick = ^{
            NSArray<NSString *> *curHexes = tuckPaletteHexes(weakSelf.isDark);
            if (weakSelf.onSelectColor) weakSelf.onSelectColor(curHexes[i]);
        };
        [_tier2 addSubview:cb];
        [_swatchBtns addObject:cb];
        sx += 24;
    }
    _tier2.frame = NSMakeRect(0, 50, 250, 34);
    self.frame = NSMakeRect(0, 0, MAX(_tier1.frame.size.width, _tier2.frame.size.width), 84);
}

- (void)syncUI {
    NSColor *barBg = self.isDark ? tuckColorFromHex(@"#11192B", 0.94) : tuckColorFromHex(@"#FFFFFF", 0.95);
    NSColor *border = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.14] : [NSColor colorWithWhite:0.0 alpha:0.12];
    NSColor *divCol = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.13] : [NSColor colorWithWhite:0.0 alpha:0.12];

    for (NSView *bar in @[_tier1, _tier2]) {
        bar.layer.backgroundColor = barBg.CGColor;
        bar.layer.borderColor = border.CGColor;
        bar.layer.shadowColor = [NSColor blackColor].CGColor;
        bar.layer.shadowOpacity = self.isDark ? 0.45 : 0.18;
        bar.layer.shadowRadius = 10.0;
        bar.layer.shadowOffset = CGSizeMake(0, -3);
        for (NSView *sub in bar.subviews) {
            if ([sub.identifier isEqualToString:@"hud-div"]) {
                sub.layer.backgroundColor = divCol.CGColor;
            }
        }
    }

    for (TuckHUDButton *b in _toolBtns) {
        b.isDark = self.isDark;
        b.active = [b.actionTag isEqualToString:self.activeTool];
        [b setNeedsDisplay:YES];
    }
    for (TuckHUDButton *b in _strokeBtns) {
        b.isDark = self.isDark;
        b.active = (b.paramIndex == self.strokeIndex);
        [b setNeedsDisplay:YES];
    }
    NSArray<NSString *> *hexes = tuckPaletteHexes(self.isDark);
    for (NSUInteger i = 0; i < _swatchBtns.count && i < hexes.count; i++) {
        TuckHUDButton *b = _swatchBtns[i];
        b.isDark = self.isDark;
        b.swatchHex = hexes[i];
        b.active = (self.colorHex != nil && [b.swatchHex caseInsensitiveCompare:self.colorHex] == NSOrderedSame);
        [b setNeedsDisplay:YES];
    }
    _undoBtn.isDark = self.isDark; _undoBtn.disabled = !self.canUndo; [_undoBtn setNeedsDisplay:YES];
    _redoBtn.isDark = self.isDark; _redoBtn.disabled = !self.canRedo; [_redoBtn setNeedsDisplay:YES];
    _pinBtn.isDark = self.isDark; [_pinBtn setNeedsDisplay:YES];
    _saveBtn.isDark = self.isDark; [_saveBtn setNeedsDisplay:YES];
    _cancelBtn.isDark = self.isDark; [_cancelBtn setNeedsDisplay:YES];
    _copyBtn.isDark = self.isDark; [_copyBtn setNeedsDisplay:YES];
}

// Absorb clicks inside HUD background so they don't leak to the capture canvas.
- (void)mouseDown:(NSEvent *)event { (void)event; }
- (void)mouseDragged:(NSEvent *)event { (void)event; }
- (void)mouseUp:(NSEvent *)event { (void)event; }
@end

// =========================================================================
// Full-Screen Snipaste Capture Overlay Window & Canvas View
// =========================================================================

@interface TuckCaptureOverlayWindow : NSWindow
@end
@implementation TuckCaptureOverlayWindow
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return YES; }
- (NSRect)constrainFrameRect:(NSRect)frameRect toScreen:(NSScreen *)screen {
    (void)screen;
    return frameRect;
}
@end

@interface TuckCaptureOverlayView : NSView <NSTextFieldDelegate>
@property (nonatomic, weak) TuckCaptureOverlayWindow *hostWindow;
@property (nonatomic, weak) NSView *bgImageView;
@property (nonatomic, strong) NSScreen *targetScreen;
@property (nonatomic, assign) BOOL directPin;
@property (nonatomic, assign) BOOL isDark;
@property (nonatomic, assign) BOOL autoSnap;
@property (nonatomic, copy) NSString *preferredTool;
@property (nonatomic, copy) NSString *activeTool; // "" => move/resize mode
@property (nonatomic, copy) NSString *colorHex;
@property (nonatomic, assign) NSInteger strokeIndex;
@property (nonatomic, copy) void (^onClosed)(void);

- (instancetype)initWithFrame:(NSRect)frame
                  screenImage:(CGImageRef)img
                 backingScale:(CGFloat)scale
                  snapWindows:(NSArray<TuckSnapWinInfo *> *)windows;
- (void)setDarkMode:(BOOL)isDark;
- (void)handlePinHotkey;
- (void)handleRegionHotkey;
- (void)teardown;
@end

@implementation TuckCaptureOverlayView {
    CGImageRef _screenImage;
    CGContextRef _sampleCtx;
    uint8_t _sampleBuf[4];
    uint8_t *_rgbaPixels;
    size_t _pixelW;
    size_t _pixelH;
    size_t _bytesPerRow;
    CGFloat _backingScale;
    NSArray<TuckSnapWinInfo *> *_snapWindows;

    TuckCapPhase _phase;
    CGPoint _cursor;
    CGRect _selectionRect;
    TuckSnapWinInfo *_hoveredWin;
    NSString *_snapLabel;

    CGPoint _dragStart;
    CGRect _dragOrigRect;
    TuckCapHandle _activeHandle;
    BOOL _dragMoved;

    NSMutableArray<TuckAnnotationObj *> *_annotations;
    NSMutableArray<TuckAnnotationObj *> *_redoStack;
    TuckAnnotationObj *_draftAnnotation;
    NSInteger _nextNumber;

    TuckCaptureHUDView *_hudView;
    NSTextField *_inlineTextField;
    CGPoint _inlineTextOrigin;

    NSString *_toastText;
    NSTimer *_toastTimer;
    NSTrackingArea *_trackingArea;
    BOOL _finished;
}

- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstResponder { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { (void)event; return YES; }

- (instancetype)initWithFrame:(NSRect)frame
                  screenImage:(CGImageRef)img
                 backingScale:(CGFloat)scale
                  snapWindows:(NSArray<TuckSnapWinInfo *> *)windows {
    self = [super initWithFrame:frame];
    if (!self) return nil;
    _screenImage = CGImageRetain(img);
    _backingScale = scale > 0 ? scale : 2.0;
    _snapWindows = windows ?: @[];
    _phase = TuckCapPhaseSelecting;
    _snapLabel = @"自由选区";
    _annotations = [NSMutableArray array];
    _redoStack = [NSMutableArray array];
    _nextNumber = 1;
    _activeTool = @"";
    _preferredTool = @"arrow";
    _colorHex = @"#FF5C72";
    _strokeIndex = 1;

    // Record pixel dimensions without eagerly allocating a 22-60 MB RGBA copy;
    // _rgbaPixels is allocated lazily only if the user actually draws a mosaic annotation.
    if (img) {
        _pixelW = CGImageGetWidth(img);
        _pixelH = CGImageGetHeight(img);
        _bytesPerRow = _pixelW * 4;
    }
    [self setupHUD];

    // Initialize cursor to current mouse position immediately so magnifier & window snap appear on frame 0!
    NSPoint mouse = [NSEvent mouseLocation];
    NSRect sf = frame;
    _cursor = CGPointMake(
        fmax(0, fmin(sf.size.width, mouse.x - sf.origin.x)),
        fmax(0, fmin(sf.size.height, sf.size.height - (mouse.y - sf.origin.y)))
    );
    return self;
}

- (void)cleanupNonViewResources {
    if (_toastTimer) {
        [_toastTimer invalidate];
        _toastTimer = nil;
    }
    if (_inlineTextField) {
        _inlineTextField.delegate = nil;
    }
    if (_hudView) {
        _hudView.onSelectTool = nil;
        _hudView.onSelectStroke = nil;
        _hudView.onSelectColor = nil;
        _hudView.onAction = nil;
    }
    [_annotations removeAllObjects];
    [_redoStack removeAllObjects];
    _draftAnnotation = nil;
    _snapWindows = nil;
    _hoveredWin = nil;
    if (self.bgImageView && self.bgImageView.layer) {
        self.bgImageView.layer.contents = nil;
    }
    if (_sampleCtx) {
        CGContextRelease(_sampleCtx);
        _sampleCtx = NULL;
    }
    if (_screenImage) {
        CGImageRelease(_screenImage);
        _screenImage = NULL;
    }
    if (_rgbaPixels) {
        free(_rgbaPixels);
        _rgbaPixels = NULL;
    }
}

- (void)teardown {
    [self cleanupNonViewResources];
    if (_inlineTextField) {
        [_inlineTextField removeFromSuperview];
        _inlineTextField = nil;
    }
    if (_trackingArea) {
        [self removeTrackingArea:_trackingArea];
        _trackingArea = nil;
    }
    if (_hudView) {
        [_hudView removeFromSuperview];
        _hudView = nil;
    }
}

- (void)dealloc {
    [self cleanupNonViewResources];
}

- (void)ensurePixelBuffer {
    if (_rgbaPixels || !_screenImage) return;
    _pixelW = CGImageGetWidth(_screenImage);
    _pixelH = CGImageGetHeight(_screenImage);
    if (_pixelW == 0 || _pixelH == 0 || _pixelW > 16384 || _pixelH > 16384) return;
    _bytesPerRow = _pixelW * 4;
    _rgbaPixels = (uint8_t *)calloc(_pixelH, _bytesPerRow);
    if (!_rgbaPixels) return;
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!cs) {
        free(_rgbaPixels);
        _rgbaPixels = NULL;
        return;
    }
    CGContextRef bctx = CGBitmapContextCreate(
        _rgbaPixels, _pixelW, _pixelH, 8, _bytesPerRow, cs,
        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
    );
    CGColorSpaceRelease(cs);
    if (bctx) {
        CGContextDrawImage(bctx, CGRectMake(0, 0, _pixelW, _pixelH), _screenImage);
        CGContextRelease(bctx);
    } else {
        free(_rgbaPixels);
        _rgbaPixels = NULL;
    }
}

- (void)setupHUD {
    _hudView = [[TuckCaptureHUDView alloc] initWithIsDark:self.isDark];
    _hudView.hidden = YES;
    __weak typeof(self) weakSelf = self;
    _hudView.onSelectTool = ^(NSString *tool) {
        [weakSelf commitInlineTextIfNeeded];
        if ([weakSelf.activeTool isEqualToString:tool]) {
            weakSelf.activeTool = @""; // toggle back to Move/Adjust mode
        } else {
            weakSelf.activeTool = tool;
        }
        [weakSelf syncHUD];
        [weakSelf updateCursorShape];
    };
    _hudView.onSelectStroke = ^(NSInteger idx) {
        weakSelf.strokeIndex = idx;
        [weakSelf syncHUD];
    };
    _hudView.onSelectColor = ^(NSString *hex) {
        weakSelf.colorHex = hex;
        [weakSelf syncHUD];
    };
    _hudView.onAction = ^(NSString *action) {
        [weakSelf handleHUDAction:action];
    };
    [self addSubview:_hudView];
}

- (void)setDarkMode:(BOOL)isDark {
    self.isDark = isDark;
    [self syncHUD];
    [self setNeedsDisplay:YES];
}

- (void)syncHUD {
    _hudView.isDark = self.isDark;
    _hudView.activeTool = self.activeTool ?: @"";
    _hudView.strokeIndex = self.strokeIndex;
    _hudView.colorHex = self.colorHex ?: @"#FF5C72";
    _hudView.canUndo = (_annotations.count > 0);
    _hudView.canRedo = (_redoStack.count > 0);
    [_hudView syncUI];
    if (_inlineTextField) {
        _inlineTextField.textColor = tuckColorFromHex(self.colorHex, 1.0);
        _inlineTextField.font = [NSFont systemFontOfSize:tuckFontSizeForIndex(self.strokeIndex) weight:NSFontWeightSemibold];
    }
}

- (void)repositionHUD {
    if (_phase == TuckCapPhaseSelecting || _phase == TuckCapPhaseDraggingNew ||
        _selectionRect.size.width < 4 || _selectionRect.size.height < 4) {
        _hudView.hidden = YES;
        return;
    }
    _hudView.hidden = NO;
    CGSize hudSize = _hudView.frame.size;
    CGSize scr = self.bounds.size;
    CGFloat margin = 10.0;

    CGFloat hx = CGRectGetMaxX(_selectionRect) - hudSize.width;
    if (hx < 12.0) hx = _selectionRect.origin.x;
    if (hx + hudSize.width > scr.width - 12.0) hx = scr.width - hudSize.width - 12.0;
    if (hx < 12.0) hx = 12.0;

    CGFloat hy = CGRectGetMaxY(_selectionRect) + margin;
    if (hy + hudSize.height > scr.height - 12.0) {
        // Flip above selection
        CGFloat aboveY = _selectionRect.origin.y - hudSize.height - margin;
        if (aboveY >= 12.0) {
            hy = aboveY;
        } else {
            // Dock neatly inside bottom of selection
            hy = fmin(CGRectGetMaxY(_selectionRect) - hudSize.height - 12.0, scr.height - hudSize.height - 16.0);
        }
    }
    _hudView.frame = NSMakeRect(round(hx), round(hy), hudSize.width, hudSize.height);
    [self syncHUD];
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_trackingArea) {
        [self removeTrackingArea:_trackingArea];
    }
    _trackingArea = [[NSTrackingArea alloc] initWithRect:self.bounds
                                                 options:(NSTrackingMouseMoved | NSTrackingActiveAlways | NSTrackingInVisibleRect)
                                                   owner:self
                                                userInfo:nil];
    [self addTrackingArea:_trackingArea];
}

- (void)viewDidMoveToWindow {
    [super viewDidMoveToWindow];
    if (self.window) {
        NSPoint loc = [self.window mouseLocationOutsideOfEventStream];
        _cursor = [self convertPoint:loc fromView:nil];
        [self updateHoverWindowAt:_cursor];
        [self syncHUD];
        [self updateCursorShape];
        [self setNeedsDisplay:YES];
    }
}

- (void)updateHoverWindowAt:(CGPoint)pt {
    if (!self.autoSnap) {
        _hoveredWin = nil;
        _snapLabel = @"自由选区";
        return;
    }
    _hoveredWin = nil;
    for (TuckSnapWinInfo *w in _snapWindows) {
        if (CGRectContainsPoint(w.localRect, pt)) {
            _hoveredWin = w;
            break;
        }
    }
    if (_hoveredWin && _hoveredWin.owner.length > 0) {
        _snapLabel = [NSString stringWithFormat:@"窗口吸附 · %@", _hoveredWin.owner];
    } else if (_hoveredWin) {
        _snapLabel = @"窗口吸附";
    } else {
        _snapLabel = @"自由选区";
    }
}

- (CGPoint)handlePoint:(TuckCapHandle)h forRect:(CGRect)r {
    CGFloat mx = CGRectGetMidX(r);
    CGFloat my = CGRectGetMidY(r);
    switch (h) {
        case TuckCapHandleNW: return CGPointMake(CGRectGetMinX(r), CGRectGetMinY(r));
        case TuckCapHandleN:  return CGPointMake(mx, CGRectGetMinY(r));
        case TuckCapHandleNE: return CGPointMake(CGRectGetMaxX(r), CGRectGetMinY(r));
        case TuckCapHandleE:  return CGPointMake(CGRectGetMaxX(r), my);
        case TuckCapHandleSE: return CGPointMake(CGRectGetMaxX(r), CGRectGetMaxY(r));
        case TuckCapHandleS:  return CGPointMake(mx, CGRectGetMaxY(r));
        case TuckCapHandleSW: return CGPointMake(CGRectGetMinX(r), CGRectGetMaxY(r));
        case TuckCapHandleW:  return CGPointMake(CGRectGetMinX(r), my);
        default: return CGPointMake(mx, my);
    }
}

- (TuckCapHandle)hitTestSelectionAt:(CGPoint)pt {
    if (_selectionRect.size.width < 1 || _selectionRect.size.height < 1) {
        return TuckCapHandleNone;
    }
    const TuckCapHandle order[8] = {
        TuckCapHandleNW, TuckCapHandleNE, TuckCapHandleSE, TuckCapHandleSW,
        TuckCapHandleN, TuckCapHandleE, TuckCapHandleS, TuckCapHandleW
    };
    for (int i = 0; i < 8; i++) {
        CGPoint hp = [self handlePoint:order[i] forRect:_selectionRect];
        if (hypot(pt.x - hp.x, pt.y - hp.y) <= 10.0) {
            return order[i];
        }
    }
    if (CGRectContainsPoint(_selectionRect, pt)) {
        return TuckCapHandleBody;
    }
    return TuckCapHandleNone;
}

- (void)updateCursorShape {
    if (_phase == TuckCapPhaseSelecting || _phase == TuckCapPhaseDraggingNew) {
        [[NSCursor crosshairCursor] set];
        return;
    }
    if (!_hudView.hidden && NSPointInRect(_cursor, _hudView.frame)) {
        [[NSCursor arrowCursor] set];
        return;
    }
    TuckCapHandle hit = [self hitTestSelectionAt:_cursor];
    switch (hit) {
        case TuckCapHandleN:
        case TuckCapHandleS:
            [[NSCursor resizeUpDownCursor] set];
            return;
        case TuckCapHandleE:
        case TuckCapHandleW:
            [[NSCursor resizeLeftRightCursor] set];
            return;
        case TuckCapHandleNW:
        case TuckCapHandleSE:
        case TuckCapHandleNE:
        case TuckCapHandleSW:
            [[NSCursor crosshairCursor] set];
            return;
        case TuckCapHandleBody:
            if (self.activeTool.length > 0) {
                if ([self.activeTool isEqualToString:@"text"]) {
                    [[NSCursor IBeamCursor] set];
                } else {
                    [[NSCursor crosshairCursor] set];
                }
            } else {
                [[NSCursor openHandCursor] set];
            }
            return;
        default:
            [[NSCursor crosshairCursor] set];
            return;
    }
}

- (void)showToast:(NSString *)msg {
    _toastText = msg;
    [_toastTimer invalidate];
    __weak typeof(self) weakSelf = self;
    _toastTimer = [NSTimer scheduledTimerWithTimeInterval:1.6 repeats:NO block:^(NSTimer * _Nonnull timer) {
        (void)timer;
        TuckCaptureOverlayView *strongSelf = weakSelf;
        if (!strongSelf) return;
        strongSelf->_toastText = nil;
        [strongSelf setNeedsDisplay:YES];
    }];
    [self setNeedsDisplay:YES];
}

- (void)samplePixelAt:(CGPoint)pt r:(uint8_t *)outR g:(uint8_t *)outG b:(uint8_t *)outB {
    *outR = 0; *outG = 0; *outB = 0;
    if (_pixelW == 0 || _pixelH == 0) return;
    int px = (int)fmax(0, fmin((double)_pixelW - 1, round(pt.x * _backingScale)));
    int py = (int)fmax(0, fmin((double)_pixelH - 1, round(pt.y * _backingScale)));
    if (_rgbaPixels) {
        const uint8_t *p = _rgbaPixels + (size_t)py * _bytesPerRow + (size_t)px * 4;
        *outR = p[0];
        *outG = p[1];
        *outB = p[2];
        return;
    }
    if (!_screenImage) return;
    // Zero-alloc 1x1 pixel crop into persistent reusable 1x1 CGBitmapContext.
    CGImageRef dot = CGImageCreateWithImageInRect(_screenImage, CGRectMake(px, py, 1, 1));
    if (!dot) return;
    if (!_sampleCtx) {
        static CGColorSpaceRef sRGB = NULL;
        static dispatch_once_t onceToken;
        dispatch_once(&onceToken, ^{ sRGB = CGColorSpaceCreateWithName(kCGColorSpaceSRGB); });
        _sampleCtx = CGBitmapContextCreate(_sampleBuf, 1, 1, 8, 4, sRGB,
                                           kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    }
    if (_sampleCtx) {
        _sampleBuf[0] = 0; _sampleBuf[1] = 0; _sampleBuf[2] = 0; _sampleBuf[3] = 0;
        CGContextDrawImage(_sampleCtx, CGRectMake(0, 0, 1, 1), dot);
        *outR = _sampleBuf[0];
        *outG = _sampleBuf[1];
        *outB = _sampleBuf[2];
    }
    CGImageRelease(dot);
}

// =========================================================================
// Inline Text Annotation Editor
// =========================================================================

- (void)beginInlineTextAt:(CGPoint)pt {
    [self commitInlineTextIfNeeded];
    _inlineTextOrigin = pt;
    CGFloat fs = tuckFontSizeForIndex(self.strokeIndex);
    CGFloat maxW = fmax(140.0, CGRectGetMaxX(_selectionRect) - pt.x - 6.0);
    NSTextField *tf = [[NSTextField alloc] initWithFrame:NSMakeRect(pt.x, pt.y - 2, fmin(280.0, maxW), fs + 14)];
    tf.font = [NSFont systemFontOfSize:fs weight:NSFontWeightSemibold];
    tf.textColor = tuckColorFromHex(self.colorHex, 1.0);
    tf.backgroundColor = self.isDark ? [NSColor colorWithWhite:0.06 alpha:0.65] : [NSColor colorWithWhite:1.0 alpha:0.82];
    tf.drawsBackground = YES;
    tf.bordered = YES;
    tf.focusRingType = NSFocusRingTypeNone;
    tf.placeholderString = @"输入标注文字，回车确认";
    tf.delegate = self;
    [self addSubview:tf];
    _inlineTextField = tf;
    [self.window makeFirstResponder:tf];
}

- (void)commitInlineTextIfNeeded {
    if (!_inlineTextField) return;
    NSString *txt = [_inlineTextField.stringValue stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    NSTextField *tf = _inlineTextField;
    tf.delegate = nil;
    _inlineTextField = nil;
    [tf removeFromSuperview];
    [self.window makeFirstResponder:self];
    if (txt.length > 0) {
        TuckAnnotationObj *obj = [[TuckAnnotationObj alloc] init];
        obj.tool = @"text";
        obj.colorHex = self.colorHex;
        obj.strokeWidth = tuckStrokeWidthForIndex(self.strokeIndex);
        obj.startPt = _inlineTextOrigin;
        obj.endPt = _inlineTextOrigin;
        obj.text = txt;
        [_annotations addObject:obj];
        [_redoStack removeAllObjects];
        [self syncHUD];
        [self setNeedsDisplay:YES];
    }
}

- (void)cancelInlineText {
    if (!_inlineTextField) return;
    NSTextField *tf = _inlineTextField;
    tf.delegate = nil;
    _inlineTextField = nil;
    [tf removeFromSuperview];
    [self.window makeFirstResponder:self];
    [self setNeedsDisplay:YES];
}

- (BOOL)control:(NSControl *)control textView:(NSTextView *)textView doCommandBySelector:(SEL)commandSelector {
    (void)control;
    (void)textView;
    if (commandSelector == @selector(insertNewline:)) {
        [self commitInlineTextIfNeeded];
        return YES;
    }
    if (commandSelector == @selector(cancelOperation:)) {
        [self cancelInlineText];
        return YES;
    }
    return NO;
}

// =========================================================================
// Mouse & Keyboard Input Handling
// =========================================================================

- (CGPoint)clampedPoint:(CGPoint)pt {
    return CGPointMake(
        fmax(0, fmin(self.bounds.size.width, pt.x)),
        fmax(0, fmin(self.bounds.size.height, pt.y))
    );
}

- (void)mouseMoved:(NSEvent *)event {
    _cursor = [self clampedPoint:[self convertPoint:event.locationInWindow fromView:nil]];
    if (_phase == TuckCapPhaseSelecting) {
        [self updateHoverWindowAt:_cursor];
    }
    [self updateCursorShape];
    [self setNeedsDisplay:YES];
}

- (void)mouseDown:(NSEvent *)event {
    CGPoint pt = [self clampedPoint:[self convertPoint:event.locationInWindow fromView:nil]];
    _cursor = pt;

    if (_inlineTextField && !NSPointInRect(pt, _inlineTextField.frame)) {
        [self commitInlineTextIfNeeded];
    }

    if (_phase == TuckCapPhaseSelecting) {
        [self updateHoverWindowAt:pt];
        _phase = TuckCapPhaseDraggingNew;
        _dragStart = pt;
        _dragMoved = NO;
        [self setNeedsDisplay:YES];
        return;
    }

    if (_phase == TuckCapPhaseSelected) {
        TuckCapHandle hit = [self hitTestSelectionAt:pt];

        // Double-click inside selection in move mode => instant Copy & Close (Snipaste signature!)
        if (event.clickCount == 2 && hit == TuckCapHandleBody && self.activeTool.length == 0) {
            [self finishWithAction:@"copy"];
            return;
        }

        // Handle resize always works even when a drawing tool is active!
        if (hit >= TuckCapHandleNW && hit <= TuckCapHandleW) {
            _phase = TuckCapPhaseResizing;
            _activeHandle = hit;
            _dragStart = pt;
            _dragOrigRect = _selectionRect;
            [self setNeedsDisplay:YES];
            return;
        }

        if (hit == TuckCapHandleBody) {
            if (self.activeTool.length == 0) {
                _phase = TuckCapPhaseMoving;
                _dragStart = pt;
                _dragOrigRect = _selectionRect;
                [[NSCursor closedHandCursor] set];
                return;
            }
            // Start drawing active annotation tool
            if ([self.activeTool isEqualToString:@"text"]) {
                [self beginInlineTextAt:pt];
                return;
            }
            if ([self.activeTool isEqualToString:@"number"]) {
                TuckAnnotationObj *obj = [[TuckAnnotationObj alloc] init];
                obj.tool = @"number";
                obj.colorHex = self.colorHex;
                obj.strokeWidth = tuckStrokeWidthForIndex(self.strokeIndex);
                obj.startPt = pt;
                obj.endPt = pt;
                obj.number = _nextNumber++;
                [_annotations addObject:obj];
                [_redoStack removeAllObjects];
                [self syncHUD];
                [self setNeedsDisplay:YES];
                return;
            }
            if ([self.activeTool isEqualToString:@"mosaic"]) {
                [self ensurePixelBuffer];
            }
            TuckAnnotationObj *draft = [[TuckAnnotationObj alloc] init];
            draft.tool = self.activeTool;
            draft.colorHex = self.colorHex;
            draft.strokeWidth = tuckStrokeWidthForIndex(self.strokeIndex);
            draft.startPt = pt;
            draft.endPt = pt;
            if ([self.activeTool isEqualToString:@"pen"]) {
                draft.points = [NSMutableArray arrayWithObject:[NSValue valueWithPoint:pt]];
            }
            _draftAnnotation = draft;
            _phase = TuckCapPhaseDrawing;
            [self setNeedsDisplay:YES];
            return;
        }

        // Clicking outside selection when no annotations exist starts a fresh selection drag
        if (hit == TuckCapHandleNone && _annotations.count == 0) {
            _selectionRect = CGRectZero;
            _hudView.hidden = YES;
            _phase = TuckCapPhaseDraggingNew;
            _dragStart = pt;
            _dragMoved = NO;
            [self setNeedsDisplay:YES];
        }
    }
}

- (void)mouseDragged:(NSEvent *)event {
    CGPoint pt = [self clampedPoint:[self convertPoint:event.locationInWindow fromView:nil]];
    _cursor = pt;

    switch (_phase) {
        case TuckCapPhaseDraggingNew: {
            if (hypot(pt.x - _dragStart.x, pt.y - _dragStart.y) >= 4.0) {
                _dragMoved = YES;
            }
            if (_dragMoved) {
                CGFloat x0 = round(fmin(_dragStart.x, pt.x));
                CGFloat y0 = round(fmin(_dragStart.y, pt.y));
                CGFloat x1 = round(fmax(_dragStart.x, pt.x));
                CGFloat y1 = round(fmax(_dragStart.y, pt.y));
                _selectionRect = CGRectMake(x0, y0, x1 - x0, y1 - y0);
                _snapLabel = @"自由选区";
            }
            [self setNeedsDisplay:YES];
            break;
        }
        case TuckCapPhaseMoving: {
            CGFloat dx = round(pt.x - _dragStart.x);
            CGFloat dy = round(pt.y - _dragStart.y);
            CGFloat nx = fmax(0, fmin(self.bounds.size.width - _dragOrigRect.size.width, _dragOrigRect.origin.x + dx));
            CGFloat ny = fmax(0, fmin(self.bounds.size.height - _dragOrigRect.size.height, _dragOrigRect.origin.y + dy));
            _selectionRect = CGRectMake(round(nx), round(ny), _dragOrigRect.size.width, _dragOrigRect.size.height);
            [self repositionHUD];
            [self setNeedsDisplay:YES];
            break;
        }
        case TuckCapPhaseResizing: {
            CGFloat left = CGRectGetMinX(_dragOrigRect);
            CGFloat top = CGRectGetMinY(_dragOrigRect);
            CGFloat right = CGRectGetMaxX(_dragOrigRect);
            CGFloat bottom = CGRectGetMaxY(_dragOrigRect);
            switch (_activeHandle) {
                case TuckCapHandleNW: left = pt.x; top = pt.y; break;
                case TuckCapHandleN:  top = pt.y; break;
                case TuckCapHandleNE: right = pt.x; top = pt.y; break;
                case TuckCapHandleE:  right = pt.x; break;
                case TuckCapHandleSE: right = pt.x; bottom = pt.y; break;
                case TuckCapHandleS:  bottom = pt.y; break;
                case TuckCapHandleSW: left = pt.x; bottom = pt.y; break;
                case TuckCapHandleW:  left = pt.x; break;
                default: break;
            }
            if (left > right) { CGFloat tmp = left; left = right; right = tmp; }
            if (top > bottom) { CGFloat tmp = top; top = bottom; bottom = tmp; }
            _selectionRect = CGRectMake(round(left), round(top), fmax(4, round(right - left)), fmax(4, round(bottom - top)));
            [self repositionHUD];
            [self setNeedsDisplay:YES];
            break;
        }
        case TuckCapPhaseDrawing: {
            if (_draftAnnotation) {
                CGPoint clampedToSel = CGPointMake(
                    fmax(CGRectGetMinX(_selectionRect), fmin(CGRectGetMaxX(_selectionRect), pt.x)),
                    fmax(CGRectGetMinY(_selectionRect), fmin(CGRectGetMaxY(_selectionRect), pt.y))
                );
                _draftAnnotation.endPt = clampedToSel;
                if ([_draftAnnotation.tool isEqualToString:@"pen"]) {
                    [_draftAnnotation.points addObject:[NSValue valueWithPoint:clampedToSel]];
                }
                [self setNeedsDisplay:YES];
            }
            break;
        }
        default:
            break;
    }
}

- (void)mouseUp:(NSEvent *)event {
    CGPoint pt = [self clampedPoint:[self convertPoint:event.locationInWindow fromView:nil]];
    _cursor = pt;

    switch (_phase) {
        case TuckCapPhaseDraggingNew: {
            if (_dragMoved) {
                CGFloat x0 = round(fmin(_dragStart.x, pt.x));
                CGFloat y0 = round(fmin(_dragStart.y, pt.y));
                CGFloat x1 = round(fmax(_dragStart.x, pt.x));
                CGFloat y1 = round(fmax(_dragStart.y, pt.y));
                if (x1 - x0 >= 4 && y1 - y0 >= 4) {
                    _selectionRect = CGRectMake(x0, y0, x1 - x0, y1 - y0);
                    _snapLabel = @"自由选区";
                    _phase = TuckCapPhaseSelected;
                } else {
                    _selectionRect = CGRectZero;
                    _phase = TuckCapPhaseSelecting;
                }
            } else if (_hoveredWin && _hoveredWin.localRect.size.width >= 16 && _hoveredWin.localRect.size.height >= 16) {
                _selectionRect = _hoveredWin.localRect;
                _phase = TuckCapPhaseSelected;
            } else {
                _selectionRect = CGRectZero;
                _phase = TuckCapPhaseSelecting;
            }

            if (_phase == TuckCapPhaseSelected) {
                if (self.directPin) {
                    [self finishWithAction:@"pin"];
                    return;
                }
                [self repositionHUD];
            }
            [self updateCursorShape];
            [self setNeedsDisplay:YES];
            break;
        }
        case TuckCapPhaseMoving:
        case TuckCapPhaseResizing: {
            _phase = TuckCapPhaseSelected;
            _activeHandle = TuckCapHandleNone;
            [self repositionHUD];
            [self updateCursorShape];
            [self setNeedsDisplay:YES];
            break;
        }
        case TuckCapPhaseDrawing: {
            _phase = TuckCapPhaseSelected;
            if (_draftAnnotation) {
                [self commitDraftAnnotationIfValid];
                [self syncHUD];
            }
            [self setNeedsDisplay:YES];
            break;
        }
        default:
            break;
    }
}

- (void)commitDraftAnnotationIfValid {
    if (!_draftAnnotation) return;
    BOOL valid = NO;
    if ([_draftAnnotation.tool isEqualToString:@"pen"]) {
        valid = (_draftAnnotation.points.count >= 2);
    } else {
        valid = (hypot(_draftAnnotation.endPt.x - _draftAnnotation.startPt.x,
                       _draftAnnotation.endPt.y - _draftAnnotation.startPt.y) >= 3.0);
    }
    if (valid) {
        [_annotations addObject:_draftAnnotation];
        [_redoStack removeAllObjects];
    }
    _draftAnnotation = nil;
}

- (void)handlePinHotkey {
    if (_finished) return;
    // If a selection already exists (Selected / Moving / Resizing / Drawing), Pin immediately!
    if (_phase >= TuckCapPhaseSelected &&
        _selectionRect.size.width >= 4.0 &&
        _selectionRect.size.height >= 4.0) {
        if (_phase == TuckCapPhaseDrawing) {
            [self commitDraftAnnotationIfValid];
            _phase = TuckCapPhaseSelected;
        }
        [self finishWithAction:@"pin"];
        return;
    }
    // Otherwise (Selecting or DraggingNew): upgrade this live overlay to direct-pin mode so
    // releasing the drag or clicking a snapped window pins immediately without needing Esc -> F3.
    self.directPin = YES;
    [self showToast:@"已切换为直接贴图（框选松手或单击窗口即贴图）"];
}

- (void)handleRegionHotkey {
    if (_finished) return;
    // Symmetric transition: if user pressed F3 (directPin) before selecting and now presses F1,
    // switch back to normal region capture + annotation mode.
    if (self.directPin && (_phase == TuckCapPhaseSelecting || _phase == TuckCapPhaseDraggingNew)) {
        self.directPin = NO;
        [self showToast:@"已切换为区域截图与标注模式"];
    }
}

- (void)rightMouseDown:(NSEvent *)event {
    (void)event;
    if (_inlineTextField) {
        [self cancelInlineText];
        return;
    }
    [self finishWithAction:@"cancel"];
}

- (void)keyDown:(NSEvent *)event {
    if (_inlineTextField) {
        return;
    }
    unsigned short kc = event.keyCode;
    NSEventModifierFlags mods = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
    NSString *chars = [event.charactersIgnoringModifiers lowercaseString] ?: @"";

    // Esc => cancel
    if (kc == 53) {
        [self finishWithAction:@"cancel"];
        return;
    }
    // Return / Enter => Copy & Close
    if (kc == 36 || kc == 76) {
        if (_phase == TuckCapPhaseSelected && _selectionRect.size.width >= 4) {
            [self finishWithAction:@"copy"];
        }
        return;
    }
    // F3 (kVK_F3 == 99) fallback when key event reaches view directly (Note: macOS sets NSEventModifierFlagFunction on Fn keys)
    if (kc == 99 && (mods & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption | NSEventModifierFlagShift)) == 0) {
        [self handlePinHotkey];
        return;
    }
    // Arrow keys => 1px precision nudge (Shift = 10px)
    if (_phase == TuckCapPhaseSelected && _selectionRect.size.width >= 4) {
        CGFloat step = (mods & NSEventModifierFlagShift) ? 10.0 : 1.0;
        CGFloat dx = 0, dy = 0;
        if (kc == 123) dx = -step;      // Left
        else if (kc == 124) dx = step;  // Right
        else if (kc == 126) dy = -step; // Up
        else if (kc == 125) dy = step;  // Down
        if (dx != 0 || dy != 0) {
            CGFloat nx = fmax(0, fmin(self.bounds.size.width - _selectionRect.size.width, _selectionRect.origin.x + dx));
            CGFloat ny = fmax(0, fmin(self.bounds.size.height - _selectionRect.size.height, _selectionRect.origin.y + dy));
            _selectionRect = CGRectMake(round(nx), round(ny), _selectionRect.size.width, _selectionRect.size.height);
            [self repositionHUD];
            [self setNeedsDisplay:YES];
            return;
        }
    }

    // Cmd shortcuts
    if (mods & NSEventModifierFlagCommand) {
        if ([chars isEqualToString:@"z"]) {
            if (mods & NSEventModifierFlagShift) {
                [self handleHUDAction:@"redo"];
            } else {
                [self handleHUDAction:@"undo"];
            }
            return;
        }
        if ([chars isEqualToString:@"s"]) {
            if (_phase == TuckCapPhaseSelected && _selectionRect.size.width >= 4) {
                [self finishWithAction:(mods & NSEventModifierFlagShift) ? @"save_as" : @"save"];
            }
            return;
        }
        if ([chars isEqualToString:@"c"]) {
            if (_phase == TuckCapPhaseSelected && _selectionRect.size.width >= 4) {
                [self finishWithAction:@"copy"];
            }
            return;
        }
    }

    // Plain single-key shortcuts
    if ((mods & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption)) == 0) {
        if ([chars isEqualToString:@"c"]) {
            uint8_t r = 0, g = 0, b = 0;
            [self samplePixelAt:_cursor r:&r g:&g b:&b];
            NSString *hex = [NSString stringWithFormat:@"#%02X%02X%02X", r, g, b];
            tuck_capture_copy_text_clipboard(hex.UTF8String);
            [self showToast:[NSString stringWithFormat:@"已复制色值 %@  RGB(%d,%d,%d)", hex, r, g, b]];
            tuckPushCaptureEvent(@{@"action": @"color_copied", @"message": hex});
            return;
        }
        if ([chars isEqualToString:@"p"] && _phase == TuckCapPhaseSelected && _selectionRect.size.width >= 4) {
            [self finishWithAction:@"pin"];
            return;
        }
        NSDictionary<NSString *, NSString *> *numTools = @{
            @"1": @"rect", @"2": @"ellipse", @"3": @"arrow", @"4": @"pen",
            @"5": @"mosaic", @"6": @"text", @"7": @"number",
        };
        NSString *t = numTools[chars];
        if (t && _phase == TuckCapPhaseSelected) {
            self.activeTool = [self.activeTool isEqualToString:t] ? @"" : t;
            [self syncHUD];
            [self updateCursorShape];
            return;
        }
    }
}

- (void)handleHUDAction:(NSString *)action {
    [self commitInlineTextIfNeeded];
    if ([action isEqualToString:@"undo"]) {
        if (_annotations.count > 0) {
            TuckAnnotationObj *last = _annotations.lastObject;
            [_annotations removeLastObject];
            [_redoStack addObject:last];
            if ([last.tool isEqualToString:@"number"] && _nextNumber > 1) {
                _nextNumber--;
            }
            [self syncHUD];
            [self setNeedsDisplay:YES];
        }
        return;
    }
    if ([action isEqualToString:@"redo"]) {
        if (_redoStack.count > 0) {
            TuckAnnotationObj *last = _redoStack.lastObject;
            [_redoStack removeLastObject];
            [_annotations addObject:last];
            if ([last.tool isEqualToString:@"number"] && last.number >= _nextNumber) {
                _nextNumber = last.number + 1;
            }
            [self syncHUD];
            [self setNeedsDisplay:YES];
        }
        return;
    }
    [self finishWithAction:action];
}

// =========================================================================
// High-DPI Retina Cropped + Annotated Export
// =========================================================================

- (NSData *)renderAnnotatedSelectionPNG:(int *)outPixelW pixelH:(int *)outPixelH {
    if (!_screenImage || _pixelW == 0 || _pixelH == 0 ||
        _selectionRect.size.width < 1 || _selectionRect.size.height < 1) {
        return nil;
    }
    CGFloat sc = (isfinite(_backingScale) && _backingScale > 0) ? _backingScale : 2.0;
    int cropX = (int)fmax(0, fmin((double)_pixelW - 1, llround(_selectionRect.origin.x * sc)));
    int cropY = (int)fmax(0, fmin((double)_pixelH - 1, llround(_selectionRect.origin.y * sc)));
    int cropW = (int)fmax(1, fmin((double)_pixelW - cropX, llround(_selectionRect.size.width * sc)));
    int cropH = (int)fmax(1, fmin((double)_pixelH - cropY, llround(_selectionRect.size.height * sc)));
    if (outPixelW) *outPixelW = cropW;
    if (outPixelH) *outPixelH = cropH;

    CGImageRef cropped = CGImageCreateWithImageInRect(_screenImage, CGRectMake(cropX, cropY, cropW, cropH));
    if (!cropped) return nil;

    // Fast path: when no annotations were drawn, encode cropped CGImage directly via ImageIO
    // without allocating an intermediate full-size CGBitmapContext or copying pixels twice.
    if (_annotations.count == 0) {
        NSData *pngData = tuckEncodeCGImagePNG(cropped);
        CGImageRelease(cropped);
        return pngData;
    }

    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!cs) {
        CGImageRelease(cropped);
        return nil;
    }
    CGContextRef ctx = CGBitmapContextCreate(
        NULL, (size_t)cropW, (size_t)cropH, 8, (size_t)cropW * 4, cs,
        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
    );
    CGColorSpaceRelease(cs);
    if (!ctx) {
        CGImageRelease(cropped);
        return nil;
    }

    // Draw cropped frozen screenshot (unflipped standard CGContext)
    CGContextDrawImage(ctx, CGRectMake(0, 0, cropW, cropH), cropped);
    CGImageRelease(cropped);

    // Flip coordinate system to top-left logical points matching live overlay view 1:1 with exact pixel origin
    CGPoint exactOrigin = CGPointMake((CGFloat)cropX / sc, (CGFloat)cropY / sc);
    CGContextSaveGState(ctx);
    CGContextTranslateCTM(ctx, 0, (CGFloat)cropH);
    CGContextScaleCTM(ctx, sc, -sc);
    for (TuckAnnotationObj *a in _annotations) {
        tuckDrawSingleAnnotation(ctx, a, exactOrigin, _rgbaPixels, _pixelW, _pixelH, _bytesPerRow, sc);
    }
    CGContextRestoreGState(ctx);

    CGImageRef finalImg = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    if (!finalImg) return nil;

    NSData *pngData = tuckEncodeCGImagePNG(finalImg);
    CGImageRelease(finalImg);
    return pngData;
}

- (void)finishWithAction:(NSString *)action {
    if (_finished) return;
    _finished = YES;
    [self commitInlineTextIfNeeded];

    // Snapshot all ivars needed after teardown/close onto local stack variables so no code
    // below win.contentView = nil / closedCb() can ever read self ivars under optimized ARC.
    NSString *actionCopy = action ? [action copy] : @"cancel";
    const CGRect selRect = _selectionRect;
    const int logicalW = (int)llround(selRect.size.width);
    const int logicalH = (int)llround(selRect.size.height);

    NSString *pngPath = @"";
    int pixelW = 0, pixelH = 0;
    NSData *pngData = nil;
    if (![actionCopy isEqualToString:@"cancel"] && selRect.size.width >= 2 && selRect.size.height >= 2) {
        pngData = [self renderAnnotatedSelectionPNG:&pixelW pixelH:&pixelH];
        if (pngData && pngData.length > 0) {
            // For instant zero-latency Copy, write to NSPasteboard immediately without creating an orphan temp file.
            if ([actionCopy isEqualToString:@"copy"]) {
                NSPasteboard *pb = [NSPasteboard generalPasteboard];
                [pb clearContents];
                [pb setData:pngData forType:NSPasteboardTypePNG];
            } else if ([actionCopy isEqualToString:@"save"] || [actionCopy isEqualToString:@"pin"]) {
                pngPath = tuckWriteTempPNG(pngData) ?: @"";
            }
        }
    }

    // Compute exact AppKit screen origin for in-place Pin placement
    NSRect sf = self.targetScreen ? self.targetScreen.frame : self.window.frame;
    double pinScreenX = sf.origin.x + selRect.origin.x;
    double pinScreenY = sf.origin.y + (sf.size.height - selRect.origin.y - selRect.size.height);

    NSString *title = @"桌面贴图";
    if (_snapLabel.length > 0 && ![_snapLabel isEqualToString:@"自由选区"]) {
        title = [_snapLabel stringByReplacingOccurrencesOfString:@"窗口吸附 · " withString:@""];
    }

    // Release large full-screen CGImage, RGBA buffer, and WindowServer/CA backing IOSurface immediately!
    TuckCaptureOverlayWindow *win = self.hostWindow;
    void (^closedCb)(void) = self.onClosed;
    self.onClosed = nil;
    [[NSCursor arrowCursor] set];
    [self teardown];
    [win orderOut:nil];
    win.contentView = nil;
    [win close];
    if (closedCb) closedCb();
    [CATransaction flush];

    // If user requested "save_as" (⇧⌘S), show native NSSavePanel now that overlay is closed
    if ([actionCopy isEqualToString:@"save_as"] && pngData && pngData.length > 0) {
        NSSavePanel *panel = [NSSavePanel savePanel];
        panel.nameFieldStringValue = [NSString stringWithFormat:@"Tuck-%.0f.png", [[NSDate date] timeIntervalSince1970]];
        panel.canCreateDirectories = YES;
        [NSApp activateIgnoringOtherApps:YES];
        if ([panel runModal] == NSModalResponseOK && panel.URL) {
            [pngData writeToURL:panel.URL atomically:YES];
            tuckPushCaptureEvent(@{
                @"action": @"saved_custom",
                @"message": panel.URL.path ?: @"",
            });
        } else {
            tuckPushCaptureEvent(@{@"action": @"cancel"});
        }
        return;
    }

    tuckPushCaptureEvent(@{
        @"action": actionCopy,
        @"png_path": pngPath,
        @"logical_w": @(logicalW),
        @"logical_h": @(logicalH),
        @"pixel_w": @(pixelW),
        @"pixel_h": @(pixelH),
        @"screen_x": @(pinScreenX),
        @"screen_y": @(pinScreenY),
        @"title": title,
    });
}

// =========================================================================
// CoreGraphics Rendering (Strict Z-Order: Image -> Annotations -> Scrim -> Border -> 8 Handles -> Loupe -> Pills)
// =========================================================================

- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    CGContextRef ctx = [[NSGraphicsContext currentContext] CGContext];
    if (!ctx) return;
    CGRect bounds = self.bounds;

    // 1. Frozen full-screen display capture is composited directly by the GPU-backed bgImageView CALayer
    // underneath this transparent overlay view (zero CPU 6K redraw per mouse move!).
    // Fallback draw only if no bgImageView layer is attached.
    if (_screenImage && (!self.bgImageView || !self.bgImageView.layer || self.bgImageView.layer.contents == nil)) {
        CGContextSaveGState(ctx);
        CGContextTranslateCTM(ctx, 0, bounds.size.height);
        CGContextScaleCTM(ctx, 1.0, -1.0);
        CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
        CGContextDrawImage(ctx, CGRectMake(0, 0, bounds.size.width, bounds.size.height), _screenImage);
        CGContextRestoreGState(ctx);
    }

    // Active highlight rect (selection rect, or hovered snap window in Selecting phase)
    CGRect activeRect = CGRectZero;
    BOOL hasActiveRect = NO;
    if (_phase == TuckCapPhaseSelecting) {
        if (_hoveredWin) {
            activeRect = _hoveredWin.localRect;
            hasActiveRect = YES;
        }
    } else if (_selectionRect.size.width >= 1 && _selectionRect.size.height >= 1) {
        activeRect = _selectionRect;
        hasActiveRect = YES;
    }

    // 2. Draw committed + live draft annotations clipped strictly inside selectionRect
    if (_phase >= TuckCapPhaseSelected && hasActiveRect) {
        CGContextSaveGState(ctx);
        CGContextClipToRect(ctx, activeRect);
        for (TuckAnnotationObj *a in _annotations) {
            tuckDrawSingleAnnotation(ctx, a, CGPointZero, _rgbaPixels, _pixelW, _pixelH, _bytesPerRow, _backingScale);
        }
        if (_draftAnnotation) {
            tuckDrawSingleAnnotation(ctx, _draftAnnotation, CGPointZero, _rgbaPixels, _pixelW, _pixelH, _bytesPerRow, _backingScale);
        }
        CGContextRestoreGState(ctx);
    }

    // 3. Draw dark outer scrim using Even-Odd fill so interior stays 100% crisp & untouched
    CGContextSaveGState(ctx);
    NSColor *scrimColor = self.isDark
        ? [NSColor colorWithSRGBRed:0.03 green:0.05 blue:0.10 alpha:0.52]
        : [NSColor colorWithSRGBRed:0.05 green:0.10 blue:0.20 alpha:0.36];
    CGContextSetFillColorWithColor(ctx, scrimColor.CGColor);
    CGContextAddRect(ctx, bounds);
    if (hasActiveRect) {
        CGContextAddRect(ctx, activeRect);
    }
    CGContextEOFillPath(ctx);
    CGContextRestoreGState(ctx);

    // 4. Crisp 2pt Cyan selection frame ON TOP of the dark scrim
    NSColor *cyan = tuckColorFromHex(@"#4CC9FF", 1.0);
    if (hasActiveRect) {
        CGContextSaveGState(ctx);
        CGContextSetStrokeColorWithColor(ctx, cyan.CGColor);
        CGContextSetLineWidth(ctx, 2.0);
        CGContextStrokeRect(ctx, CGRectInset(activeRect, 0.5, 0.5));
        CGContextRestoreGState(ctx);
    }

    // 5. Draw 8 circular handles ABOVE the dark scrim and cyan border (NEVER dimmed or cut in half!)
    if (_phase >= TuckCapPhaseSelected && hasActiveRect) {
        const TuckCapHandle handles[8] = {
            TuckCapHandleNW, TuckCapHandleN, TuckCapHandleNE, TuckCapHandleE,
            TuckCapHandleSE, TuckCapHandleS, TuckCapHandleSW, TuckCapHandleW
        };
        CGContextSaveGState(ctx);
        for (int i = 0; i < 8; i++) {
            CGPoint hp = [self handlePoint:handles[i] forRect:activeRect];
            CGRect dot = CGRectMake(hp.x - 5.0, hp.y - 5.0, 10.0, 10.0);
            CGContextSetShadowWithColor(ctx, CGSizeMake(0, 1), 3.0, [NSColor colorWithWhite:0 alpha:0.45].CGColor);
            CGContextSetFillColorWithColor(ctx, [NSColor whiteColor].CGColor);
            CGContextFillEllipseInRect(ctx, dot);
            CGContextSetShadowWithColor(ctx, CGSizeZero, 0, NULL);
            CGContextSetStrokeColorWithColor(ctx, cyan.CGColor);
            CGContextSetLineWidth(ctx, 2.0);
            CGContextStrokeEllipseInRect(ctx, dot);
        }
        CGContextRestoreGState(ctx);
    }

    // 6. Crosshair hairlines + Snipaste Pixel Magnifier Loupe (during Selecting / DraggingNew / Resizing)
    if (_phase == TuckCapPhaseSelecting || _phase == TuckCapPhaseDraggingNew || _phase == TuckCapPhaseResizing) {
        CGContextSaveGState(ctx);
        CGContextSetStrokeColorWithColor(ctx, [cyan colorWithAlphaComponent:0.55].CGColor);
        CGContextSetLineWidth(ctx, 1.0);
        CGContextMoveToPoint(ctx, 0, round(_cursor.y) + 0.5);
        CGContextAddLineToPoint(ctx, bounds.size.width, round(_cursor.y) + 0.5);
        CGContextMoveToPoint(ctx, round(_cursor.x) + 0.5, 0);
        CGContextAddLineToPoint(ctx, round(_cursor.x) + 0.5, bounds.size.height);
        CGContextStrokePath(ctx);
        CGContextRestoreGState(ctx);

        [self drawMagnifierLoupeInContext:ctx];
    }

    // 7. Top-left dimension & snap pill
    if (hasActiveRect && activeRect.size.width >= 4 && activeRect.size.height >= 4) {
        [self drawSizePillInContext:ctx forRect:activeRect];
    }

    // 8. Toast pill (e.g., color hex copied)
    if (_toastText.length > 0) {
        [self drawToastInContext:ctx text:_toastText];
    }
}

- (void)drawMagnifierLoupeInContext:(CGContextRef)ctx {
    CGFloat loupeW = 160.0;
    CGFloat imgH = 104.0;
    CGFloat infoH = 58.0;
    CGFloat loupeH = imgH + infoH;
    CGFloat offset = 22.0;

    CGFloat lx = _cursor.x + offset;
    CGFloat ly = _cursor.y + offset;
    if (lx + loupeW > self.bounds.size.width - 10.0) {
        lx = _cursor.x - loupeW - offset;
    }
    if (ly + loupeH > self.bounds.size.height - 10.0) {
        ly = _cursor.y - loupeH - offset;
    }
    lx = fmax(10.0, round(lx));
    ly = fmax(10.0, round(ly));
    CGRect box = CGRectMake(lx, ly, loupeW, loupeH);

    CGContextSaveGState(ctx);
    NSBezierPath *cardPath = [NSBezierPath bezierPathWithRoundedRect:box xRadius:10 yRadius:10];
    CGContextSetShadowWithColor(ctx, CGSizeMake(0, 4), 14.0, [NSColor colorWithWhite:0 alpha:0.48].CGColor);
    [tuckColorFromHex(@"#0C1322", 0.94) setFill];
    [cardPath fill];
    CGContextSetShadowWithColor(ctx, CGSizeZero, 0, NULL);

    // Clip magnified pixels to top section
    CGContextSaveGState(ctx);
    NSBezierPath *clipCard = [NSBezierPath bezierPathWithRoundedRect:box xRadius:10 yRadius:10];
    [clipCard addClip];
    CGRect previewRect = CGRectMake(lx, ly, loupeW, imgH);
    CGContextClipToRect(ctx, previewRect);

    if (_screenImage && _pixelW > 0 && _pixelH > 0) {
        const int cols = 15;
        const int rows = 11;
        int centerPX = (int)round(_cursor.x * _backingScale);
        int centerPY = (int)round(_cursor.y * _backingScale);
        int rx0 = centerPX - cols / 2;
        int ry0 = centerPY - rows / 2;

        // Clamp crop safely
        int patchW = MIN(cols, (int)_pixelW);
        int patchH = MIN(rows, (int)_pixelH);
        int sx0 = MAX(0, MIN((int)_pixelW - patchW, rx0));
        int sy0 = MAX(0, MIN((int)_pixelH - patchH, ry0));
        CGImageRef patch = CGImageCreateWithImageInRect(_screenImage, CGRectMake(sx0, sy0, patchW, patchH));
        if (patch) {
            CGContextSaveGState(ctx);
            CGContextTranslateCTM(ctx, previewRect.origin.x, previewRect.origin.y + previewRect.size.height);
            CGContextScaleCTM(ctx, 1.0, -1.0);
            CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
            CGContextDrawImage(ctx, CGRectMake(0, 0, previewRect.size.width, previewRect.size.height), patch);
            CGContextRestoreGState(ctx);
            CGImageRelease(patch);
        }

        // Subtle pixel grid + cyan center pixel target box
        CGFloat cellW = previewRect.size.width / (CGFloat)cols;
        CGFloat cellH = previewRect.size.height / (CGFloat)rows;
        CGContextSetStrokeColorWithColor(ctx, [NSColor colorWithWhite:1.0 alpha:0.10].CGColor);
        CGContextSetLineWidth(ctx, 0.5);
        for (int c = 1; c < cols; c++) {
            CGFloat gx = previewRect.origin.x + c * cellW;
            CGContextMoveToPoint(ctx, gx, previewRect.origin.y);
            CGContextAddLineToPoint(ctx, gx, CGRectGetMaxY(previewRect));
        }
        for (int r = 1; r < rows; r++) {
            CGFloat gy = previewRect.origin.y + r * cellH;
            CGContextMoveToPoint(ctx, previewRect.origin.x, gy);
            CGContextAddLineToPoint(ctx, CGRectGetMaxX(previewRect), gy);
        }
        CGContextStrokePath(ctx);

        CGRect centerCell = CGRectMake(
            previewRect.origin.x + (cols / 2) * cellW,
            previewRect.origin.y + (rows / 2) * cellH,
            cellW, cellH
        );
        CGContextSetStrokeColorWithColor(ctx, tuckColorFromHex(@"#4CC9FF", 1.0).CGColor);
        CGContextSetLineWidth(ctx, 1.8);
        CGContextStrokeRect(ctx, centerCell);
    }
    CGContextRestoreGState(ctx);

    // Card outer border
    [tuckColorFromHex(@"#4CC9FF", 0.50) setStroke];
    cardPath.lineWidth = 1.0;
    [cardPath stroke];

    // Info footer: coords / size, swatch + HEX + RGB, shortcut hint
    uint8_t pr = 0, pg = 0, pb = 0;
    [self samplePixelAt:_cursor r:&pr g:&pg b:&pb];
    NSString *line1 = (_selectionRect.size.width >= 4 && _phase != TuckCapPhaseSelecting)
        ? [NSString stringWithFormat:@"%.0f × %.0f px", _selectionRect.size.width, _selectionRect.size.height]
        : [NSString stringWithFormat:@"POS  %.0f, %.0f", _cursor.x, _cursor.y];
    NSString *hexStr = [NSString stringWithFormat:@"#%02X%02X%02X  (%d,%d,%d)", pr, pg, pb, pr, pg, pb];
    NSString *hintStr = self.directPin ? @"松手直接贴图 · Esc/右键退出" : @"C 复制色值 · Esc/右键退出";

    CGFloat iy = ly + imgH + 6.0;
    NSDictionary *monoBold = @{
        NSFontAttributeName: [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: tuckColorFromHex(@"#F1F6FF", 1.0),
    };
    NSDictionary *monoSub = @{
        NSFontAttributeName: [NSFont monospacedSystemFontOfSize:9.5 weight:NSFontWeightMedium],
        NSForegroundColorAttributeName: tuckColorFromHex(@"#CBD5E1", 0.92),
    };
    NSDictionary *hintAttrs = @{
        NSFontAttributeName: [NSFont systemFontOfSize:9.5 weight:NSFontWeightMedium],
        NSForegroundColorAttributeName: tuckColorFromHex(@"#CBD5E1", 0.98),
    };

    [line1 drawAtPoint:NSMakePoint(lx + 9, iy) withAttributes:monoBold];
    // Color dot
    NSBezierPath *swDot = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(lx + 9, iy + 18, 10, 10) xRadius:3 yRadius:3];
    [[NSColor colorWithSRGBRed:pr/255.0 green:pg/255.0 blue:pb/255.0 alpha:1.0] setFill];
    [swDot fill];
    [[NSColor colorWithWhite:1.0 alpha:0.45] setStroke];
    swDot.lineWidth = 0.8;
    [swDot stroke];
    [hexStr drawAtPoint:NSMakePoint(lx + 23, iy + 16.5) withAttributes:monoSub];
    [hintStr drawAtPoint:NSMakePoint(lx + 9, iy + 34) withAttributes:hintAttrs];

    CGContextRestoreGState(ctx);
}

- (void)drawSizePillInContext:(CGContextRef)ctx forRect:(CGRect)r {
    (void)ctx;
    int pxW = (int)llround(r.size.width * _backingScale);
    int pxH = (int)llround(r.size.height * _backingScale);
    NSString *text = [NSString stringWithFormat:@"%.0f × %.0f pt (%d×%d px) · %@",
        r.size.width, r.size.height, pxW, pxH, _snapLabel ?: @"自由选区"];
    NSDictionary *attrs = @{
        NSFontAttributeName: [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: tuckColorFromHex(@"#F1F6FF", 1.0),
    };
    NSSize sz = [text sizeWithAttributes:attrs];
    CGFloat pw = sz.width + 18.0;
    CGFloat ph = 25.0;
    CGFloat px = r.origin.x;
    if (px + pw > self.bounds.size.width - 10.0) {
        px = self.bounds.size.width - pw - 10.0;
    }
    px = fmax(10.0, px);
    CGFloat py = r.origin.y - ph - 7.0;
    if (py < 8.0) {
        py = r.origin.y + 8.0;
    }
    NSRect pillRect = NSMakeRect(round(px), round(py), round(pw), ph);
    NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:pillRect xRadius:7 yRadius:7];
    [tuckColorFromHex(@"#0C1322", 0.90) setFill];
    [pill fill];
    [tuckColorFromHex(@"#4CC9FF", 0.50) setStroke];
    pill.lineWidth = 1.0;
    [pill stroke];
    [text drawAtPoint:NSMakePoint(pillRect.origin.x + 9.0, pillRect.origin.y + (ph - sz.height) * 0.5 - 0.5) withAttributes:attrs];
}

- (void)drawToastInContext:(CGContextRef)ctx text:(NSString *)text {
    (void)ctx;
    NSDictionary *attrs = @{
        NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: tuckColorFromHex(@"#F8FAFC", 1.0),
    };
    NSSize sz = [text sizeWithAttributes:attrs];
    CGFloat pw = sz.width + 26.0;
    CGFloat ph = 32.0;
    NSRect rect = NSMakeRect(round((self.bounds.size.width - pw) * 0.5), 42.0, round(pw), ph);
    NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:rect xRadius:10 yRadius:10];
    [tuckColorFromHex(@"#0D1526", 0.94) setFill];
    [pill fill];
    [tuckColorFromHex(@"#38D9A9", 0.65) setStroke];
    pill.lineWidth = 1.0;
    [pill stroke];
    [text drawAtPoint:NSMakePoint(rect.origin.x + 13.0, rect.origin.y + (ph - sz.height) * 0.5 - 0.5) withAttributes:attrs];
}
@end

// Global active overlay state (main-thread fields + atomic generation/cancellation tokens)
static TuckCaptureOverlayWindow *gActiveOverlayWin = nil;
static TuckCaptureOverlayView *gActiveOverlayView = nil;
static BOOL gCaptureStarting = NO;
static BOOL gActiveSessionDirectPin = NO;
static BOOL gActiveSessionDirectPinSwitched = NO;
static id gStartupLocalEscMonitor = nil;
static id gStartupGlobalEscMonitor = nil;
static uint64_t gActiveSessionGen = 0;
static uint64_t gActiveSessionCancelSnap = 0;
static atomic_bool gCaptureOverlayActive = false;
static atomic_uint_fast64_t gCaptureCancelGen = 0;
static atomic_uint_fast64_t gCaptureSessionSeq = 0;

void tuck_capture_overlay_close(void);

static BOOL tuckIsBareEscapeKeyEvent(NSEvent *event) {
    if (!event || event.type != NSEventTypeKeyDown || event.keyCode != 53) {
        return NO;
    }
    NSEventModifierFlags mods = event.modifierFlags &
        (NSEventModifierFlagCommand | NSEventModifierFlagControl |
         NSEventModifierFlagOption | NSEventModifierFlagShift);
    return mods == 0;
}

static void tuckRemoveStartupEscMonitors(void) {
    if (gStartupLocalEscMonitor) {
        [NSEvent removeMonitor:gStartupLocalEscMonitor];
        gStartupLocalEscMonitor = nil;
    }
    if (gStartupGlobalEscMonitor) {
        [NSEvent removeMonitor:gStartupGlobalEscMonitor];
        gStartupGlobalEscMonitor = nil;
    }
}

static NSEvent * _Nullable tuckHandleStartupLocalEscEvent(NSEvent *event) {
    if (gCaptureStarting && tuckIsBareEscapeKeyEvent(event)) {
        tuck_capture_overlay_close();
        return nil;
    }
    return event;
}

static void tuckInstallStartupEscMonitors(void) {
    tuckRemoveStartupEscMonitors();
    if (NSApp == nil) return;
    gStartupLocalEscMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown
                                                                    handler:^NSEvent * _Nullable(NSEvent *event) {
        return tuckHandleStartupLocalEscEvent(event);
    }];
    gStartupGlobalEscMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskKeyDown
                                                                      handler:^(NSEvent *event) {
        if (gCaptureStarting && tuckIsBareEscapeKeyEvent(event)) {
            tuck_capture_overlay_close();
        }
    }];
}

static BOOL tuckCleanupCancelledSessionIfNeeded(uint64_t cancelSnap) {
    if (!(gCaptureStarting || gActiveOverlayView != nil || gActiveOverlayWin != nil) ||
        gActiveSessionCancelSnap >= cancelSnap) {
        return NO;
    }
    gActiveSessionGen = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
    gCaptureStarting = NO;
    gActiveSessionDirectPin = NO;
    gActiveSessionDirectPinSwitched = NO;
    tuckRemoveStartupEscMonitors();
    TuckCaptureOverlayView *staleView = gActiveOverlayView;
    if (staleView != nil) {
        [staleView finishWithAction:@"cancel"];
    } else if (gActiveOverlayWin != nil) {
        TuckCaptureOverlayWindow *staleWin = gActiveOverlayWin;
        gActiveOverlayWin = nil;
        [staleWin orderOut:nil];
        staleWin.contentView = nil;
        [staleWin close];
        atomic_store(&gCaptureOverlayActive, false);
        [CATransaction flush];
    } else {
        atomic_store(&gCaptureOverlayActive, false);
    }
    return YES;
}

int32_t tuck_capture_overlay_start(
    int32_t direct_pin,
    int32_t is_dark,
    int32_t auto_snap,
    const char *default_tool,
    const char *default_color,
    int32_t default_stroke
) {
    @autoreleasepool {
        NSString *toolStr = (default_tool ? [NSString stringWithUTF8String:default_tool] : nil) ?: @"arrow";
        NSString *colorStr = (default_color ? [NSString stringWithUTF8String:default_color] : nil) ?: @"#FF5C72";
        // Capture cancel generation synchronously BEFORE dispatching to main queue so an immediate
        // tuck_capture_overlay_close() always cancels this queued start deterministically.
        uint64_t cancelSnap = atomic_load(&gCaptureCancelGen);

        dispatch_block_t startWork = ^{
            @autoreleasepool {
                @try {
                    if (atomic_load(&gCaptureCancelGen) != cancelSnap) {
                        return;
                    }
                    if (NSApp == nil) {
                        return;
                    }
                    // If an async close() already bumped gCaptureCancelGen ahead of the old session,
                    // finalize its cancellation right here so this newer start() opens a brand-new session.
                    tuckCleanupCancelledSessionIfNeeded(cancelSnap);
                    // Hold a strong local reference across handlePinHotkey / handleRegionHotkey so
                    // teardown inside finishWithAction: can never leave a dangling receiver.
                    TuckCaptureOverlayView *activeView = gActiveOverlayView;
                    if (activeView != nil) {
                        if (direct_pin != 0) {
                            [activeView handlePinHotkey];
                        } else {
                            [activeView handleRegionHotkey];
                        }
                        return;
                    }
                    if (gActiveOverlayWin != nil) {
                        return;
                    }
                    // If a capture is still starting asynchronously (SCKit frame in flight),
                    // upgrade/switch its pending directPin mode instead of dropping the F3 press.
                    if (gCaptureStarting) {
                        BOOL wantDirectPin = (direct_pin != 0);
                        if (gActiveSessionDirectPin != wantDirectPin) {
                            gActiveSessionDirectPin = wantDirectPin;
                            gActiveSessionDirectPinSwitched = YES;
                        }
                        return;
                    }
                    gCaptureStarting = YES;
                    gActiveSessionDirectPin = (direct_pin != 0);
                    gActiveSessionDirectPinSwitched = NO;
                    uint64_t sessionGen = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
                    gActiveSessionGen = sessionGen;
                    gActiveSessionCancelSnap = cancelSnap;
                    atomic_store(&gCaptureOverlayActive, true);
                    NSScreen *screen = tuckScreenUnderMouse();
                    if (!screen) {
                        gCaptureStarting = NO;
                        gActiveSessionDirectPin = NO;
                        gActiveSessionDirectPinSwitched = NO;
                        tuckRemoveStartupEscMonitors();
                        atomic_store(&gCaptureOverlayActive, false);
                        tuckPushCaptureEvent(@{@"action": @"error", @"message": @"未检测到可用显示器"});
                        return;
                    }
                    // Allow bare Esc to cancel the in-flight capture immediately while gCaptureStarting == YES;
                    // removed on every exit path (overlay open / failure / cancel) for 0 steady-state wakeups.
                    tuckInstallStartupEscMonitors();
                    // Extract all NSScreen properties on the main thread before dispatching background capture.
                    NSNumber *screenNum = screen.deviceDescription[@"NSScreenNumber"];
                    CGDirectDisplayID targetID = screenNum ? (CGDirectDisplayID)[screenNum unsignedIntValue] : CGMainDisplayID();
                    CGFloat initialScale = screen.backingScaleFactor > 0 ? screen.backingScaleFactor : 2.0;
                    NSRect sf = screen.frame;
                    CGRect cgRect = tuckScreenToCGRect(screen);

                    // Run window-snap enumeration concurrently with ScreenCaptureKit frame capture off the main thread.
                    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
                        @autoreleasepool {
                            __block NSArray<TuckSnapWinInfo *> *snapWins = @[];
                            dispatch_group_t grp = dispatch_group_create();
                            dispatch_group_async(grp, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
                                @autoreleasepool {
                                    snapWins = tuckCollectSnapWindowsForCGRect(cgRect, 0);
                                }
                            });
                            CGImageRef frozen = tuckCaptureScreenViaSCKit(targetID, initialScale, nil);
                            if (!frozen) {
                                frozen = tuckCaptureScreenViaCLI(cgRect);
                            }
                            dispatch_group_wait(grp, DISPATCH_TIME_FOREVER);
                            dispatch_async(dispatch_get_main_queue(), ^{
                                @autoreleasepool {
                                    @try {
                                        // Stale/cancelled callback: release image and return WITHOUT mutating
                                        // gCaptureStarting, monitors, or gCaptureOverlayActive of any newer session!
                                        if (atomic_load(&gCaptureCancelGen) != cancelSnap ||
                                            gActiveSessionGen != sessionGen ||
                                            NSApp == nil) {
                                            if (frozen) CGImageRelease(frozen);
                                            return;
                                        }
                                        gCaptureStarting = NO;
                                        tuckRemoveStartupEscMonitors();
                                        BOOL effectiveDirectPin = gActiveSessionDirectPin;
                                        BOOL switchedDuringStart = gActiveSessionDirectPinSwitched;
                                        gActiveSessionDirectPinSwitched = NO;
                                        if (!frozen) {
                                            gActiveSessionDirectPin = NO;
                                            atomic_store(&gCaptureOverlayActive, false);
                                            if (@available(macOS 10.15, *)) {
                                                if (!CGPreflightScreenCaptureAccess()) {
                                                    CGRequestScreenCaptureAccess();
                                                    tuckPushCaptureEvent(@{
                                                        @"action": @"error",
                                                        @"message": @"需要 macOS「屏幕录制」权限才能冻结画面，请在系统设置中授权 Tuck 后重试。",
                                                    });
                                                    return;
                                                }
                                            }
                                            tuckPushCaptureEvent(@{
                                                @"action": @"error",
                                                @"message": @"捕获屏幕画面失败，请检查屏幕录制权限。",
                                            });
                                            return;
                                        }

                                        CGFloat scale = initialScale;
                                        if (sf.size.width > 0 && CGImageGetWidth(frozen) > 0) {
                                            scale = (CGFloat)CGImageGetWidth(frozen) / sf.size.width;
                                        }
                                        TuckCaptureOverlayWindow *win = [[TuckCaptureOverlayWindow alloc]
                                            initWithContentRect:sf
                                                      styleMask:NSWindowStyleMaskBorderless
                                                        backing:NSBackingStoreBuffered
                                                          defer:NO];
                                        win.releasedWhenClosed = NO;
                                        win.colorSpace = [NSColorSpace sRGBColorSpace]; // 8-bit sRGB instead of 64-bit RGhA (cuts IOSurface in half)
                                        win.animationBehavior = NSWindowAnimationBehaviorNone;
                                        win.opaque = YES;
                                        win.backgroundColor = [NSColor blackColor];
                                        win.hasShadow = NO;
                                        win.level = NSScreenSaverWindowLevel; // Above menu bar, notch & Dock!
                                        win.collectionBehavior = (NSWindowCollectionBehaviorCanJoinAllSpaces |
                                                                  NSWindowCollectionBehaviorFullScreenAuxiliary |
                                                                  NSWindowCollectionBehaviorStationary);
                                        win.acceptsMouseMovedEvents = YES;
                                        win.ignoresMouseEvents = NO;

                                        NSRect localBounds = NSMakeRect(0, 0, sf.size.width, sf.size.height);
                                        NSView *container = [[NSView alloc] initWithFrame:localBounds];
                                        container.wantsLayer = YES;

                                        // GPU-composited frozen screenshot layer (never redrawn on CPU during pointer motion).
                                        NSView *bgView = [[NSView alloc] initWithFrame:localBounds];
                                        bgView.wantsLayer = YES;
                                        bgView.layer.contents = (__bridge id)frozen;
                                        bgView.layer.contentsGravity = kCAGravityResize;
                                        bgView.layer.magnificationFilter = kCAFilterNearest;
                                        [container addSubview:bgView];

                                        TuckCaptureOverlayView *view = [[TuckCaptureOverlayView alloc]
                                            initWithFrame:localBounds
                                              screenImage:frozen
                                             backingScale:scale
                                              snapWindows:snapWins];
                                        CGImageRelease(frozen);

                                        view.hostWindow = win;
                                        view.bgImageView = bgView;
                                        view.targetScreen = screen;
                                        view.directPin = effectiveDirectPin;
                                        view.isDark = (is_dark != 0);
                                        view.autoSnap = (auto_snap != 0);
                                        view.preferredTool = toolStr.length > 0 ? toolStr : @"arrow";
                                        view.colorHex = colorStr.length > 0 ? colorStr : @"#FF5C72";
                                        view.strokeIndex = (default_stroke >= 0 && default_stroke <= 2) ? default_stroke : 1;
                                        __weak TuckCaptureOverlayWindow *weakWin = win;
                                        view.onClosed = ^{
                                            if (gActiveOverlayWin == weakWin || gActiveSessionGen == sessionGen) {
                                                gActiveOverlayWin = nil;
                                                gActiveOverlayView = nil;
                                                gActiveSessionDirectPin = NO;
                                                gActiveSessionDirectPinSwitched = NO;
                                                atomic_store(&gCaptureOverlayActive, false);
                                            }
                                        };

                                        [container addSubview:view];
                                        win.contentView = container;
                                        gActiveOverlayWin = win;
                                        gActiveOverlayView = view;

                                        [NSApp activateIgnoringOtherApps:YES];
                                        [win makeKeyAndOrderFront:nil];
                                        [win orderFrontRegardless];
                                        [win makeFirstResponder:view];
                                        if (switchedDuringStart) {
                                            [view showToast:(effectiveDirectPin
                                                ? @"已切换为直接贴图（框选松手或单击窗口即贴图）"
                                                : @"已切换为区域截图与标注模式")];
                                        }
                                    } @catch (NSException *ex) {
                                        (void)ex;
                                        if (gActiveSessionGen == sessionGen) {
                                            gCaptureStarting = NO;
                                            gActiveSessionDirectPin = NO;
                                            gActiveSessionDirectPinSwitched = NO;
                                            tuckRemoveStartupEscMonitors();
                                            atomic_store(&gCaptureOverlayActive, false);
                                        }
                                    }
                                }
                            });
                        }
                    });
                } @catch (NSException *ex) {
                    (void)ex;
                    gCaptureStarting = NO;
                    gActiveSessionDirectPin = NO;
                    gActiveSessionDirectPinSwitched = NO;
                    tuckRemoveStartupEscMonitors();
                    atomic_store(&gCaptureOverlayActive, false);
                }
            }
        };

        if ([NSThread isMainThread]) {
            startWork();
        } else {
            dispatch_async(dispatch_get_main_queue(), startWork);
        }
        return 1;
    }
}

void tuck_capture_overlay_set_dark(int32_t is_dark) {
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                TuckCaptureOverlayView *activeView = gActiveOverlayView;
                if (activeView) {
                    [activeView setDarkMode:(is_dark != 0)];
                }
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    };
    if ([NSThread isMainThread]) work();
    else dispatch_async(dispatch_get_main_queue(), work);
}

void tuck_capture_overlay_close(void) {
    uint64_t myCancel = atomic_fetch_add(&gCaptureCancelGen, 1) + 1;
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                // If a newer start() already ran AFTER this close() was issued, never tear it down.
                if (gActiveSessionCancelSnap >= myCancel) {
                    return;
                }
                BOOL wasStarting = gCaptureStarting;
                gActiveSessionGen = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
                gCaptureStarting = NO;
                gActiveSessionDirectPin = NO;
                gActiveSessionDirectPinSwitched = NO;
                tuckRemoveStartupEscMonitors();
                TuckCaptureOverlayView *activeView = gActiveOverlayView;
                if (activeView) {
                    [activeView finishWithAction:@"cancel"];
                } else if (gActiveOverlayWin) {
                    TuckCaptureOverlayWindow *activeWin = gActiveOverlayWin;
                    gActiveOverlayWin = nil;
                    [activeWin orderOut:nil];
                    activeWin.contentView = nil;
                    [activeWin close];
                    atomic_store(&gCaptureOverlayActive, false);
                    [CATransaction flush];
                    if (wasStarting) {
                        tuckPushCaptureEvent(@{@"action": @"cancel"});
                    }
                } else {
                    atomic_store(&gCaptureOverlayActive, false);
                    if (wasStarting) {
                        tuckPushCaptureEvent(@{@"action": @"cancel"});
                    }
                }
            } @catch (NSException *ex) {
                (void)ex;
                gCaptureStarting = NO;
                gActiveSessionDirectPin = NO;
                gActiveSessionDirectPinSwitched = NO;
                tuckRemoveStartupEscMonitors();
                atomic_store(&gCaptureOverlayActive, false);
            }
        }
    };
    if ([NSThread isMainThread]) work();
    else dispatch_async(dispatch_get_main_queue(), work);
}

int32_t tuck_capture_overlay_is_active(void) {
    return atomic_load(&gCaptureOverlayActive) ? 1 : 0;
}

char *tuck_capture_overlay_poll_event_json(void) {
    @autoreleasepool {
        @try {
            tuckEnsureQueues();
            NSString *item = nil;
            [gCapturePinCond lock];
            @try {
                if (gCaptureEventQueue.count > 0) {
                    item = gCaptureEventQueue[0];
                    [gCaptureEventQueue removeObjectAtIndex:0];
                }
            } @finally {
                [gCapturePinCond unlock];
            }
            if (!item || !item.UTF8String) return NULL;
            return strdup(item.UTF8String);
        } @catch (NSException *ex) {
            (void)ex;
            return NULL;
        }
    }
}

// =========================================================================
// Native Floating Desktop Pin Windows (Snipaste-grade NSPanel)
// =========================================================================

@interface TuckPinPanel : NSPanel
@end
@implementation TuckPinPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

static NSMutableDictionary<NSString *, TuckPinPanel *> *gPinPanels = nil;

static void tuckEnsurePinMap(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gPinPanels = [NSMutableDictionary dictionary];
    });
}

@interface TuckPinActionBtn : NSView
@property (nonatomic, copy) NSString *kind; // zoom, opacity, copy, save, close
@property (nonatomic, copy) NSString *label;
@property (nonatomic, assign) BOOL isDark;
@property (nonatomic, assign) BOOL hovered;
@property (nonatomic, copy) void (^onClick)(void);
@end

@implementation TuckPinActionBtn {
    NSTrackingArea *_track;
}
- (BOOL)isFlipped { return YES; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_track) [self removeTrackingArea:_track];
    _track = [[NSTrackingArea alloc] initWithRect:self.bounds
                                          options:(NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect)
                                            owner:self userInfo:nil];
    [self addTrackingArea:_track];
}
- (void)mouseEntered:(NSEvent *)e { (void)e; self.hovered = YES; [self setNeedsDisplay:YES]; }
- (void)mouseExited:(NSEvent *)e { (void)e; self.hovered = NO; [self setNeedsDisplay:YES]; }
- (void)mouseDown:(NSEvent *)e { (void)e; if (self.onClick) self.onClick(); }
- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    CGRect b = self.bounds;
    if (self.hovered) {
        NSColor *hf = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.14] : [NSColor colorWithWhite:0.0 alpha:0.08];
        NSBezierPath *p = [NSBezierPath bezierPathWithRoundedRect:b xRadius:6 yRadius:6];
        [hf setFill];
        [p fill];
    }
    NSColor *fg = [self.kind isEqualToString:@"zoom"]
        ? (self.isDark ? tuckColorFromHex(@"#4CC9FF", 1.0) : tuckColorFromHex(@"#0284C7", 1.0))
        : (self.isDark ? tuckColorFromHex(@"#E2E8F0", 0.92) : tuckColorFromHex(@"#1E293B", 0.92));
    NSDictionary *attrs = @{
        NSFontAttributeName: [self.kind isEqualToString:@"zoom"]
            ? [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightSemibold]
            : [NSFont systemFontOfSize:11 weight:NSFontWeightMedium],
        NSForegroundColorAttributeName: fg,
    };
    NSString *txt = self.label ?: @"";
    NSSize sz = [txt sizeWithAttributes:attrs];
    [txt drawAtPoint:NSMakePoint((b.size.width - sz.width) * 0.5, (b.size.height - sz.height) * 0.5 - 0.5) withAttributes:attrs];
}
@end

@interface TuckPinContentView : NSView
@property (nonatomic, weak) TuckPinPanel *hostPanel;
@property (nonatomic, copy) NSString *pinID;
@property (nonatomic, copy) NSString *title;
@property (nonatomic, strong) NSData *pngData;
@property (nonatomic, strong) NSImage *image;
@property (nonatomic, assign) CGFloat baseW;
@property (nonatomic, assign) CGFloat baseH;
@property (nonatomic, assign) NSInteger scalePct;   // 25 .. 400
@property (nonatomic, assign) NSInteger opacityPct; // 20 .. 100
@property (nonatomic, assign) BOOL isDark;
@property (nonatomic, assign) BOOL hovered;
- (void)applyTransformAndSync:(BOOL)notifyGo;
- (void)syncTheme;
@end

@implementation TuckPinContentView {
    NSView *_hoverBar;
    TuckPinActionBtn *_zoomBtn;
    TuckPinActionBtn *_opBtn;
    TuckPinActionBtn *_copyBtn;
    TuckPinActionBtn *_saveBtn;
    TuckPinActionBtn *_closeBtn;
    NSTrackingArea *_track;
    NSPoint _dragMouseStart;
    NSPoint _dragWinOriginStart;
    BOOL _dragging;
    BOOL _closed;
    NSString *_badgeText;
    NSTimer *_badgeTimer;
}

- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstResponder { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { (void)event; return YES; }

- (instancetype)initWithFrame:(NSRect)frame pinID:(NSString *)pinID title:(NSString *)title pngData:(NSData *)pngData baseW:(CGFloat)baseW baseH:(CGFloat)baseH isDark:(BOOL)isDark {
    self = [super initWithFrame:frame];
    if (!self) return nil;
    _pinID = [pinID copy];
    _title = [title copy];
    _pngData = pngData;
    _image = [[NSImage alloc] initWithData:pngData];
    _baseW = fmax(40.0, baseW);
    _baseH = fmax(40.0, baseH);
    _scalePct = 100;
    _opacityPct = 100;
    _isDark = isDark;

    self.wantsLayer = YES;
    self.layer.cornerRadius = 8.0;
    self.layer.masksToBounds = YES;
    self.layer.borderWidth = 1.5;

    [self buildHoverBar];
    [self syncTheme];
    return self;
}

- (void)cleanupNonViewResources {
    if (_badgeTimer) {
        [_badgeTimer invalidate];
        _badgeTimer = nil;
    }
    _zoomBtn.onClick = nil;
    _opBtn.onClick = nil;
    _copyBtn.onClick = nil;
    _saveBtn.onClick = nil;
    _closeBtn.onClick = nil;
    self.image = nil;
    self.pngData = nil;
}

- (void)teardown {
    [self cleanupNonViewResources];
    if (_track) {
        [self removeTrackingArea:_track];
        _track = nil;
    }
}

- (void)dealloc {
    [self cleanupNonViewResources];
}

- (void)buildHoverBar {
    _hoverBar = [[NSView alloc] initWithFrame:NSMakeRect(0, 8, 206, 28)];
    _hoverBar.wantsLayer = YES;
    _hoverBar.layer.cornerRadius = 8.0;
    _hoverBar.layer.borderWidth = 1.0;
    _hoverBar.hidden = YES;
    [self addSubview:_hoverBar];

    __weak typeof(self) weakSelf = self;
    _zoomBtn = [[TuckPinActionBtn alloc] initWithFrame:NSMakeRect(4, 3, 44, 22)];
    _zoomBtn.kind = @"zoom";
    _zoomBtn.label = @"100%";
    _zoomBtn.toolTip = @"点击重置 100%（滚轮缩放 25%–400%）";
    _zoomBtn.onClick = ^{
        weakSelf.scalePct = 100;
        [weakSelf applyTransformAndSync:YES];
        [weakSelf flashBadge:@"100%"];
    };
    [_hoverBar addSubview:_zoomBtn];

    // 1px vertical separator between zoom percentage readout and action buttons
    NSView *sep = [[NSView alloc] initWithFrame:NSMakeRect(51, 6, 1, 16)];
    sep.wantsLayer = YES;
    sep.identifier = @"pin-sep";
    [_hoverBar addSubview:sep];

    _opBtn = [[TuckPinActionBtn alloc] initWithFrame:NSMakeRect(56, 3, 40, 22)];
    _opBtn.kind = @"opacity";
    _opBtn.label = @"透明";
    _opBtn.toolTip = @"点击切换 100% / 70% / 40%（⌥ + 滚轮 10% 步进）";
    _opBtn.onClick = ^{
        if (weakSelf.opacityPct > 85) weakSelf.opacityPct = 70;
        else if (weakSelf.opacityPct > 55) weakSelf.opacityPct = 40;
        else weakSelf.opacityPct = 100;
        [weakSelf applyTransformAndSync:YES];
        [weakSelf flashBadge:[NSString stringWithFormat:@"透明度 %ld%%", (long)weakSelf.opacityPct]];
    };
    [_hoverBar addSubview:_opBtn];

    _copyBtn = [[TuckPinActionBtn alloc] initWithFrame:NSMakeRect(98, 3, 38, 22)];
    _copyBtn.kind = @"copy";
    _copyBtn.label = @"复制";
    _copyBtn.toolTip = @"复制贴图 (⌘C)";
    _copyBtn.onClick = ^{ [weakSelf copyPinImage]; };
    [_hoverBar addSubview:_copyBtn];

    _saveBtn = [[TuckPinActionBtn alloc] initWithFrame:NSMakeRect(138, 3, 38, 22)];
    _saveBtn.kind = @"save";
    _saveBtn.label = @"保存";
    _saveBtn.toolTip = @"保存贴图 (⌘S)";
    _saveBtn.onClick = ^{ [weakSelf savePinImage]; };
    [_hoverBar addSubview:_saveBtn];

    _closeBtn = [[TuckPinActionBtn alloc] initWithFrame:NSMakeRect(178, 3, 22, 22)];
    _closeBtn.kind = @"close";
    _closeBtn.label = @"×";
    _closeBtn.toolTip = @"关闭贴图（双击或 Esc）";
    _closeBtn.onClick = ^{ [weakSelf closePin]; };
    [_hoverBar addSubview:_closeBtn];

    [self layoutHoverBar];
}

- (void)layoutHoverBar {
    CGFloat barW = _hoverBar.frame.size.width;
    CGFloat availW = fmax(20.0, self.bounds.size.width - 12.0);
    CGFloat bx = fmax(6.0, self.bounds.size.width - barW - 8.0);
    _hoverBar.frame = NSMakeRect(round(bx), 8.0, fmin(barW, availW), 28.0);
}

- (void)setFrameSize:(NSSize)newSize {
    [super setFrameSize:newSize];
    [self layoutHoverBar];
}

- (void)syncTheme {
    NSColor *barBg = self.isDark ? tuckColorFromHex(@"#11192B", 0.90) : tuckColorFromHex(@"#FFFFFF", 0.92);
    NSColor *barBorder = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.16] : [NSColor colorWithWhite:0.0 alpha:0.12];
    NSColor *sepColor = self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.18] : [NSColor colorWithWhite:0.0 alpha:0.14];
    _hoverBar.layer.backgroundColor = barBg.CGColor;
    _hoverBar.layer.borderColor = barBorder.CGColor;
    for (NSView *sub in _hoverBar.subviews) {
        if ([sub.identifier isEqualToString:@"pin-sep"]) {
            sub.layer.backgroundColor = sepColor.CGColor;
        }
    }

    NSColor *winBorder = self.hovered
        ? tuckColorFromHex(@"#4CC9FF", 0.90)
        : (self.isDark ? [NSColor colorWithWhite:1.0 alpha:0.22] : [NSColor colorWithWhite:0.0 alpha:0.16]);
    self.layer.borderColor = winBorder.CGColor;

    _zoomBtn.isDark = self.isDark; _zoomBtn.label = [NSString stringWithFormat:@"%ld%%", (long)self.scalePct]; [_zoomBtn setNeedsDisplay:YES];
    _opBtn.isDark = self.isDark; [_opBtn setNeedsDisplay:YES];
    _copyBtn.isDark = self.isDark; [_copyBtn setNeedsDisplay:YES];
    _saveBtn.isDark = self.isDark; [_saveBtn setNeedsDisplay:YES];
    _closeBtn.isDark = self.isDark; [_closeBtn setNeedsDisplay:YES];
    [self setNeedsDisplay:YES];
}

- (void)flashBadge:(NSString *)txt {
    _badgeText = txt;
    [_badgeTimer invalidate];
    __weak typeof(self) weakSelf = self;
    _badgeTimer = [NSTimer scheduledTimerWithTimeInterval:1.1 repeats:NO block:^(NSTimer * _Nonnull timer) {
        (void)timer;
        TuckPinContentView *strongSelf = weakSelf;
        if (!strongSelf) return;
        strongSelf->_badgeText = nil;
        [strongSelf setNeedsDisplay:YES];
    }];
    [self setNeedsDisplay:YES];
}

- (void)applyTransformAndSync:(BOOL)notifyGo {
    if (_scalePct < 25) _scalePct = 25;
    if (_scalePct > 400) _scalePct = 400;
    if (_opacityPct < 20) _opacityPct = 20;
    if (_opacityPct > 100) _opacityPct = 100;

    TuckPinPanel *panel = self.hostPanel;
    if (panel) {
        NSRect oldF = panel.frame;
        CGFloat newW = fmax(60.0, round(_baseW * ((CGFloat)_scalePct / 100.0)));
        CGFloat newH = fmax(44.0, round(_baseH * ((CGFloat)_scalePct / 100.0)));
        CGFloat cx = NSMidX(oldF);
        CGFloat cy = NSMidY(oldF);
        NSRect newF = NSMakeRect(round(cx - newW * 0.5), round(cy - newH * 0.5), newW, newH);
        [panel setFrame:newF display:YES animate:NO];
        panel.alphaValue = (CGFloat)_opacityPct / 100.0;
    }
    [self syncTheme];
    if (notifyGo) {
        tuckPushPinEvent(@{
            @"pin_id": self.pinID ?: @"",
            @"action": @"transform",
            @"scale_pct": @(self.scalePct),
            @"opacity_pct": @(self.opacityPct),
        });
    }
}

- (void)copyPinImage {
    if (self.pngData && self.pngData.length > 0) {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        [pb setData:self.pngData forType:NSPasteboardTypePNG];
    }
    [self flashBadge:@"已复制到剪贴板"];
    tuckPushPinEvent(@{@"pin_id": self.pinID ?: @"", @"action": @"copy"});
}

- (void)savePinImage {
    [self flashBadge:@"已保存截图"];
    tuckPushPinEvent(@{@"pin_id": self.pinID ?: @"", @"action": @"save"});
}

- (void)closePin {
    if (_closed) return;
    _closed = YES;
    NSString *pid = self.pinID ?: @"";
    TuckPinPanel *panel = self.hostPanel;
    tuckEnsurePinMap();
    if (pid.length > 0) {
        [gPinPanels removeObjectForKey:pid];
    }
    tuckPushPinEvent(@{@"pin_id": pid, @"action": @"close"});
    [self teardown];
    [panel orderOut:nil];
    panel.contentView = nil;
    [panel close];
    [CATransaction flush];
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_track) [self removeTrackingArea:_track];
    _track = [[NSTrackingArea alloc] initWithRect:self.bounds
                                          options:(NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect)
                                            owner:self userInfo:nil];
    [self addTrackingArea:_track];
}

- (void)mouseEntered:(NSEvent *)event {
    (void)event;
    self.hovered = YES;
    _hoverBar.hidden = NO;
    [self syncTheme];
}

- (void)mouseExited:(NSEvent *)event {
    (void)event;
    self.hovered = NO;
    _hoverBar.hidden = YES;
    [self syncTheme];
}

- (void)mouseDown:(NSEvent *)event {
    if (event.clickCount == 2) {
        [self closePin];
        return;
    }
    if (!self.hostPanel) return;
    _dragging = YES;
    _dragMouseStart = [NSEvent mouseLocation];
    _dragWinOriginStart = self.hostPanel.frame.origin;
}

- (void)mouseDragged:(NSEvent *)event {
    (void)event;
    if (!_dragging || !self.hostPanel) return;
    NSPoint now = [NSEvent mouseLocation];
    NSPoint nextOrigin = NSMakePoint(
        round(_dragWinOriginStart.x + (now.x - _dragMouseStart.x)),
        round(_dragWinOriginStart.y + (now.y - _dragMouseStart.y))
    );
    [self.hostPanel setFrameOrigin:nextOrigin];
}

- (void)mouseUp:(NSEvent *)event {
    (void)event;
    _dragging = NO;
}

- (void)scrollWheel:(NSEvent *)event {
    CGFloat dy = event.hasPreciseScrollingDeltas ? event.scrollingDeltaY : (event.scrollingDeltaY * 6.0);
    if (fabs(dy) < 0.2) return;
    NSEventModifierFlags mods = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
    if (mods & NSEventModifierFlagOption) {
        NSInteger step = (dy > 0) ? 10 : -10;
        self.opacityPct = MAX(20, MIN(100, self.opacityPct + step));
        [self applyTransformAndSync:YES];
        [self flashBadge:[NSString stringWithFormat:@"透明度 %ld%%", (long)self.opacityPct]];
    } else {
        NSInteger step = (dy > 0) ? 8 : -8;
        self.scalePct = MAX(25, MIN(400, self.scalePct + step));
        [self applyTransformAndSync:YES];
        [self flashBadge:[NSString stringWithFormat:@"%ld%%", (long)self.scalePct]];
    }
}

- (void)keyDown:(NSEvent *)event {
    unsigned short kc = event.keyCode;
    NSEventModifierFlags mods = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
    NSString *chars = [event.charactersIgnoringModifiers lowercaseString] ?: @"";
    if (kc == 53) {
        [self closePin];
        return;
    }
    if (mods & NSEventModifierFlagCommand) {
        if ([chars isEqualToString:@"c"]) { [self copyPinImage]; return; }
        if ([chars isEqualToString:@"s"]) { [self savePinImage]; return; }
        if ([chars isEqualToString:@"w"]) { [self closePin]; return; }
    }
}

- (NSMenu *)menuForEvent:(NSEvent *)event {
    (void)event;
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"贴图操作"];
    NSMenuItem *mCopy = [[NSMenuItem alloc] initWithTitle:@"复制图像 (⌘C)" action:@selector(onMenuCopy:) keyEquivalent:@""];
    mCopy.target = self;
    [menu addItem:mCopy];

    NSMenuItem *mSave = [[NSMenuItem alloc] initWithTitle:@"保存图像 (⌘S)" action:@selector(onMenuSave:) keyEquivalent:@""];
    mSave.target = self;
    [menu addItem:mSave];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *mResetScale = [[NSMenuItem alloc] initWithTitle:@"重置缩放 100%" action:@selector(onMenuResetScale:) keyEquivalent:@""];
    mResetScale.target = self;
    [menu addItem:mResetScale];

    NSMenuItem *mResetOp = [[NSMenuItem alloc] initWithTitle:@"重置透明度 100%" action:@selector(onMenuResetOpacity:) keyEquivalent:@""];
    mResetOp.target = self;
    [menu addItem:mResetOp];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *mClose = [[NSMenuItem alloc] initWithTitle:@"关闭贴图（双击）" action:@selector(onMenuClose:) keyEquivalent:@""];
    mClose.target = self;
    [menu addItem:mClose];
    return menu;
}

- (void)onMenuCopy:(id)sender { (void)sender; [self copyPinImage]; }
- (void)onMenuSave:(id)sender { (void)sender; [self savePinImage]; }
- (void)onMenuResetScale:(id)sender {
    (void)sender;
    self.scalePct = 100;
    [self applyTransformAndSync:YES];
    [self flashBadge:@"100%"];
}
- (void)onMenuResetOpacity:(id)sender {
    (void)sender;
    self.opacityPct = 100;
    [self applyTransformAndSync:YES];
    [self flashBadge:@"透明度 100%"];
}
- (void)onMenuClose:(id)sender { (void)sender; [self closePin]; }

- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    if (self.image) {
        [self.image drawInRect:self.bounds fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0 respectFlipped:YES hints:@{NSImageHintInterpolation: @(NSImageInterpolationHigh)}];
    }
    if (_badgeText.length > 0) {
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: [NSColor whiteColor],
        };
        NSSize sz = [_badgeText sizeWithAttributes:attrs];
        CGFloat pw = sz.width + 18.0;
        CGFloat ph = 24.0;
        NSRect r = NSMakeRect(round((self.bounds.size.width - pw) * 0.5), round(self.bounds.size.height - ph - 10.0), round(pw), ph);
        NSBezierPath *pill = [NSBezierPath bezierPathWithRoundedRect:r xRadius:7 yRadius:7];
        [tuckColorFromHex(@"#0C1322", 0.88) setFill];
        [pill fill];
        [_badgeText drawAtPoint:NSMakePoint(r.origin.x + 9.0, r.origin.y + (ph - sz.height) * 0.5 - 0.5) withAttributes:attrs];
    }
}
@end

int32_t tuck_pin_show(
    const char *pin_id,
    const char *title,
    const void *png_bytes,
    uint64_t png_len,
    int32_t logical_w,
    int32_t logical_h,
    double screen_x,
    double screen_y,
    int32_t has_origin,
    int32_t scale_pct,
    int32_t opacity_pct,
    int32_t is_dark
) {
    if (!pin_id || !png_bytes || png_len == 0 || png_len > (256ULL * 1024ULL * 1024ULL)) return 0;
    @autoreleasepool {
        @try {
            NSString *pid = [NSString stringWithUTF8String:pin_id];
            if (!pid || pid.length == 0) return 0;
            NSString *titleStr = (title ? [NSString stringWithUTF8String:title] : nil) ?: @"桌面贴图";
            NSData *data = [NSData dataWithBytes:png_bytes length:(NSUInteger)png_len];
            if (!data || data.length == 0) return 0;
            if (!isfinite(screen_x) || !isfinite(screen_y)) {
                has_origin = 0;
                screen_x = 0.0;
                screen_y = 0.0;
            }
            if (logical_w > 8192) logical_w = 8192;
            if (logical_h > 8192) logical_h = 8192;

            dispatch_block_t work = ^{
                @autoreleasepool {
                    @try {
                        if (NSApp == nil) return;
                        tuckEnsurePinMap();

                        TuckPinPanel *existing = gPinPanels[pid];
                        if (existing) {
                            if ([existing.contentView isKindOfClass:[TuckPinContentView class]]) {
                                TuckPinContentView *cv = (TuckPinContentView *)existing.contentView;
                                cv.scalePct = scale_pct;
                                cv.opacityPct = opacity_pct;
                                cv.isDark = (is_dark != 0);
                                [cv applyTransformAndSync:NO];
                            }
                            [existing orderFrontRegardless];
                            return;
                        }

                        CGFloat baseW = logical_w > 20 ? (CGFloat)logical_w : 320.0;
                        CGFloat baseH = logical_h > 20 ? (CGFloat)logical_h : 200.0;
                        NSInteger sc = (scale_pct >= 25 && scale_pct <= 400) ? scale_pct : 100;
                        NSInteger op = (opacity_pct >= 20 && opacity_pct <= 100) ? opacity_pct : 100;
                        CGFloat w = fmax(60.0, fmin(8192.0, round(baseW * (CGFloat)sc / 100.0)));
                        CGFloat h = fmax(44.0, fmin(8192.0, round(baseH * (CGFloat)sc / 100.0)));

                        NSScreen *screen = tuckScreenUnderMouse();
                        NSRect sf = screen ? screen.visibleFrame : NSMakeRect(100, 100, 1280, 800);
                        CGFloat ox = has_origin ? (CGFloat)screen_x : round(sf.origin.x + (sf.size.width - w) * 0.5);
                        CGFloat oy = has_origin ? (CGFloat)screen_y : round(sf.origin.y + (sf.size.height - h) * 0.5);

                        NSRect frame = NSMakeRect(ox, oy, w, h);
                        TuckPinPanel *panel = [[TuckPinPanel alloc]
                            initWithContentRect:frame
                                      styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                                        backing:NSBackingStoreBuffered
                                          defer:NO];
                        panel.releasedWhenClosed = NO;
                        panel.colorSpace = [NSColorSpace sRGBColorSpace];
                        panel.animationBehavior = NSWindowAnimationBehaviorNone;
                        panel.opaque = NO;
                        panel.backgroundColor = [NSColor clearColor];
                        panel.hasShadow = YES;
                        panel.level = NSFloatingWindowLevel;
                        panel.collectionBehavior = (NSWindowCollectionBehaviorCanJoinAllSpaces |
                                                    NSWindowCollectionBehaviorFullScreenAuxiliary);
                        panel.alphaValue = (CGFloat)op / 100.0;

                        TuckPinContentView *cv = [[TuckPinContentView alloc]
                            initWithFrame:NSMakeRect(0, 0, w, h)
                                    pinID:pid
                                    title:titleStr
                                  pngData:data
                                    baseW:baseW
                                    baseH:baseH
                                   isDark:(is_dark != 0)];
                        cv.hostPanel = panel;
                        cv.scalePct = sc;
                        cv.opacityPct = op;
                        panel.contentView = cv;

                        gPinPanels[pid] = panel;
                        [panel orderFrontRegardless];
                    } @catch (NSException *ex) {
                        (void)ex;
                    }
                }
            };

            if ([NSThread isMainThread]) work();
            else dispatch_async(dispatch_get_main_queue(), work);
            return 1;
        } @catch (NSException *ex) {
            (void)ex;
            return 0;
        }
    }
}

void tuck_pin_update(const char *pin_id, int32_t visible, int32_t scale_pct, int32_t opacity_pct, int32_t is_dark) {
    if (!pin_id) return;
    @autoreleasepool {
        NSString *pid = [NSString stringWithUTF8String:pin_id];
        if (!pid || pid.length == 0) return;
        dispatch_block_t work = ^{
            @autoreleasepool {
                @try {
                    tuckEnsurePinMap();
                    TuckPinPanel *panel = gPinPanels[pid];
                    if (!panel) return;
                    if ([panel.contentView isKindOfClass:[TuckPinContentView class]]) {
                        TuckPinContentView *cv = (TuckPinContentView *)panel.contentView;
                        cv.isDark = (is_dark != 0);
                        if (scale_pct >= 25 && scale_pct <= 400) cv.scalePct = scale_pct;
                        if (opacity_pct >= 20 && opacity_pct <= 100) cv.opacityPct = opacity_pct;
                        [cv applyTransformAndSync:NO];
                    }
                    if (visible) {
                        [panel orderFrontRegardless];
                    } else {
                        [panel orderOut:nil];
                    }
                } @catch (NSException *ex) {
                    (void)ex;
                }
            }
        };
        if ([NSThread isMainThread]) work();
        else dispatch_async(dispatch_get_main_queue(), work);
    }
}

void tuck_pin_set_all_dark(int32_t is_dark) {
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                tuckEnsurePinMap();
                for (TuckPinPanel *panel in gPinPanels.allValues) {
                    if ([panel.contentView isKindOfClass:[TuckPinContentView class]]) {
                        TuckPinContentView *cv = (TuckPinContentView *)panel.contentView;
                        cv.isDark = (is_dark != 0);
                        [cv syncTheme];
                    }
                }
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    };
    if ([NSThread isMainThread]) work();
    else dispatch_async(dispatch_get_main_queue(), work);
}

void tuck_pin_close(const char *pin_id) {
    if (!pin_id) return;
    @autoreleasepool {
        NSString *pid = [NSString stringWithUTF8String:pin_id];
        if (!pid || pid.length == 0) return;
        dispatch_block_t work = ^{
            @autoreleasepool {
                @try {
                    tuckEnsurePinMap();
                    TuckPinPanel *panel = gPinPanels[pid];
                    if (panel) {
                        [gPinPanels removeObjectForKey:pid];
                        if ([panel.contentView isKindOfClass:[TuckPinContentView class]]) {
                            [(TuckPinContentView *)panel.contentView teardown];
                        }
                        [panel orderOut:nil];
                        panel.contentView = nil;
                        [panel close];
                        [CATransaction flush];
                    }
                } @catch (NSException *ex) {
                    (void)ex;
                }
            }
        };
        if ([NSThread isMainThread]) work();
        else dispatch_async(dispatch_get_main_queue(), work);
    }
}

void tuck_pin_close_all(void) {
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                tuckEnsurePinMap();
                NSArray<TuckPinPanel *> *all = [gPinPanels.allValues copy];
                [gPinPanels removeAllObjects];
                for (TuckPinPanel *panel in all) {
                    if ([panel.contentView isKindOfClass:[TuckPinContentView class]]) {
                        [(TuckPinContentView *)panel.contentView teardown];
                    }
                    [panel orderOut:nil];
                    panel.contentView = nil;
                    [panel close];
                }
                if (all.count > 0) {
                    [CATransaction flush];
                }
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    };
    if ([NSThread isMainThread]) work();
    else dispatch_async(dispatch_get_main_queue(), work);
}

char *tuck_pin_poll_event_json(void) {
    @autoreleasepool {
        @try {
            tuckEnsureQueues();
            NSString *item = nil;
            [gCapturePinCond lock];
            @try {
                if (gPinEventQueue.count > 0) {
                    item = gPinEventQueue[0];
                    [gPinEventQueue removeObjectAtIndex:0];
                }
            } @finally {
                [gCapturePinCond unlock];
            }
            if (!item || !item.UTF8String) return NULL;
            return strdup(item.UTF8String);
        } @catch (NSException *ex) {
            (void)ex;
            return NULL;
        }
    }
}

// Off-screen isolated verification helper for regression & live AppKit tests:
// Drives the real production TuckCaptureOverlayWindow, TuckCaptureOverlayView,
// tuck_capture_overlay_start(), mouse/keyboard NSEvents, and gCaptureEventQueue without
// ever stealing focus, touching the display, or interfering with any other running app.
static CGImageRef tuckCreateSyntheticCaptureImage(size_t pxW, size_t pxH) CF_RETURNS_RETAINED {
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!cs) return NULL;
    CGContextRef ctx = CGBitmapContextCreate(
        NULL, pxW, pxH, 8, pxW * 4, cs,
        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
    );
    CGColorSpaceRelease(cs);
    if (!ctx) return NULL;
    CGContextSetRGBFillColor(ctx, 0.08, 0.14, 0.26, 1.0);
    CGContextFillRect(ctx, CGRectMake(0, 0, pxW, pxH));
    CGContextSetRGBFillColor(ctx, 0.30, 0.79, 1.00, 1.0);
    CGContextFillRect(ctx, CGRectMake(24, 24, pxW / 2.0, pxH / 2.0));
    CGImageRef img = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    return img;
}

static NSDictionary *tuckDrainSingleCaptureEventDict(void) {
    char *raw = tuck_capture_overlay_poll_event_json();
    if (!raw) return nil;
    NSData *d = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    if (!d) return nil;
    id obj = [NSJSONSerialization JSONObjectWithData:d options:0 error:nil];
    return [obj isKindOfClass:[NSDictionary class]] ? (NSDictionary *)obj : nil;
}

static void tuckDrainAllCaptureEventsAndRemoveTempFiles(void) {
    for (int i = 0; i < 64; i++) {
        NSDictionary *ev = tuckDrainSingleCaptureEventDict();
        if (!ev) break;
        NSString *p = ev[@"png_path"];
        if ([p isKindOfClass:[NSString class]] && p.length > 0) {
            [[NSFileManager defaultManager] removeItemAtPath:p error:nil];
        }
    }
}

static BOOL tuckVerifyPinEventPNGAndCleanup(NSDictionary *ev, int expectLogicalW, int expectLogicalH, int expectPixelW, int expectPixelH) {
    if (!ev) return NO;
    if (![ev[@"action"] isEqualToString:@"pin"]) return NO;
    int lw = [ev[@"logical_w"] intValue];
    int lh = [ev[@"logical_h"] intValue];
    int pw = [ev[@"pixel_w"] intValue];
    int ph = [ev[@"pixel_h"] intValue];
    NSString *p = [ev[@"png_path"] isKindOfClass:[NSString class]] ? ev[@"png_path"] : @"";
    NSData *png = (p.length > 0) ? [NSData dataWithContentsOfFile:p] : nil;
    if (p.length > 0) {
        [[NSFileManager defaultManager] removeItemAtPath:p error:nil];
    }
    if (!png || png.length < 32) return NO;
    const uint8_t *b = (const uint8_t *)png.bytes;
    BOOL validPNGHeader = (b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4E && b[3] == 0x47);
    return validPNGHeader && lw == expectLogicalW && lh == expectLogicalH && pw == expectPixelW && ph == expectPixelH;
}

static TuckCaptureOverlayView *tuckInstallIsolatedOverlay(CGImageRef img, BOOL directPin, TuckCaptureOverlayWindow **outWin) {
    NSRect frame = NSMakeRect(0, 0, 320, 200);
    TuckCaptureOverlayWindow *win = [[TuckCaptureOverlayWindow alloc]
        initWithContentRect:frame
                  styleMask:NSWindowStyleMaskBorderless
                    backing:NSBackingStoreBuffered
                      defer:NO];
    win.releasedWhenClosed = NO;
    NSRect bounds = NSMakeRect(0, 0, 320, 200);
    TuckCaptureOverlayView *view = [[TuckCaptureOverlayView alloc]
        initWithFrame:bounds
          screenImage:img
         backingScale:2.0
          snapWindows:@[]];
    view.hostWindow = win;
    view.directPin = directPin;
    view.isDark = YES;
    view.autoSnap = NO;
    uint64_t sessionGen = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
    gActiveSessionGen = sessionGen;
    gActiveSessionCancelSnap = atomic_load(&gCaptureCancelGen);
    gCaptureStarting = NO;
    gActiveSessionDirectPin = directPin;
    gActiveSessionDirectPinSwitched = NO;
    __weak TuckCaptureOverlayWindow *weakWin = win;
    view.onClosed = ^{
        if (gActiveOverlayWin == weakWin || gActiveSessionGen == sessionGen) {
            gActiveOverlayWin = nil;
            gActiveOverlayView = nil;
            gActiveSessionDirectPin = NO;
            gActiveSessionDirectPinSwitched = NO;
            atomic_store(&gCaptureOverlayActive, false);
        }
    };
    win.contentView = view;
    gActiveOverlayWin = win;
    gActiveOverlayView = view;
    atomic_store(&gCaptureOverlayActive, true);
    if (outWin) *outWin = win;
    return view;
}

static void tuckSimulateFlippedDrag(TuckCaptureOverlayView *view, TuckCaptureOverlayWindow *win, CGPoint p0, CGPoint p1) {
    // Convert flipped view coordinates (origin top-left) to NSWindow coordinates (origin bottom-left).
    CGFloat h = view.bounds.size.height;
    NSPoint w0 = NSMakePoint(p0.x, h - p0.y);
    NSPoint w1 = NSMakePoint(p1.x, h - p1.y);
    NSTimeInterval ts = [[NSProcessInfo processInfo] systemUptime];
    NSEvent *down = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown
                                       location:w0
                                  modifierFlags:0
                                      timestamp:ts
                                   windowNumber:win.windowNumber
                                        context:nil
                                    eventNumber:101
                                     clickCount:1
                                       pressure:1.0f];
    NSEvent *drag = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged
                                       location:w1
                                  modifierFlags:0
                                      timestamp:ts + 0.01
                                   windowNumber:win.windowNumber
                                        context:nil
                                    eventNumber:102
                                     clickCount:1
                                       pressure:1.0f];
    NSEvent *up = [NSEvent mouseEventWithType:NSEventTypeLeftMouseUp
                                     location:w1
                                modifierFlags:0
                                    timestamp:ts + 0.02
                                 windowNumber:win.windowNumber
                                      context:nil
                                  eventNumber:103
                                   clickCount:1
                                     pressure:0.0f];
    [view mouseDown:down];
    [view mouseDragged:drag];
    [view mouseUp:up];
}

char *tuck_capture_verify_f1_f3_transition_json(void) {
    __block char *outCStr = NULL;
    void (^runBlock)(void) = ^{
        @autoreleasepool {
            @try {
                if (NSApp == nil) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"NSApp not initialized\"}");
                    return;
                }
                if (gActiveOverlayWin != nil || gActiveOverlayView != nil || gCaptureStarting) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"capture overlay already active\"}");
                    return;
                }
                CGImageRef img = tuckCreateSyntheticCaptureImage(640, 400);
                if (!img) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"failed to create synthetic CGImage\"}");
                    return;
                }
                tuckDrainAllCaptureEventsAndRemoveTempFiles();

                // 1. F1 -> drag select (120x80 pt) -> press F3 via tuck_capture_overlay_start(1, ...) with NO
                //    external strong refs (only gActiveOverlayWin / gActiveOverlayView hold it) => Pin + zero UAF + clean dealloc!
                BOOL s1 = NO;
                BOOL s1Dealloc = NO;
                {
                    __weak TuckCaptureOverlayView *weakView = nil;
                    __weak TuckCaptureOverlayWindow *weakWin = nil;
                    BOOL stillOpenAfterDrag = NO;
                    @autoreleasepool {
                        TuckCaptureOverlayWindow *win = nil;
                        TuckCaptureOverlayView *view = tuckInstallIsolatedOverlay(img, NO, &win);
                        weakView = view;
                        weakWin = win;
                        tuckSimulateFlippedDrag(view, win, CGPointMake(40, 30), CGPointMake(160, 110));
                        stillOpenAfterDrag = (tuck_capture_overlay_is_active() != 0 && gActiveOverlayView == view);
                    }
                    // Outside the inner pool, ONLY globals own view & win (identical to production Carbon F3 path).
                    BOOL ownedOnlyByGlobals = (weakView != nil && weakWin != nil);
                    @autoreleasepool {
                        tuck_capture_overlay_start(1, 1, 0, "arrow", "#FF5C72", 1);
                    }
                    BOOL closedAfterF3 = (tuck_capture_overlay_is_active() == 0 && gActiveOverlayView == nil && gActiveOverlayWin == nil);
                    NSDictionary *ev = tuckDrainSingleCaptureEventDict();
                    s1 = stillOpenAfterDrag && ownedOnlyByGlobals && closedAfterF3 && tuckVerifyPinEventPNGAndCleanup(ev, 120, 80, 240, 160);
                    s1Dealloc = s1 && (weakView == nil) && (weakWin == nil);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();
                }

                // 2. F1 -> BEFORE selecting, press F3 => upgrades live overlay to directPin=YES -> drag release pins immediately!
                BOOL s2 = NO;
                {
                    TuckCaptureOverlayWindow *win = nil;
                    TuckCaptureOverlayView *view = tuckInstallIsolatedOverlay(img, NO, &win);
                    tuck_capture_overlay_start(1, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL upgradedInPlace = (tuck_capture_overlay_is_active() != 0 && gActiveOverlayView == view && view.directPin);
                    tuckSimulateFlippedDrag(view, win, CGPointMake(50, 40), CGPointMake(140, 100));
                    BOOL closedAfterRelease = (tuck_capture_overlay_is_active() == 0 && gActiveOverlayView == nil);
                    NSDictionary *ev = tuckDrainSingleCaptureEventDict();
                    s2 = upgradedInPlace && closedAfterRelease && tuckVerifyPinEventPNGAndCleanup(ev, 90, 60, 180, 120);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();
                }

                // 3. F1 async startup in-flight (gCaptureStarting=YES) -> press F3 => pending directPin upgraded to YES;
                //    then press F1 => symmetrically downgraded to NO.
                BOOL s3 = NO;
                {
                    gCaptureStarting = YES;
                    gActiveSessionDirectPin = NO;
                    gActiveSessionDirectPinSwitched = NO;
                    atomic_store(&gCaptureOverlayActive, true);
                    tuck_capture_overlay_start(1, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL upgradedPending = (gCaptureStarting && gActiveSessionDirectPin && gActiveSessionDirectPinSwitched);
                    tuck_capture_overlay_start(0, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL downgradedPending = (gCaptureStarting && !gActiveSessionDirectPin && gActiveSessionDirectPinSwitched);
                    gCaptureStarting = NO;
                    gActiveSessionDirectPin = NO;
                    gActiveSessionDirectPinSwitched = NO;
                    atomic_store(&gCaptureOverlayActive, false);
                    s3 = upgradedPending && downgradedPending;
                }

                // 4. F1 -> drag select (100x70 pt) -> direct AppKit keyDown: F3 (keyCode=99 + NSEventModifierFlagFunction) => Pin!
                BOOL s4 = NO;
                {
                    TuckCaptureOverlayWindow *win = nil;
                    TuckCaptureOverlayView *view = tuckInstallIsolatedOverlay(img, NO, &win);
                    tuckSimulateFlippedDrag(view, win, CGPointMake(30, 20), CGPointMake(130, 90));
                    NSTimeInterval ts = [[NSProcessInfo processInfo] systemUptime];
                    NSEvent *f3Ev = [NSEvent keyEventWithType:NSEventTypeKeyDown
                                                     location:NSZeroPoint
                                                modifierFlags:NSEventModifierFlagFunction
                                                    timestamp:ts
                                                 windowNumber:win.windowNumber
                                                      context:nil
                                                   characters:@""
                                  charactersIgnoringModifiers:@""
                                                    isARepeat:NO
                                                      keyCode:99];
                    [view keyDown:f3Ev];
                    BOOL closedAfterKey = (tuck_capture_overlay_is_active() == 0 && gActiveOverlayView == nil);
                    NSDictionary *ev = tuckDrainSingleCaptureEventDict();
                    s4 = closedAfterKey && tuckVerifyPinEventPNGAndCleanup(ev, 100, 70, 200, 140);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();
                }

                // 5. F3 -> BEFORE selecting, press F1 => downgrades to directPin=NO -> drag release stays in annotation mode!
                BOOL s5 = NO;
                {
                    TuckCaptureOverlayWindow *win = nil;
                    TuckCaptureOverlayView *view = tuckInstallIsolatedOverlay(img, YES, &win);
                    tuck_capture_overlay_start(0, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL downgraded = (!view.directPin && tuck_capture_overlay_is_active() != 0);
                    tuckSimulateFlippedDrag(view, win, CGPointMake(40, 40), CGPointMake(120, 90));
                    BOOL stayedInAnnotateMode = (tuck_capture_overlay_is_active() != 0 && gActiveOverlayView == view);
                    tuck_capture_overlay_close();
                    BOOL cleanClosed = (tuck_capture_overlay_is_active() == 0 && gActiveOverlayView == nil);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();
                    s5 = downgraded && stayedInAnnotateMode && cleanClosed;
                }

                // 6. F1 -> drag select (120x80 pt) -> begin drawing rect annotation -> press F3 mid-draw => commits & Pins!
                BOOL s6 = NO;
                {
                    TuckCaptureOverlayWindow *win = nil;
                    TuckCaptureOverlayView *view = tuckInstallIsolatedOverlay(img, NO, &win);
                    tuckSimulateFlippedDrag(view, win, CGPointMake(40, 30), CGPointMake(160, 110));
                    view.activeTool = @"rect";
                    CGFloat h = view.bounds.size.height;
                    NSTimeInterval ts = [[NSProcessInfo processInfo] systemUptime];
                    NSEvent *down = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown
                                                       location:NSMakePoint(60, h - 50)
                                                  modifierFlags:0
                                                      timestamp:ts
                                                   windowNumber:win.windowNumber
                                                        context:nil
                                                    eventNumber:201
                                                     clickCount:1
                                                       pressure:1.0f];
                    NSEvent *drag = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDragged
                                                       location:NSMakePoint(130, h - 90)
                                                  modifierFlags:0
                                                      timestamp:ts + 0.01
                                                   windowNumber:win.windowNumber
                                                        context:nil
                                                    eventNumber:202
                                                     clickCount:1
                                                       pressure:1.0f];
                    [view mouseDown:down];
                    [view mouseDragged:drag];
                    tuck_capture_overlay_start(1, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL closedAfterDrawF3 = (tuck_capture_overlay_is_active() == 0 && gActiveOverlayView == nil);
                    NSDictionary *ev = tuckDrainSingleCaptureEventDict();
                    s6 = closedAfterDrawF3 && tuckVerifyPinEventPNGAndCleanup(ev, 120, 80, 240, 160);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();
                }

                // 7. P1-2 regression: Startup F1 -> F3 -> bare Esc/close cancels in-flight startup cleanly,
                //    removes Esc monitors, rejects stale old callback, and allows a fresh F1 session in region mode!
                BOOL s7 = NO;
                {
                    uint64_t cancelSnap1 = atomic_load(&gCaptureCancelGen);
                    uint64_t sessionGen1 = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
                    gCaptureStarting = YES;
                    gActiveSessionDirectPin = NO;
                    gActiveSessionDirectPinSwitched = NO;
                    gActiveSessionGen = sessionGen1;
                    gActiveSessionCancelSnap = cancelSnap1;
                    atomic_store(&gCaptureOverlayActive, true);
                    tuckInstallStartupEscMonitors();
                    BOOL monitorsInstalled = (gStartupLocalEscMonitor != nil && gStartupGlobalEscMonitor != nil);

                    // F3 during in-flight F1 startup upgrades pending directPin=YES
                    tuck_capture_overlay_start(1, 1, 0, "arrow", "#FF5C72", 1);
                    BOOL switchedToF3 = (gCaptureStarting && gActiveSessionDirectPin && gActiveSessionDirectPinSwitched);

                    // Verify bare Esc classifier ignores Cmd+Esc and accepts bare Esc
                    NSTimeInterval ts = [[NSProcessInfo processInfo] systemUptime];
                    NSEvent *cmdEsc = [NSEvent keyEventWithType:NSEventTypeKeyDown
                                                       location:NSZeroPoint
                                                  modifierFlags:NSEventModifierFlagCommand
                                                      timestamp:ts
                                                   windowNumber:0
                                                        context:nil
                                                     characters:@"\x1b"
                                    charactersIgnoringModifiers:@"\x1b"
                                                      isARepeat:NO
                                                        keyCode:53];
                    NSEvent *bareEsc = [NSEvent keyEventWithType:NSEventTypeKeyDown
                                                        location:NSZeroPoint
                                                   modifierFlags:0
                                                       timestamp:ts + 0.01
                                                    windowNumber:0
                                                         context:nil
                                                      characters:@"\x1b"
                                     charactersIgnoringModifiers:@"\x1b"
                                                       isARepeat:NO
                                                         keyCode:53];
                    // Production local Esc handler ignores Cmd+Esc (passes event through, keeps starting)
                    // and consumes bare Esc (returns nil, invokes tuck_capture_overlay_close()).
                    NSEvent *cmdRes = tuckHandleStartupLocalEscEvent(cmdEsc);
                    BOOL cmdIgnored = (cmdRes == cmdEsc && gCaptureStarting && gStartupLocalEscMonitor != nil);
                    NSEvent *bareRes = tuckHandleStartupLocalEscEvent(bareEsc);
                    BOOL escFilterOK = cmdIgnored && (bareRes == nil);
                    BOOL cancelledCleanly = (!gCaptureStarting &&
                                             !gActiveSessionDirectPin &&
                                             !gActiveSessionDirectPinSwitched &&
                                             gStartupLocalEscMonitor == nil &&
                                             gStartupGlobalEscMonitor == nil &&
                                             tuck_capture_overlay_is_active() == 0);
                    NSDictionary *cancelEv = tuckDrainSingleCaptureEventDict();
                    BOOL cancelEventEmitted = (cancelEv != nil && [cancelEv[@"action"] isEqualToString:@"cancel"]);
                    BOOL staleOldCallbackRejected = (atomic_load(&gCaptureCancelGen) != cancelSnap1 &&
                                                     gActiveSessionGen != sessionGen1);

                    // Fresh F1 after Esc cancel starts a brand-new region session (directPin=NO, NOT polluted by old F3)
                    TuckCaptureOverlayWindow *win2 = nil;
                    TuckCaptureOverlayView *view2 = tuckInstallIsolatedOverlay(img, NO, &win2);
                    BOOL freshSessionGen = (gActiveSessionGen != sessionGen1 && !view2.directPin);
                    tuckSimulateFlippedDrag(view2, win2, CGPointMake(30, 30), CGPointMake(120, 90));
                    BOOL stayedInRegionMode = (tuck_capture_overlay_is_active() != 0 && gActiveOverlayView == view2);
                    tuck_capture_overlay_close();
                    BOOL finalClosed = (tuck_capture_overlay_is_active() == 0 &&
                                        gActiveOverlayView == nil &&
                                        gStartupLocalEscMonitor == nil &&
                                        gStartupGlobalEscMonitor == nil);
                    tuckDrainAllCaptureEventsAndRemoveTempFiles();

                    s7 = monitorsInstalled && switchedToF3 && escFilterOK && cancelledCleanly &&
                         cancelEventEmitted && staleOldCallbackRejected && freshSessionGen &&
                         stayedInRegionMode && finalClosed;
                }

                // 8. Cross-thread cancel-before-main-work race: if gCaptureCancelGen jumped ahead of
                //    gActiveSessionCancelSnap while gCaptureStarting==YES, a newer start() clears the
                //    stale startup instead of modifying the cancelled session.
                BOOL s8 = NO;
                {
                    uint64_t snapOld = atomic_load(&gCaptureCancelGen);
                    uint64_t genOld = atomic_fetch_add(&gCaptureSessionSeq, 1) + 1;
                    gCaptureStarting = YES;
                    gActiveSessionDirectPin = YES;
                    gActiveSessionDirectPinSwitched = YES;
                    gActiveSessionGen = genOld;
                    gActiveSessionCancelSnap = snapOld;
                    atomic_store(&gCaptureOverlayActive, true);
                    tuckInstallStartupEscMonitors();
                    // Simulate background thread incrementing gCaptureCancelGen before main-queue close runs
                    uint64_t myCancel = atomic_fetch_add(&gCaptureCancelGen, 1) + 1;
                    BOOL cleared = tuckCleanupCancelledSessionIfNeeded(myCancel);
                    s8 = cleared && !gCaptureStarting && !gActiveSessionDirectPin &&
                         gStartupLocalEscMonitor == nil && gStartupGlobalEscMonitor == nil &&
                         gActiveSessionGen != genOld && tuck_capture_overlay_is_active() == 0;
                }

                CGImageRelease(img);
                BOOL allOK = s1 && s1Dealloc && s2 && s3 && s4 && s5 && s6 && s7 && s8;
                NSDictionary *report = @{
                    @"ok": [NSNumber numberWithBool:allOK],
                    @"f1_selected_then_f3_global_hotkey": [NSNumber numberWithBool:s1],
                    @"f1_selected_then_f3_no_uaf_and_dealloc": [NSNumber numberWithBool:s1Dealloc],
                    @"f1_selecting_then_f3_upgrades_direct_pin": [NSNumber numberWithBool:s2],
                    @"f1_starting_inflight_then_f3_upgrades_pending": [NSNumber numberWithBool:s3],
                    @"f1_selected_then_f3_keydown_fallback": [NSNumber numberWithBool:s4],
                    @"f3_selecting_then_f1_downgrades_region": [NSNumber numberWithBool:s5],
                    @"f1_drawing_then_f3_commits_and_pins": [NSNumber numberWithBool:s6],
                    @"f1_starting_f3_esc_cancel_then_fresh_f1": [NSNumber numberWithBool:s7],
                    @"startup_cancel_before_main_work_clears_stale": [NSNumber numberWithBool:s8],
                };
                NSData *jsonData = [NSJSONSerialization dataWithJSONObject:report options:0 error:nil];
                if (!jsonData) {
                    outCStr = strdup("{\"ok\":false,\"error\":\"json encode failed\"}");
                    return;
                }
                NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
                outCStr = (jsonStr && jsonStr.UTF8String) ? strdup(jsonStr.UTF8String) : strdup("{\"ok\":false}");
            } @catch (NSException *ex) {
                (void)ex;
                gCaptureStarting = NO;
                gActiveSessionDirectPin = NO;
                gActiveSessionDirectPinSwitched = NO;
                tuckRemoveStartupEscMonitors();
                gActiveOverlayView = nil;
                gActiveOverlayWin = nil;
                atomic_store(&gCaptureOverlayActive, false);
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
