#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>

// Exercise the native selector and asynchronous block ABI with no TCC prompt.
@interface ZakuraScreenshotFixture : NSObject
@end

@implementation ZakuraScreenshotFixture
+ (void)captureImageInRect:(CGRect)rect completionHandler:(void (^)(CGImageRef, NSError *))complete {
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_DEFAULT, 0), ^{
        BOOL black = CGRectEqualToRect(rect, CGRectMake(0, 0, 64, 48));
        if (!black && !CGRectEqualToRect(rect, CGRectMake(17, 42, 64, 48))) {
            complete(NULL, nil);
            return;
        }
        CGColorSpaceRef space = CGColorSpaceCreateDeviceRGB();
        CGContextRef bitmap = CGBitmapContextCreate(NULL, 64, 48, 8, 0, space, kCGImageAlphaPremultipliedLast);
        CGContextSetRGBFillColor(bitmap, 0, black ? 0 : 0.9, 0, 1);
        CGContextFillRect(bitmap, CGRectMake(0, 0, 64, 48));
        CGImageRef image = CGBitmapContextCreateImage(bitmap);
        complete(image, nil);
        CGImageRelease(image);
        CGContextRelease(bitmap);
        CGColorSpaceRelease(space);
    });
}
@end
