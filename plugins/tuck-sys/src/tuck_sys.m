#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>

#include <dlfcn.h>
#include <math.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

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
        CFDictionaryRef desc = IOPSGetPowerSourceDescription(blob, ps);
        if (!desc) {
            continue;
        }
        CFStringRef state = CFDictionaryGetValue(desc, CFSTR(kIOPSPowerSourceStateKey));
        if (state && CFEqual(state, CFSTR(kIOPSBatteryPowerValue))) {
            *on_ac = 0;
        } else if (state && CFEqual(state, CFSTR(kIOPSACPowerValue))) {
            *on_ac = 1;
        }
        CFNumberRef curCap = CFDictionaryGetValue(desc, CFSTR(kIOPSCurrentCapacityKey));
        CFNumberRef maxCap = CFDictionaryGetValue(desc, CFSTR(kIOPSMaxCapacityKey));
        if (curCap && maxCap) {
            int cur = 0, maxVal = 0;
            CFNumberGetValue(curCap, kCFNumberIntType, &cur);
            CFNumberGetValue(maxCap, kCFNumberIntType, &maxVal);
            if (maxVal > 0) {
                *has_battery = 1;
                int pct = (cur * 100) / maxVal;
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
// 2. MenuBar Organizer (Dual NSStatusItem + Live Real Pixel & AX Capture + Cmd-Drag)
// =========================================================================

typedef CGImageRef (*tuck_CGWindowListCreateImageFn)(CGRect, CGWindowListOption, CGWindowID, CGWindowImageOption);

static tuck_CGWindowListCreateImageFn tuckGetCGWindowListCreateImage(void) {
    static tuck_CGWindowListCreateImageFn fn = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        void *handle = dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_LAZY);
        if (handle) {
            fn = (tuck_CGWindowListCreateImageFn)dlsym(handle, "CGWindowListCreateImage");
        }
    });
    return fn;
}

static atomic_uint_fast64_t gTuckMenuBarTriggerSeq = 0;
static NSMutableDictionary<NSString *, NSString *> *gTuckIconPixelCache = nil;

@interface TuckMenuBarButtonTarget : NSObject
- (void)onSeparatorClick:(id)sender;
@end

@implementation TuckMenuBarButtonTarget
- (void)onSeparatorClick:(id)sender {
    (void)sender;
    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
}
@end

static NSStatusItem *gTuckSeparatorItem = nil;
static NSStatusItem *gTuckSpacerItem = nil;
static TuckMenuBarButtonTarget *gTuckSeparatorTarget = nil;
static id gTuckHoverMonitor = nil;
static id gTuckScrollMonitor = nil;
static NSDate *gTuckLastTriggerAt = nil;

static NSString *tuckSeparatorTitle(const char *style, int32_t collapsed) {
    if (style && strcmp(style, "dots") == 0) {
        return collapsed ? @"•••" : @"•";
    }
    if (style && strcmp(style, "whale") == 0) {
        return collapsed ? @"⋖" : @"⋗";
    }
    return collapsed ? @"‹" : @"›";
}

static void tuckClearMonitors(void) {
    if (gTuckHoverMonitor != nil) {
        [NSEvent removeMonitor:gTuckHoverMonitor];
        gTuckHoverMonitor = nil;
    }
    if (gTuckScrollMonitor != nil) {
        [NSEvent removeMonitor:gTuckScrollMonitor];
        gTuckScrollMonitor = nil;
    }
}

static void tuckInstallTriggerMonitors(NSString *trigger) {
    tuckClearMonitors();
    if ([trigger isEqualToString:@"hover"]) {
        gTuckHoverMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *ev) {
            (void)ev;
            if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
                return;
            }
            NSRect winFrame = gTuckSeparatorItem.button.window.frame;
            NSPoint loc = [NSEvent mouseLocation];
            if (NSPointInRect(loc, NSInsetRect(winFrame, -4, -2))) {
                NSDate *now = [NSDate date];
                if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.65) {
                    gTuckLastTriggerAt = now;
                    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
                }
            }
        }];
    } else if ([trigger isEqualToString:@"scroll"]) {
        gTuckScrollMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^(NSEvent *ev) {
            if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
                return;
            }
            NSRect winFrame = gTuckSeparatorItem.button.window.frame;
            NSPoint loc = [NSEvent mouseLocation];
            if (NSPointInRect(loc, NSInsetRect(winFrame, -16, -4)) && fabs(ev.scrollingDeltaY) > 1.0) {
                NSDate *now = [NSDate date];
                if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.5) {
                    gTuckLastTriggerAt = now;
                    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
                }
            }
        }];
    }
}

uint64_t tuck_menubar_trigger_seq(void) {
    return (uint64_t)atomic_load(&gTuckMenuBarTriggerSeq);
}

void tuck_menubar_set_controller(int32_t enabled, int32_t collapsed, const char *style, const char *trigger) {
    NSString *styleStr = style ? [NSString stringWithUTF8String:style] : @"chevron";
    NSString *triggerStr = trigger ? [NSString stringWithUTF8String:trigger] : @"click";

    dispatch_block_t work = ^{
        if (NSApp == nil) {
            return;
        }
        NSStatusBar *bar = [NSStatusBar systemStatusBar];
        if (!enabled) {
            tuckClearMonitors();
            if (gTuckSpacerItem != nil) {
                [bar removeStatusItem:gTuckSpacerItem];
                gTuckSpacerItem = nil;
            }
            if (gTuckSeparatorItem != nil) {
                [bar removeStatusItem:gTuckSeparatorItem];
                gTuckSeparatorItem = nil;
            }
            return;
        }

        if (gTuckSeparatorTarget == nil) {
            gTuckSeparatorTarget = [[TuckMenuBarButtonTarget alloc] init];
        }
        if (gTuckSeparatorItem == nil) {
            gTuckSeparatorItem = [bar statusItemWithLength:NSVariableStatusItemLength];
            gTuckSeparatorItem.autosaveName = @"dev.grinzero.tuck.menubar.separator";
            gTuckSeparatorItem.button.target = gTuckSeparatorTarget;
            gTuckSeparatorItem.button.action = @selector(onSeparatorClick:);
            gTuckSeparatorItem.button.toolTip = @"Tuck 顶栏收纳（点击展开/收起隐藏图标）";
        }
        if (gTuckSpacerItem == nil) {
            gTuckSpacerItem = [bar statusItemWithLength:0.0];
            gTuckSpacerItem.autosaveName = @"dev.grinzero.tuck.menubar.spacer";
            gTuckSpacerItem.button.title = @"";
        }

        gTuckSeparatorItem.button.title = tuckSeparatorTitle(styleStr.UTF8String, collapsed);
        gTuckSeparatorItem.button.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        gTuckSpacerItem.length = collapsed ? 10000.0 : 0.0;
        tuckInstallTriggerMonitors(triggerStr);
    };

    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_async(dispatch_get_main_queue(), work);
    }
}

static NSString *tuckIconCacheDir(void) {
    static NSString *dir = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        NSArray<NSString *> *caches = NSSearchPathForDirectoriesInDomains(NSCachesDirectory, NSUserDomainMask, YES);
        NSString *base = caches.firstObject ?: NSTemporaryDirectory();
        dir = [base stringByAppendingPathComponent:@"dev.grinzero.tuck/menubar-icons"];
        [[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:nil];
    });
    return dir;
}

static NSString *tuckIconCacheFileForKey(NSString *cacheKey) {
    if (cacheKey.length == 0) return nil;
    NSCharacterSet *allowed = [NSCharacterSet characterSetWithCharactersInString:@"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"];
    NSMutableString *safe = [NSMutableString stringWithCapacity:cacheKey.length];
    for (NSUInteger i = 0; i < cacheKey.length; i++) {
        unichar c = [cacheKey characterAtIndex:i];
        if ([allowed characterIsMember:c]) {
            [safe appendFormat:@"%C", c];
        } else {
            [safe appendString:@"_"];
        }
    }
    if (safe.length > 96) {
        [safe deleteCharactersInRange:NSMakeRange(96, safe.length - 96)];
    }
    return [tuckIconCacheDir() stringByAppendingPathComponent:[safe stringByAppendingString:@".png"]];
}

static NSString *tuckLoadCachedIconPNG(NSString *cacheKey) {
    if (cacheKey.length == 0) return @"";
    NSString *mem = gTuckIconPixelCache[cacheKey];
    if (mem.length > 0) return mem;
    NSString *path = tuckIconCacheFileForKey(cacheKey);
    if (!path) return @"";
    NSData *data = [NSData dataWithContentsOfFile:path];
    if (!data || data.length == 0) return @"";
    NSString *b64 = [data base64EncodedStringWithOptions:0] ?: @"";
    if (b64.length > 0) {
        gTuckIconPixelCache[cacheKey] = b64;
    }
    return b64;
}

static void tuckSaveCachedIconPNG(NSString *cacheKey, NSData *pngData, NSString *b64) {
    if (cacheKey.length == 0 || b64.length == 0) return;
    gTuckIconPixelCache[cacheKey] = b64;
    NSString *path = tuckIconCacheFileForKey(cacheKey);
    if (path && pngData && pngData.length > 0) {
        [pngData writeToFile:path atomically:YES];
    }
}

static BOOL tuckCGImageHasVisibleAlpha(CGImageRef cg) {
    if (!cg) return NO;
    size_t w = CGImageGetWidth(cg);
    size_t h = CGImageGetHeight(cg);
    if (w < 4 || h < 4) return NO;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cg];
    if (!rep || !rep.bitmapData || rep.samplesPerPixel < 4) return YES;
    const uint8_t *px = rep.bitmapData;
    NSInteger bpr = rep.bytesPerRow;
    NSInteger spp = rep.samplesPerPixel;
    size_t nonZero = 0;
    for (size_t y = 0; y < h; y++) {
        const uint8_t *row = px + (size_t)y * (size_t)bpr;
        for (size_t x = 0; x < w; x++) {
            if (row[x * (size_t)spp + 3] > 12) {
                nonZero++;
                if (nonZero >= 10) return YES;
            }
        }
    }
    return NO;
}

static NSString *tuckEncodePNGToBase64(NSBitmapImageRep *rep) {
    if (!rep) {
        return @"";
    }
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    if (!png || png.length == 0) {
        return @"";
    }
    return [png base64EncodedStringWithOptions:0] ?: @"";
}

// Render an authentic white macOS SF Symbol onto a 2x Retina transparent PNG matching menu bar look.
static NSString *tuckRenderSFSymbolPNG(NSString *symbolName, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (@available(macOS 11.0, *)) {
        NSImage *sym = [NSImage imageWithSystemSymbolName:symbolName accessibilityDescription:nil];
        if (!sym) {
            return @"";
        }
        if (@available(macOS 12.0, *)) {
            NSImageSymbolConfiguration *cfg = [NSImageSymbolConfiguration configurationWithPointSize:16.0 weight:NSFontWeightMedium];
            sym = [sym imageWithSymbolConfiguration:cfg] ?: sym;
        }
        NSInteger pw = (NSInteger)fmax(56, round(widthPt * 2.0));
        NSInteger ph = (NSInteger)fmax(56, round(heightPt * 2.0));
        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
            initWithBitmapDataPlanes:NULL
                          pixelsWide:pw
                          pixelsHigh:ph
                       bitsPerSample:8
                     samplesPerPixel:4
                            hasAlpha:YES
                            isPlanar:NO
                      colorSpaceName:NSCalibratedRGBColorSpace
                         bytesPerRow:0
                        bitsPerPixel:0];
        if (!rep) {
            return @"";
        }
        rep.size = NSMakeSize(widthPt, heightPt);
        [NSGraphicsContext saveGraphicsState];
        [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
        [[NSColor clearColor] setFill];
        NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

        NSSize iconSz = sym.size;
        CGFloat scale = fmin(20.5 / fmax(1.0, iconSz.width), 19.5 / fmax(1.0, iconSz.height));
        CGFloat dw = iconSz.width * scale;
        CGFloat dh = iconSz.height * scale;
        CGFloat dx = (widthPt - dw) * 0.5;
        if (badgeText.length > 0) {
            dx = 6.0;
        }
        CGFloat dy = (heightPt - dh) * 0.5;

        // Draw white tinted SF Symbol
        NSImage *tinted = [[NSImage alloc] initWithSize:NSMakeSize(dw, dh)];
        [tinted lockFocus];
        [sym drawInRect:NSMakeRect(0, 0, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0];
        [[NSColor whiteColor] set];
        NSRectFillUsingOperation(NSMakeRect(0, 0, dw, dh), NSCompositingOperationSourceAtop);
        [tinted unlockFocus];
        [tinted drawInRect:NSMakeRect(dx, dy, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:0.96];

        if (badgeText.length > 0) {
            NSDictionary *attrs = @{
                NSFontAttributeName: [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],
                NSForegroundColorAttributeName: [NSColor whiteColor],
            };
            [badgeText drawAtPoint:NSMakePoint(dx + dw + 4.0, (heightPt - 16.0) * 0.5) withAttributes:attrs];
        }
        [NSGraphicsContext restoreGraphicsState];
        return tuckEncodePNGToBase64(rep);
    }
    return @"";
}

// Convert a running app's bundle icon into a clean transparent-background white macOS menu bar template glyph
// by stripping the opaque Big Sur squircle tile background and keeping only the crisp foreground silhouette.
static NSImage *tuckExtractMenuBarTemplateImage(NSImage *appIcon) {
    if (!appIcon) return nil;
    const int N = 64;
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    uint8_t *src = (uint8_t *)calloc((size_t)N * (size_t)N * 4, 1);
    if (!src) {
        CGColorSpaceRelease(cs);
        return nil;
    }
    CGContextRef ctx = CGBitmapContextCreate(src, N, N, 8, N * 4, cs, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    if (!ctx) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }
    NSGraphicsContext *saved = [NSGraphicsContext currentContext];
    NSGraphicsContext *ngc = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
    [NSGraphicsContext setCurrentContext:ngc];
    [appIcon drawInRect:NSMakeRect(0, 0, N, N) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0];
    [NSGraphicsContext setCurrentContext:saved];
    CGContextRelease(ctx);

    // Find tight opaque bounding box of the app icon inside the 64x64 canvas.
    int minX = N, maxX = -1, minY = N, maxY = -1;
    for (int y = 0; y < N; y++) {
        for (int x = 0; x < N; x++) {
            uint8_t a = src[(y * N + x) * 4 + 3];
            if (a > 60) {
                if (x < minX) minX = x;
                if (x > maxX) maxX = x;
                if (y < minY) minY = y;
                if (y > maxY) maxY = y;
            }
        }
    }
    if (maxX - minX < 8 || maxY - minY < 8) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }
    int bw = maxX - minX + 1;
    int bh = maxY - minY + 1;

    // Sample the inner perimeter ring (15% inset from icon bbox) to detect whether this is a boxed squircle tile.
    int insetX = MAX(3, (int)round(bw * 0.16));
    int insetY = MAX(3, (int)round(bh * 0.16));
    int ringTotal = 0, ringOpaque = 0;
    double sumR = 0, sumG = 0, sumB = 0;

    int xL = minX + insetX;
    int xR = maxX - insetX;
    int yT = minY + insetY;
    int yB = maxY - insetY;

    // Sample 4 inner-ring segments (avoiding rounded outer corners and avoiding center glyph)
    for (int x = xL; x <= xR; x++) {
        int ys[2] = { yT, yB };
        for (int k = 0; k < 2; k++) {
            int idx = (ys[k] * N + x) * 4;
            uint8_t a = src[idx + 3];
            ringTotal++;
            if (a > 180) {
                ringOpaque++;
                double af = (double)a / 255.0;
                sumR += src[idx] / af;
                sumG += src[idx + 1] / af;
                sumB += src[idx + 2] / af;
            }
        }
    }
    for (int y = yT + 1; y < yB; y++) {
        int xs[2] = { xL, xR };
        for (int k = 0; k < 2; k++) {
            int idx = (y * N + xs[k]) * 4;
            uint8_t a = src[idx + 3];
            ringTotal++;
            if (a > 180) {
                ringOpaque++;
                double af = (double)a / 255.0;
                sumR += src[idx] / af;
                sumG += src[idx + 1] / af;
                sumB += src[idx + 2] / af;
            }
        }
    }

    uint8_t *dst = (uint8_t *)calloc((size_t)N * (size_t)N * 4, 1);
    if (!dst) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }

    BOOL alreadyTransparentSilhouette = (ringTotal > 0 && ((double)ringOpaque / (double)ringTotal) < 0.65);

    if (alreadyTransparentSilhouette) {
        // Icon is already a non-square shape (no tile background) — tint cleanly to crisp white template.
        for (int i = 0; i < N * N; i++) {
            uint8_t a = src[i * 4 + 3];
            uint8_t outA = (uint8_t)round((double)a * 0.96);
            dst[i * 4 + 0] = outA;
            dst[i * 4 + 1] = outA;
            dst[i * 4 + 2] = outA;
            dst[i * 4 + 3] = outA;
        }
    } else {
        double bgR = ringOpaque > 0 ? sumR / ringOpaque : 128.0;
        double bgG = ringOpaque > 0 ? sumG / ringOpaque : 128.0;
        double bgB = ringOpaque > 0 ? sumB / ringOpaque : 128.0;

        // Per-row edge background color to cleanly remove vertical gradients on macOS squircle tiles.
        double rowR[64], rowG[64], rowB[64];
        BOOL rowValid[64];
        for (int y = 0; y < N; y++) {
            double rr = 0, rg = 0, rb = 0;
            int cnt = 0;
            int samples[4] = { minX + 4, minX + insetX, maxX - insetX, maxX - 4 };
            for (int s = 0; s < 4; s++) {
                int sx = samples[s];
                if (sx < minX || sx > maxX) continue;
                int idx = (y * N + sx) * 4;
                uint8_t a = src[idx + 3];
                if (a > 200) {
                    double af = (double)a / 255.0;
                    double pr = src[idx] / af;
                    double pg = src[idx + 1] / af;
                    double pb = src[idx + 2] / af;
                    double d = sqrt(0.30 * (pr - bgR) * (pr - bgR) + 0.59 * (pg - bgG) * (pg - bgG) + 0.11 * (pb - bgB) * (pb - bgB));
                    if (d < 55.0) {
                        rr += pr; rg += pg; rb += pb; cnt++;
                    }
                }
            }
            if (cnt > 0) {
                rowR[y] = rr / cnt; rowG[y] = rg / cnt; rowB[y] = rb / cnt;
                rowValid[y] = YES;
            } else {
                rowR[y] = bgR; rowG[y] = bgG; rowB[y] = bgB;
                rowValid[y] = NO;
            }
        }

        // Keep strictly inside the tile interior (trim outer 4px squircle rim & drop shadow).
        int padEdge = MAX(4, (int)round(bw * 0.10));
        int fgCount = 0;
        for (int y = minY + padEdge; y <= maxY - padEdge; y++) {
            for (int x = minX + padEdge; x <= maxX - padEdge; x++) {
                int idx = (y * N + x) * 4;
                uint8_t a = src[idx + 3];
                if (a < 30) continue;
                double af = (double)a / 255.0;
                double r = fmin(255.0, src[idx] / af);
                double g = fmin(255.0, src[idx + 1] / af);
                double b = fmin(255.0, src[idx + 2] / af);

                double dGlobal = sqrt(0.30 * (r - bgR) * (r - bgR) + 0.59 * (g - bgG) * (g - bgG) + 0.11 * (b - bgB) * (b - bgB));
                double dRow = rowValid[y]
                    ? sqrt(0.30 * (r - rowR[y]) * (r - rowR[y]) + 0.59 * (g - rowG[y]) * (g - rowG[y]) + 0.11 * (b - rowB[y]) * (b - rowB[y]))
                    : dGlobal;
                double dist = fmin(dGlobal, dRow);

                // Smooth ramp: background (< 24) -> transparent; foreground (> 54) -> solid crisp white
                double mask = (dist - 24.0) / 30.0;
                if (mask <= 0.0) continue;
                if (mask > 1.0) mask = 1.0;

                // Softly attenuate outer corners of the crop region so no square rim survives
                double edgeMarginX = fmin((double)(x - (minX + padEdge)), (double)((maxX - padEdge) - x));
                double edgeMarginY = fmin((double)(y - (minY + padEdge)), (double)((maxY - padEdge) - y));
                double edgeFade = fmin(1.0, fmin(edgeMarginX, edgeMarginY) / 2.5);
                mask *= edgeFade;

                uint8_t outA = (uint8_t)round(mask * af * 246.0);
                if (outA > 20) fgCount++;
                dst[idx + 0] = outA;
                dst[idx + 1] = outA;
                dst[idx + 2] = outA;
                dst[idx + 3] = outA;
            }
        }

        // Guard: if the extracted silhouette is empty (e.g. totally flat icon), draw a clean soft white circle glyph.
        if (fgCount < 16) {
            memset(dst, 0, (size_t)N * (size_t)N * 4);
            for (int y = 16; y < 48; y++) {
                for (int x = 16; x < 48; x++) {
                    double dx = x - 31.5, dy = y - 31.5;
                    double rad = sqrt(dx * dx + dy * dy);
                    if (rad <= 14.0 && rad >= 9.0) {
                        uint8_t outA = 235;
                        int idx = (y * N + x) * 4;
                        dst[idx] = outA; dst[idx + 1] = outA; dst[idx + 2] = outA; dst[idx + 3] = outA;
                    }
                }
            }
        }
    }

    // Crop tightly around the extracted foreground glyph so it scales full & centered in the menu bar capsule.
    int gMinX = N, gMaxX = -1, gMinY = N, gMaxY = -1;
    for (int y = 0; y < N; y++) {
        for (int x = 0; x < N; x++) {
            if (dst[(y * N + x) * 4 + 3] > 28) {
                if (x < gMinX) gMinX = x;
                if (x > gMaxX) gMaxX = x;
                if (y < gMinY) gMinY = y;
                if (y > gMaxY) gMaxY = y;
            }
        }
    }
    CGContextRef outCtx = CGBitmapContextCreate(dst, N, N, 8, N * 4, cs, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGImageRef fullCG = outCtx ? CGBitmapContextCreateImage(outCtx) : NULL;
    CGContextRelease(outCtx);
    free(src);
    free(dst);
    CGColorSpaceRelease(cs);
    if (!fullCG) return nil;

    CGImageRef croppedCG = NULL;
    if (gMaxX - gMinX >= 4 && gMaxY - gMinY >= 4) {
        int pad = 2;
        int cx = MAX(0, gMinX - pad);
        int cy = MAX(0, gMinY - pad);
        int cw = MIN(N - cx, (gMaxX - gMinX + 1) + pad * 2);
        int ch = MIN(N - cy, (gMaxY - gMinY + 1) + pad * 2);
        croppedCG = CGImageCreateWithImageInRect(fullCG, CGRectMake(cx, cy, cw, ch));
    }
    CGImageRef finalCG = croppedCG ?: fullCG;
    NSImage *result = [[NSImage alloc] initWithCGImage:finalCG size:NSMakeSize(CGImageGetWidth(finalCG), CGImageGetHeight(finalCG))];
    if (croppedCG) CGImageRelease(croppedCG);
    CGImageRelease(fullCG);
    return result;
}

// Render a running application's extracted transparent white menu-bar template glyph + optional live badge (e.g. WeChat "2").
static NSString *tuckRenderAppIconPNG(NSImage *appIcon, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (!appIcon) {
        return @"";
    }
    NSImage *glyph = tuckExtractMenuBarTemplateImage(appIcon) ?: appIcon;
    NSInteger pw = (NSInteger)fmax(56, round(widthPt * 2.0));
    NSInteger ph = (NSInteger)fmax(56, round(heightPt * 2.0));
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
        initWithBitmapDataPlanes:NULL
                      pixelsWide:pw
                      pixelsHigh:ph
                   bitsPerSample:8
                 samplesPerPixel:4
                        hasAlpha:YES
                        isPlanar:NO
                  colorSpaceName:NSCalibratedRGBColorSpace
                     bytesPerRow:0
                    bitsPerPixel:0];
    if (!rep) {
        return @"";
    }
    rep.size = NSMakeSize(widthPt, heightPt);
    [NSGraphicsContext saveGraphicsState];
    [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
    [[NSColor clearColor] setFill];
    NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

    NSSize gSz = glyph.size;
    CGFloat maxSide = 20.5;
    CGFloat scale = fmin(maxSide / fmax(1.0, gSz.width), maxSide / fmax(1.0, gSz.height));
    CGFloat dw = gSz.width * scale;
    CGFloat dh = gSz.height * scale;

    NSDictionary *badgeAttrs = @{
        NSFontAttributeName: [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: [NSColor whiteColor],
    };
    CGFloat badgeW = badgeText.length > 0 ? [badgeText sizeWithAttributes:badgeAttrs].width : 0.0;
    CGFloat totalW = dw + (badgeText.length > 0 ? (4.0 + badgeW) : 0.0);
    CGFloat dx = (widthPt - totalW) * 0.5;
    CGFloat dy = (heightPt - dh) * 0.5;

    [glyph drawInRect:NSMakeRect(dx, dy, dw, dh)
             fromRect:NSZeroRect
            operation:NSCompositingOperationSourceOver
             fraction:0.98];

    if (badgeText.length > 0) {
        NSSize bSz = [badgeText sizeWithAttributes:badgeAttrs];
        [badgeText drawAtPoint:NSMakePoint(dx + dw + 4.0, (heightPt - bSz.height) * 0.5) withAttributes:badgeAttrs];
    }
    [NSGraphicsContext restoreGraphicsState];
    return tuckEncodePNGToBase64(rep);
}

// Gather read-only AXExtrasMenuBar metadata across running apps to identify off-screen/third-party menu bar icons.
static NSArray<NSDictionary *> *tuckProbeAXExtrasItems(void) {
    if (!AXIsProcessTrusted()) {
        return @[];
    }
    NSMutableArray<NSDictionary *> *out = [NSMutableArray array];
    NSArray<NSRunningApplication *> *apps = [[NSWorkspace sharedWorkspace] runningApplications];
    for (NSRunningApplication *app in apps) {
        if (app.activationPolicy == NSApplicationActivationPolicyProhibited) {
            continue;
        }
        AXUIElementRef appEl = AXUIElementCreateApplication(app.processIdentifier);
        if (!appEl) {
            continue;
        }
        CFTypeRef extras = NULL;
        if (AXUIElementCopyAttributeValue(appEl, CFSTR("AXExtrasMenuBar"), &extras) == kAXErrorSuccess && extras) {
            CFTypeRef children = NULL;
            if (AXUIElementCopyAttributeValue((AXUIElementRef)extras, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
                NSArray *arr = (__bridge NSArray *)children;
                for (id child in arr) {
                    CFTypeRef posVal = NULL, sizeVal = NULL, titleVal = NULL, descVal = NULL;
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXPositionAttribute, &posVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXSizeAttribute, &sizeVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXTitleAttribute, &titleVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXDescriptionAttribute, &descVal);
                    CGPoint pt = CGPointZero;
                    CGSize sz = CGSizeZero;
                    if (posVal) {
                        AXValueGetValue(posVal, kAXValueCGPointType, &pt);
                        CFRelease(posVal);
                    }
                    if (sizeVal) {
                        AXValueGetValue(sizeVal, kAXValueCGSizeType, &sz);
                        CFRelease(sizeVal);
                    }
                    NSString *t = titleVal ? (__bridge_transfer NSString *)titleVal : @"";
                    NSString *d = descVal ? (__bridge_transfer NSString *)descVal : @"";
                    if (sz.width < 4 || sz.width > 500) {
                        continue;
                    }
                    [out addObject:@{
                        @"app_name": app.localizedName ?: @"",
                        @"bundle_id": app.bundleIdentifier ?: @"",
                        @"pid": @(app.processIdentifier),
                        @"x": @((int)round(pt.x)),
                        @"w": @((int)round(sz.width)),
                        @"title": t ?: @"",
                        @"desc": d ?: @"",
                    }];
                }
                CFRelease(children);
            }
            CFRelease(extras);
        }
        CFRelease(appEl);
    }
    return out;
}

static NSString *tuckFriendlyDisplayName(NSString *owner, NSString *winTitle, NSString *axApp, NSString *axDesc) {
    if ([winTitle isEqualToString:@"Clock"]) return @"时钟";
    if ([winTitle isEqualToString:@"Battery"]) return @"电池";
    if ([winTitle isEqualToString:@"BentoBox-0"]) return @"控制中心";
    if ([winTitle isEqualToString:@"Siri"]) return @"Siri";
    if ([winTitle isEqualToString:@"WiFi"]) return @"Wi-Fi";
    if (axDesc.length > 0 && ([axApp isEqualToString:@"TextInputMenuAgent"] || [axApp isEqualToString:@"Control Center"])) {
        if ([axDesc hasPrefix:@"Wi"]) return @"Wi-Fi";
        return axDesc;
    }
    if (axApp.length > 0 && ![axApp isEqualToString:@"Control Center"]) {
        return axApp;
    }
    if (winTitle.length > 0 && ![winTitle hasPrefix:@"Item-"]) {
        return winTitle;
    }
    return owner.length > 0 ? owner : @"菜单栏项";
}

char *tuck_menubar_list_items_json(void) {
    @autoreleasepool {
        CGMainDisplayID();
        if (gTuckIconPixelCache == nil) {
            gTuckIconPixelCache = [NSMutableDictionary dictionary];
        }

        BOOL hasScreenCap = NO;
        if (@available(macOS 10.15, *)) {
            hasScreenCap = CGPreflightScreenCaptureAccess();
        } else {
            hasScreenCap = YES;
        }
        BOOL axTrusted = AXIsProcessTrusted();
        tuck_CGWindowListCreateImageFn captureFn = hasScreenCap ? tuckGetCGWindowListCreateImage() : NULL;
        NSArray<NSDictionary *> *axItems = tuckProbeAXExtrasItems();

        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
        if (!list) {
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }

        int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);
        NSMutableArray<NSDictionary *> *rawWins = [NSMutableArray array];
        NSArray *arr = (__bridge NSArray *)list;

        for (NSDictionary *win in arr) {
            NSNumber *layerNum = win[(id)kCGWindowLayer];
            if (!layerNum || [layerNum intValue] != statusLayer) {
                continue;
            }
            NSDictionary *boundsDict = win[(id)kCGWindowBounds];
            CGRect rect = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &rect)) {
                continue;
            }
            // Authentic macOS status bar items sit at y == 0 with height ~22..44pt and width 14..460pt.
            if (fabs(rect.origin.y) > 2.0 || rect.size.height < 18.0 || rect.size.height > 44.0) {
                continue;
            }
            // Skip huge off-screen spacer windows (e.g. length=5000..10000).
            if (rect.size.width < 12.0 || rect.size.width > 460.0) {
                continue;
            }
            NSString *title = win[(id)kCGWindowName] ?: @"";
            if ([title containsString:@"menubar.spacer"] || [title isEqualToString:@"Ice.ControlItem.Hidden"] ||
                [title isEqualToString:@"Ice.ControlItem.Visible"] || [title isEqualToString:@"dev.grinzero.tuck.menubar.separator"]) {
                continue;
            }
            [rawWins addObject:@{
                @"wid": win[(id)kCGWindowNumber] ?: @(0),
                @"pid": win[(id)kCGWindowOwnerPID] ?: @(0),
                @"owner": win[(id)kCGWindowOwnerName] ?: @"",
                @"title": title,
                @"on_screen": win[(id)kCGWindowIsOnscreen] ?: @(NO),
                @"x": @((int)round(rect.origin.x)),
                @"w": @((int)round(rect.size.width)),
                @"h": @((int)round(rect.size.height)),
            }];
        }
        CFRelease(list);

        [rawWins sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
            return [a[@"x"] compare:b[@"x"]];
        }];

        NSMutableArray<NSDictionary *> *outItems = [NSMutableArray array];
        NSMutableSet<NSNumber *> *usedAX = [NSMutableSet set];

        for (NSDictionary *w in rawWins) {
            CGWindowID wid = [w[@"wid"] unsignedIntValue];
            int x = [w[@"x"] intValue];
            int width = [w[@"w"] intValue];
            int height = [w[@"h"] intValue];
            BOOL onScreen = [w[@"on_screen"] boolValue] && x >= 0;
            NSString *owner = w[@"owner"];
            NSString *winTitle = w[@"title"];

            // Match closest AXExtrasMenuBar item by x coordinate to recover real app identity & live badge.
            NSDictionary *matchedAX = nil;
            NSInteger bestIdx = -1;
            int bestDist = 18;
            for (NSUInteger i = 0; i < axItems.count; i++) {
                if ([usedAX containsObject:@(i)]) continue;
                NSDictionary *ax = axItems[i];
                int dist = abs([ax[@"x"] intValue] - x);
                if (dist <= bestDist) {
                    bestDist = dist;
                    matchedAX = ax;
                    bestIdx = (NSInteger)i;
                }
            }
            if (bestIdx >= 0) {
                [usedAX addObject:@(bestIdx)];
            }

            NSString *axApp = matchedAX ? (matchedAX[@"app_name"] ?: @"") : @"";
            NSString *axBundle = matchedAX ? (matchedAX[@"bundle_id"] ?: @"") : @"";
            NSString *axTitle = matchedAX ? (matchedAX[@"title"] ?: @"") : @"";
            NSString *axDesc = matchedAX ? (matchedAX[@"desc"] ?: @"") : @"";
            pid_t axPID = matchedAX ? (pid_t)[matchedAX[@"pid"] intValue] : (pid_t)[w[@"pid"] intValue];

            // Exclude Tuck's own tray/control items from the managed icon strip to avoid self-clutter.
            if ([axBundle isEqualToString:@"dev.grinzero.tuck"] || [axApp isEqualToString:@"Tuck"]) {
                continue;
            }

            NSString *displayName = tuckFriendlyDisplayName(owner, winTitle, axApp, axDesc);
            NSString *stableID = [NSString stringWithFormat:@"%u", wid];
            if (axBundle.length > 0 && winTitle.length > 0) {
                stableID = [NSString stringWithFormat:@"%@::%@::%u", axBundle, winTitle, wid];
            } else if (winTitle.length > 0) {
                stableID = [NSString stringWithFormat:@"%@::%u", winTitle, wid];
            }

            BOOL immovable = [winTitle isEqualToString:@"Clock"] || [winTitle isEqualToString:@"BentoBox-0"] || [winTitle isEqualToString:@"Siri"];
            NSString *zone = onScreen ? @"visible" : @"hidden";

            NSString *pngB64 = @"";
            BOOL hasRealPixels = NO;
            NSString *cacheKey = (axBundle.length > 0)
                ? [NSString stringWithFormat:@"%@::%@", axBundle, winTitle.length > 0 ? winTitle : @"item"]
                : stableID;

            // 1. Highest fidelity: live 2x Retina single-window transparent pixel slice via kCGWindowNumber
            //    (attempted for BOTH on-screen and off-screen/hidden status bar windows).
            if (captureFn != NULL) {
                CGImageRef cg = captureFn(CGRectNull, kCGWindowListOptionIncludingWindow, wid,
                                          kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
                if (cg != NULL) {
                    if (tuckCGImageHasVisibleAlpha(cg)) {
                        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cg];
                        NSData *pngData = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                        if (pngData && pngData.length > 0) {
                            pngB64 = [pngData base64EncodedStringWithOptions:0] ?: @"";
                            if (pngB64.length > 0) {
                                hasRealPixels = YES;
                                tuckSaveCachedIconPNG(cacheKey, pngData, pngB64);
                            }
                        }
                    }
                    CGImageRelease(cg);
                }
            }

            // 2. Persisted real transparent pixel PNG cached from when the item was expanded/on-screen.
            if (pngB64.length == 0) {
                NSString *cached = tuckLoadCachedIconPNG(cacheKey);
                if (cached.length > 0) {
                    pngB64 = cached;
                    hasRealPixels = YES;
                }
            }

            // 3. Authentic transparent-background white menu-bar template fallback when WindowServer has
            //    reclaimed an off-screen status item's backing store (SF Symbol for macOS items, or
            //    squircle-stripped white foreground silhouette for 3rd-party apps — zero opaque square cards).
            if (pngB64.length == 0) {
                if ([winTitle isEqualToString:@"WiFi"] || [axDesc hasPrefix:@"Wi"]) {
                    pngB64 = tuckRenderSFSymbolPNG(@"wifi", width, height, @"");
                } else if ([winTitle isEqualToString:@"Battery"]) {
                    pngB64 = tuckRenderSFSymbolPNG(@"battery.100", width, height, @"");
                } else if ([winTitle isEqualToString:@"BentoBox-0"]) {
                    pngB64 = tuckRenderSFSymbolPNG(@"switch.2", width, height, @"");
                } else if ([axApp isEqualToString:@"Spotlight"]) {
                    pngB64 = tuckRenderSFSymbolPNG(@"magnifyingglass", width, height, @"");
                } else if (axPID > 0) {
                    NSRunningApplication *runApp = [NSRunningApplication runningApplicationWithProcessIdentifier:axPID];
                    if (runApp && runApp.icon) {
                        NSString *badge = [axTitle stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
                        pngB64 = tuckRenderAppIconPNG(runApp.icon, width, height, badge);
                    }
                }
            }

            [outItems addObject:@{
                @"id": stableID,
                @"window_id": @(wid),
                @"owner": displayName,
                @"app_name": axApp,
                @"bundle_id": axBundle,
                @"title": winTitle,
                @"badge": [axTitle stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]],
                @"zone": zone,
                @"x": @(x),
                @"width": @(width),
                @"height": @(height),
                @"on_screen": @(onScreen),
                @"immovable": @(immovable),
                @"has_real_pixels": @(hasRealPixels),
                @"icon_png_b64": pngB64 ?: @"",
            }];
        }

        NSDictionary *envelope = @{
            @"screen_capture_access": @(hasScreenCap),
            @"accessibility_trusted": @(axTrusted),
            @"items": outItems,
        };
        NSData *jsonData = [NSJSONSerialization dataWithJSONObject:envelope options:0 error:nil];
        if (!jsonData) {
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }
        NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
        return strdup(jsonStr ? jsonStr.UTF8String : "{\"items\":[]}");
    }
}

// Perform authentic macOS Cmd+Drag across the menu bar to reposition a movable status item.
// Strictly requires Accessibility trust and only acts on on-screen status bar items (y = 12).
int32_t tuck_menubar_cmd_drag(int32_t from_x, int32_t to_x) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (from_x < 0 || to_x < 0 || abs(from_x - to_x) < 6) {
        return -2;
    }
    @autoreleasepool {
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) {
            return -3;
        }
        // Save current pointer location so we restore cursor unobtrusively.
        CGEventRef curEv = CGEventCreate(NULL);
        CGPoint origPt = curEv ? CGEventGetLocation(curEv) : CGPointMake(400, 400);
        if (curEv) CFRelease(curEv);

        CGPoint startPt = CGPointMake((CGFloat)from_x, 12.0);
        CGPoint endPt = CGPointMake((CGFloat)to_x, 12.0);

        CGEventRef moveStart = CGEventCreateMouseEvent(src, kCGEventMouseMoved, startPt, kCGMouseButtonLeft);
        CGEventPost(kCGHIDEventTap, moveStart);
        CFRelease(moveStart);
        usleep(20000);

        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, startPt, kCGMouseButtonLeft);
        CGEventSetFlags(down, kCGEventFlagMaskCommand);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
        usleep(30000);

        const int steps = 10;
        for (int i = 1; i <= steps; i++) {
            CGFloat t = (CGFloat)i / (CGFloat)steps;
            CGPoint pt = CGPointMake(startPt.x + (endPt.x - startPt.x) * t, 12.0);
            CGEventRef drag = CGEventCreateMouseEvent(src, kCGEventLeftMouseDragged, pt, kCGMouseButtonLeft);
            CGEventSetFlags(drag, kCGEventFlagMaskCommand);
            CGEventPost(kCGHIDEventTap, drag);
            CFRelease(drag);
            usleep(12000);
        }

        CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, endPt, kCGMouseButtonLeft);
        CGEventSetFlags(up, kCGEventFlagMaskCommand);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
        usleep(20000);

        CGEventRef restore = CGEventCreateMouseEvent(src, kCGEventMouseMoved, origPt, kCGMouseButtonLeft);
        CGEventPost(kCGHIDEventTap, restore);
        CFRelease(restore);

        CFRelease(src);
        return 0;
    }
}

// =========================================================================
// 3. Capture & Pin (ScreenCaptureAccess + Window Snap + NSPasteboard)
// =========================================================================

int32_t tuck_capture_preflight_access(void) {
    if (@available(macOS 10.15, *)) {
        return CGPreflightScreenCaptureAccess() ? 1 : 0;
    }
    return 1;
}

char *tuck_capture_list_windows_json(void) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (!list) {
            return strdup("[]");
        }
        NSMutableArray *result = [NSMutableArray array];
        NSArray *arr = (__bridge NSArray *)list;
        for (NSDictionary *win in arr) {
            NSNumber *layerNum = win[(id)kCGWindowLayer];
            if (!layerNum || [layerNum intValue] != 0) {
                continue;
            }
            NSNumber *alphaNum = win[(id)kCGWindowAlpha];
            if (alphaNum && [alphaNum doubleValue] <= 0.01) {
                continue;
            }
            NSDictionary *boundsDict = win[(id)kCGWindowBounds];
            CGRect rect = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &rect)) {
                continue;
            }
            if (rect.size.width < 80 || rect.size.height < 60) {
                continue;
            }
            NSString *owner = win[(id)kCGWindowOwnerName] ?: @"";
            NSString *title = win[(id)kCGWindowName] ?: @"";
            [result addObject:@{
                @"owner": owner,
                @"title": title,
                @"x": @((int)rect.origin.x),
                @"y": @((int)rect.origin.y),
                @"width": @((int)rect.size.width),
                @"height": @((int)rect.size.height),
            }];
        }
        CFRelease(list);
        NSData *data = [NSJSONSerialization dataWithJSONObject:result options:0 error:nil];
        if (!data) {
            return strdup("[]");
        }
        NSString *str = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        return strdup(str ? str.UTF8String : "[]");
    }
}

int32_t tuck_capture_copy_png_clipboard(const void *bytes, uint64_t len) {
    if (!bytes || len == 0) {
        return 0;
    }
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)len];
        if (!data) {
            return 0;
        }
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        BOOL ok = [pb setData:data forType:NSPasteboardTypePNG];
        return ok ? 1 : 0;
    }
}

void tuck_free_cstring(char *ptr) {
    if (ptr) {
        free(ptr);
    }
}
