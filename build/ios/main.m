//go:build ios
// Minimal bootstrap: delegate comes from Go archive (WailsAppDelegate).
// WailsSceneDelegate bridges Wails v3.1.0's window into UIScene lifecycle,
// which iOS 27 SDK requires at launch.
#import <UIKit/UIKit.h>
#include <stdio.h>

@interface WailsSceneDelegate : UIResponder <UIWindowSceneDelegate>
@property (strong, nonatomic) UIWindow *window;
@end

@implementation WailsSceneDelegate
- (void)scene:(UIScene *)scene willConnectToSession:(UISceneSession *)session options:(UISceneConnectionOptions *)connectionOptions {
    if (![scene isKindOfClass:[UIWindowScene class]]) {
        return;
    }
    UIWindowScene *windowScene = (UIWindowScene *)scene;
    id<UIApplicationDelegate> appDelegate = [UIApplication sharedApplication].delegate;
    UIWindow *existing = nil;
    if ([appDelegate respondsToSelector:@selector(window)]) {
        existing = [appDelegate window];
    }
    if (existing) {
        existing.windowScene = windowScene;
        existing.frame = windowScene.coordinateSpace.bounds;
        self.window = existing;
    } else {
        UIWindow *win = [[UIWindow alloc] initWithWindowScene:windowScene];
        win.rootViewController = [[UIViewController alloc] init];
        self.window = win;
        if ([appDelegate respondsToSelector:@selector(setWindow:)]) {
            [(id)appDelegate setWindow:win];
        }
    }
    [self.window makeKeyAndVisible];
}
@end

int main(int argc, char * argv[]) {
    @autoreleasepool {
        // Disable buffering so stdout/stderr from Go log.Printf flush immediately
        setvbuf(stdout, NULL, _IONBF, 0);
        setvbuf(stderr, NULL, _IONBF, 0);

        return UIApplicationMain(argc, argv, nil, @"WailsAppDelegate");
    }
}
