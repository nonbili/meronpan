//go:build ios
// Minimal bootstrap: delegate comes from Go archive (WailsAppDelegate).
// WailsSceneDelegate bridges Wails v3.1.0's window into UIScene lifecycle,
// which iOS 27 SDK requires at launch.
#import <UIKit/UIKit.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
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

// Full-window web view.
//
// Wails' WailsViewController insets the WKWebView by the safe area on every
// layout, which leaves the status bar / home indicator strips (and, in iPadOS
// windowed mode, the window-control strip) as bare black view. Instead let the
// web view fill the window and have the page pad itself with
// env(safe-area-inset-*). The iPadOS 26+ window controls (close/minimise/
// resize) are not part of the safe area, so their leading inset is handed to
// the page as the CSS variable --window-controls-left.

static CGFloat meronpanWindowControlsLeft = 0;

static void meronpanApplyWindowControlsInset(WKWebView *webView) {
    if (!webView) return;
    NSString *js = [NSString stringWithFormat:
        @"document.documentElement.style.setProperty('--window-controls-left','%.0fpx')",
        meronpanWindowControlsLeft];
    [webView evaluateJavaScript:js completionHandler:nil];
}

static void (*origViewDidLayoutSubviews)(id, SEL);
static void meronpanViewDidLayoutSubviews(UIViewController *self, SEL _cmd) {
    origViewDidLayoutSubviews(self, _cmd);
    WKWebView *webView = [self valueForKey:@"webView"];
    UITabBar *tabBar = [self valueForKey:@"tabBar"];
    if (!webView || (tabBar && !tabBar.isHidden)) return;

    self.view.backgroundColor = [UIColor systemBackgroundColor];
    webView.frame = self.view.bounds;

    CGFloat left = 0;
    if (@available(iOS 26.0, *)) {
        UIViewLayoutRegion *region = [UIViewLayoutRegion
            safeAreaLayoutRegionWithCornerAdaptation:UIViewLayoutRegionAdaptivityAxisHorizontal];
        UIEdgeInsets adapted = [self.view edgeInsetsForLayoutRegion:region];
        left = MAX(0, adapted.left - self.view.safeAreaInsets.left);
    }
    if (left != meronpanWindowControlsLeft) {
        meronpanWindowControlsLeft = left;
        meronpanApplyWindowControlsInset(webView);
    }
}

// Re-apply after each navigation: a page load resets inline styles.
static void (*origDidFinishNavigation)(id, SEL, WKWebView *, WKNavigation *);
static void meronpanDidFinishNavigation(id self, SEL _cmd, WKWebView *webView, WKNavigation *navigation) {
    if (origDidFinishNavigation) origDidFinishNavigation(self, _cmd, webView, navigation);
    meronpanApplyWindowControlsInset(webView);
}

static void meronpanInstallLayoutHooks(void) {
    Class cls = NSClassFromString(@"WailsViewController");
    if (!cls) return;
    Method layout = class_getInstanceMethod(cls, @selector(viewDidLayoutSubviews));
    if (layout) {
        origViewDidLayoutSubviews = (void *)method_setImplementation(layout, (IMP)meronpanViewDidLayoutSubviews);
    }
    SEL finish = @selector(webView:didFinishNavigation:);
    Method nav = class_getInstanceMethod(cls, finish);
    if (nav) {
        origDidFinishNavigation = (void *)method_setImplementation(nav, (IMP)meronpanDidFinishNavigation);
    } else {
        class_addMethod(cls, finish, (IMP)meronpanDidFinishNavigation, "v@:@@");
    }
}

int main(int argc, char * argv[]) {
    @autoreleasepool {
        meronpanInstallLayoutHooks();
        // Disable buffering so stdout/stderr from Go log.Printf flush immediately
        setvbuf(stdout, NULL, _IONBF, 0);
        setvbuf(stderr, NULL, _IONBF, 0);

        return UIApplicationMain(argc, argv, nil, @"WailsAppDelegate");
    }
}
