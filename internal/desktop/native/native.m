//go:build darwin

#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>
#include <stdio.h>
#include "native.h"
#include "_cgo_export.h"

void aidogHideOnDeactivate(uintptr_t window) {
  [(__bridge NSWindow *)(void *)window setHidesOnDeactivate:YES];
}

int aidogSwap(const char *a, const char *b) {
  return renamex_np(a, b, RENAME_SWAP) == 0 ? 0 : errno;
}

static IMP enteredWas, updatedWas, exitedWas;

static void report(id view, id<NSDraggingInfo> info, int kind) {
  // Only drags of files, as the page's own drags stay in the page.
  NSArray<NSURL *> *urls = [[info draggingPasteboard] readObjectsForClasses:@[ [NSURL class] ]
                                                                   options:@{NSPasteboardURLReadingFileURLsOnlyKey : @YES}];
  if (urls.count == 0) return;
  NSMutableArray *paths = [NSMutableArray array];
  for (NSURL *u in urls) [paths addObject:u.path];
  NSData *json = [NSJSONSerialization dataWithJSONObject:paths options:0 error:nil];
  NSString *list = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
  NSPoint p = [info draggingLocation];
  CGFloat scale = 1;
  if ([view isKindOfClass:[NSView class]]) {
    NSView *v = view;
    p = [v convertPoint:p fromView:nil];
    if (!v.isFlipped) p.y = v.bounds.size.height - p.y;
    scale = v.window.backingScaleFactor ?: 1;
  }
  aidogDragged(kind, (char *)list.UTF8String, p.x * scale, p.y * scale);
}

static NSDragOperation entered(id self, SEL cmd, id<NSDraggingInfo> info) {
  report(self, info, 0);
  return ((NSDragOperation(*)(id, SEL, id))enteredWas)(self, cmd, info);
}

static NSDragOperation updated(id self, SEL cmd, id<NSDraggingInfo> info) {
  report(self, info, 1);
  return ((NSDragOperation(*)(id, SEL, id))updatedWas)(self, cmd, info);
}

static void exited(id self, SEL cmd, id<NSDraggingInfo> info) {
  if (info) report(self, info, 2);
  ((void (*)(id, SEL, id))exitedWas)(self, cmd, info);
}

static IMP hook(Class c, SEL sel, IMP imp) {
  Method m = class_getInstanceMethod(c, sel);
  if (!m) return NULL;
  IMP was = method_getImplementation(m);
  // Add to this class only; an inherited method of WKWebView stays as it is.
  if (!class_addMethod(c, sel, imp, method_getTypeEncoding(m))) method_setImplementation(m, imp);
  return was;
}

int aidogHookFileDrag(const char *className) {
  Class c = objc_getClass(className);
  if (!c) return 0;
  if (enteredWas) return 1;
  enteredWas = hook(c, @selector(draggingEntered:), (IMP)entered);
  updatedWas = hook(c, @selector(draggingUpdated:), (IMP)updated);
  exitedWas = hook(c, @selector(draggingExited:), (IMP)exited);
  return enteredWas && updatedWas && exitedWas;
}

// The probe stands for a window, a web view and the dragging info.
@interface AiDogProbe : NSObject
@property BOOL hidesOnDeactivate;
@property NSUInteger lastAnswer;
@property(strong) NSPasteboard *draggingPasteboard;
@property NSPoint draggingLocation;
@end
@implementation AiDogProbe
- (NSDragOperation)draggingEntered:(id)info { return self.lastAnswer = NSDragOperationCopy; }
- (NSDragOperation)draggingUpdated:(id)info { return NSDragOperationCopy; }
- (void)draggingExited:(id)info {}
@end

uintptr_t aidogNewProbe(const char *className) {
  Class c = objc_allocateClassPair([AiDogProbe class], className, 0);
  objc_registerClassPair(c);
  return (uintptr_t)(__bridge_retained void *)[c new];
}

int aidogProbeHides(uintptr_t probe) { return ((__bridge AiDogProbe *)(void *)probe).hidesOnDeactivate; }

int aidogProbeLastAnswer(uintptr_t probe) { return (int)((__bridge AiDogProbe *)(void *)probe).lastAnswer; }

void aidogProbeDrag(uintptr_t probe, const char *path) {
  AiDogProbe *view = (__bridge AiDogProbe *)(void *)probe;
  AiDogProbe *info = [AiDogProbe new];
  info.draggingPasteboard = [NSPasteboard pasteboardWithUniqueName]; // not the user's
  [info.draggingPasteboard writeObjects:@[ [NSURL fileURLWithPath:@(path)] ]];
  [view draggingEntered:(id)info];
  [view draggingUpdated:(id)info];
  [view draggingExited:(id)info];
  [info.draggingPasteboard releaseGlobally];
}
