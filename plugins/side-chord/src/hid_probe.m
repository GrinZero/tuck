#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>

#include <stdint.h>

/*
 * Strictly READ-ONLY IORegistry HID mouse probe.
 * NEVER opens HID devices for write, NEVER modifies hardware DPI, and NEVER touches other daemons.
 */

static NSString *registry_string(io_service_t service, CFStringRef key) {
    CFTypeRef prop = IORegistryEntryCreateCFProperty(service, key, kCFAllocatorDefault, 0);
    if (!prop) {
        return @"";
    }
    NSString *result = @"";
    if (CFGetTypeID(prop) == CFStringGetTypeID()) {
        result = [(__bridge NSString *)prop copy];
    }
    CFRelease(prop);
    return result;
}

static BOOL registry_int(io_service_t service, CFStringRef key, int64_t *out) {
    CFTypeRef prop = IORegistryEntryCreateCFProperty(service, key, kCFAllocatorDefault, 0);
    if (!prop) {
        return NO;
    }
    BOOL ok = NO;
    if (CFGetTypeID(prop) == CFNumberGetTypeID()) {
        ok = CFNumberGetValue((CFNumberRef)prop, kCFNumberSInt64Type, out);
    }
    CFRelease(prop);
    return ok;
}

NSData *sc_probe_hid_devices_json(void) {
    @autoreleasepool {
        io_iterator_t iterator = 0;
        @try {
            CFMutableDictionaryRef matching = IOServiceMatching("IOHIDDevice");
            if (!matching) {
                return [@"[]" dataUsingEncoding:NSUTF8StringEncoding];
            }
            kern_return_t kr = IOServiceGetMatchingServices(kIOMainPortDefault, matching, &iterator);
            if (kr != KERN_SUCCESS) {
                return [@"[]" dataUsingEncoding:NSUTF8StringEncoding];
            }

            NSMutableArray<NSDictionary *> *devices = [NSMutableArray array];
            NSMutableSet<NSString *> *seen = [NSMutableSet set];

            io_service_t service = 0;
            while ((service = IOIteratorNext(iterator)) != 0) {
                // Fast pre-filter on lightweight integer properties before querying strings/battery,
                // skipping ~90% of non-pointing / non-Logitech IORegistry HID services after 2-3 Mach calls.
                int64_t vendorID = 0, usagePage = 0, usage = 0;
                registry_int(service, CFSTR("VendorID"), &vendorID);
                registry_int(service, CFSTR("PrimaryUsagePage"), &usagePage);
                registry_int(service, CFSTR("PrimaryUsage"), &usage);

                BOOL isPointing = (usagePage == 1 && usage == 2);
                BOOL isLogitechVID = (vendorID == 0x046D);
                if (!isLogitechVID && !isPointing) {
                    IOObjectRelease(service);
                    continue;
                }

                NSString *transport = registry_string(service, CFSTR("Transport"));
                if (transport.length == 0) {
                    transport = @"HID";
                }
                if (!isLogitechVID && [transport isEqualToString:@"FIFO"]) {
                    IOObjectRelease(service);
                    continue;
                }

                int64_t productID = 0, battery = -1;
                registry_int(service, CFSTR("ProductID"), &productID);
                BOOL hasBattery = registry_int(service, CFSTR("BatteryPercent"), &battery);
                NSString *product = registry_string(service, CFSTR("Product"));
                NSString *manufacturer = registry_string(service, CFSTR("Manufacturer"));

                IOObjectRelease(service);

                BOOL isLogitech = isLogitechVID ||
                                  ([manufacturer rangeOfString:@"Logitech" options:NSCaseInsensitiveSearch].location != NSNotFound);
                BOOL isM575 = (vendorID == 0x046D && productID == 0xB027) ||
                              ([product rangeOfString:@"M575" options:NSCaseInsensitiveSearch].location != NSNotFound);

                if (!(isM575 || isLogitech || (isPointing && ![transport isEqualToString:@"FIFO"]))) {
                    continue;
                }

                NSString *resolvedProduct = product;
                if (resolvedProduct.length == 0) {
                    if (isM575) {
                        resolvedProduct = @"ERGO M575";
                    } else if (isLogitech) {
                        resolvedProduct = [NSString stringWithFormat:@"Logitech HID (0x%04llX)", (unsigned long long)productID];
                    } else {
                        resolvedProduct = @"HID Mouse";
                    }
                }

                NSString *dedupKey = [NSString stringWithFormat:@"%lld:%lld:%@", vendorID, productID, resolvedProduct];
                if ([seen containsObject:dedupKey]) {
                    continue;
                }
                [seen addObject:dedupKey];

                NSString *resolvedMfr = manufacturer.length > 0 ? manufacturer : (vendorID == 0x046D ? @"Logitech" : @"Unknown");
                NSMutableDictionary *item = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"product": resolvedProduct,
                    @"manufacturer": resolvedMfr,
                    @"vendor_id_hex": [NSString stringWithFormat:@"%04llX", (unsigned long long)vendorID],
                    @"product_id_hex": [NSString stringWithFormat:@"%04llX", (unsigned long long)productID],
                    @"transport": transport,
                    @"is_m575": [NSNumber numberWithBool:isM575 ? YES : NO],
                    @"read_only_probe": [NSNumber numberWithBool:YES]
                }];
                if (hasBattery && battery >= 0) {
                    item[@"battery_percent"] = @(battery);
                }
                [devices addObject:item];
            }

            [devices sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
                BOOL aM575 = [a[@"is_m575"] boolValue];
                BOOL bM575 = [b[@"is_m575"] boolValue];
                if (aM575 != bM575) {
                    return aM575 ? NSOrderedAscending : NSOrderedDescending;
                }
                NSString *pa = [a[@"product"] isKindOfClass:[NSString class]] ? a[@"product"] : @"";
                NSString *pb = [b[@"product"] isKindOfClass:[NSString class]] ? b[@"product"] : @"";
                return [pa compare:pb];
            }];

            NSError *err = nil;
            NSData *json = [NSJSONSerialization dataWithJSONObject:devices options:0 error:&err];
            if (!json || err) {
                return [@"[]" dataUsingEncoding:NSUTF8StringEncoding];
            }
            return json;
        } @catch (NSException *ex) {
            (void)ex;
            return [@"[]" dataUsingEncoding:NSUTF8StringEncoding];
        } @finally {
            if (iterator != 0) {
                IOObjectRelease(iterator);
            }
        }
    }
}
