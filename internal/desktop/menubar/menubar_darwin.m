// Port of Rust menubar.rs (host) and the AppKit half of set_tray_attributed_title.
#import <Cocoa/Cocoa.h>
#include "menubar.h"
#include "_cgo_export.h"

static NSStatusItem *item;
static NSMenu *menu;
static NSData *iconData;

@interface AidogMenuBarTarget : NSObject
@end

@implementation AidogMenuBarTarget
- (void)statusItemClicked:(id)sender {
	NSEvent *ev = [NSApp currentEvent];
	// Right click or Control-click opens the menu, which is attached only for that moment:
	// a status item with a menu sends no action.
	if (ev.type == NSEventTypeRightMouseDown || (ev.modifierFlags & NSEventModifierFlagControl)) {
		if (menu == nil) return;
		item.menu = menu;
		[item.button performClick:nil];
		item.menu = nil;
		return;
	}
	NSRect f = item.button.window.frame;
	CGFloat screenH = NSScreen.screens.firstObject.frame.size.height;
	goMenuBarClick(f.origin.x, screenH - (f.origin.y + f.size.height), f.size.width, f.size.height);
}
- (void)menuItemClicked:(NSMenuItem *)sender {
	goMenuBarMenu((int)sender.tag);
}
@end

static AidogMenuBarTarget *target;

static NSImage *templateIcon(void) {
	NSImage *img = [[NSImage alloc] initWithData:iconData];
	img.size = NSMakeSize(18, 18);
	img.template = YES;
	return img;
}

static NSStatusBarButton *ensureButton(void) {
	if (item == nil) item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
	return item.button;
}

void aidogMenuBarInstall(const void *icon, int iconLen) {
	iconData = [NSData dataWithBytes:icon length:iconLen];
	NSStatusBarButton *b = ensureButton();
	target = [AidogMenuBarTarget new];
	b.target = target;
	b.action = @selector(statusItemClicked:);
	[b sendActionOn:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown];
	b.image = templateIcon();
}

double aidogMeasure(const char *text, double size) {
	return [@(text) sizeWithAttributes:@{NSFontAttributeName : [NSFont boldSystemFontOfSize:size]}].width;
}

static NSColor *srgb(NSString *hex) {
	hex = [[hex stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet]
	    stringByTrimmingCharactersInSet:[NSCharacterSet characterSetWithCharactersInString:@"#"]];
	unsigned v = 0;
	NSScanner *s = [NSScanner scannerWithString:hex];
	if (hex.length != 6 || ![s scanHexInt:&v] || !s.atEnd) return nil;
	return [NSColor colorWithSRGBRed:(v >> 16) / 255.0 green:((v >> 8) & 0xff) / 255.0 blue:(v & 0xff) / 255.0 alpha:1];
}

static NSColor *runColor(NSDictionary *run) {
	NSString *mode = run[@"mode"], *light = run[@"light"], *dark = run[@"dark"];
	if ([mode isEqualToString:@"preset"]) {
		return [NSColor colorWithName:nil
		    dynamicProvider:^NSColor *(NSAppearance *a) {
			    return srgb([a.name containsString:@"Dark"] ? dark : light);
		    }];
	}
	if ([mode isEqualToString:@"custom"]) return srgb(light) ?: NSColor.labelColor;
	return NSColor.labelColor;
}

static NSAttributedString *attributed(NSDictionary *title) {
	BOOL two = [title[@"two_line"] boolValue];
	NSMutableParagraphStyle *para = [NSMutableParagraphStyle new];
	para.alignment = two ? NSTextAlignmentLeft : NSTextAlignmentCenter;
	if (two) {
		para.minimumLineHeight = para.maximumLineHeight = [title[@"line_height"] doubleValue];
		para.lineSpacing = 0;
		NSMutableArray *tabs = [NSMutableArray array];
		for (NSNumber *loc in title[@"tabs"])
			[tabs addObject:[[NSTextTab alloc] initWithType:NSLeftTabStopType location:loc.doubleValue]];
		para.tabStops = tabs;
	}
	NSMutableAttributedString *out = [NSMutableAttributedString new];
	for (NSDictionary *run in title[@"runs"]) {
		NSDictionary *attrs = @{
			NSFontAttributeName : [NSFont boldSystemFontOfSize:[run[@"size"] doubleValue]],
			NSForegroundColorAttributeName : runColor(run),
			NSParagraphStyleAttributeName : para,
			NSBaselineOffsetAttributeName : title[@"baseline"],
		};
		[out appendAttributedString:[[NSAttributedString alloc] initWithString:run[@"text"] attributes:attrs]];
	}
	return out;
}

static void addItem(NSString *label, int tag) {
	NSMenuItem *m = [[NSMenuItem alloc] initWithTitle:label action:tag ? @selector(menuItemClicked:) : NULL keyEquivalent:@""];
	m.tag = tag;
	if (tag) m.target = target;
	else m.enabled = NO;
	[menu addItem:m];
}

void aidogMenuBarRender(const char *titleJSON, const char *fallback, const char *status, const char *quota, int running) {
	NSStatusBarButton *b = ensureButton();
	NSDictionary *title = [NSJSONSerialization JSONObjectWithData:[@(titleJSON) dataUsingEncoding:NSUTF8StringEncoding]
	                                                      options:0
	                                                        error:nil];
	// With data columns the logo is hidden and only the text shows.
	if ([title[@"runs"] count] == 0) {
		b.image = templateIcon();
		b.title = @"";
	} else {
		b.image = nil;
		b.title = @(fallback);
		b.attributedTitle = attributed(title);
	}
	menu = [NSMenu new];
	addItem(@(status), 0);
	if (quota[0]) addItem(@(quota), 0);
	[menu addItem:NSMenuItem.separatorItem];
	addItem(running ? @"Stop Proxy" : @"Start Proxy", 1);
	[menu addItem:NSMenuItem.separatorItem];
	addItem(@"Show Window", 2);
	addItem(@"Quit", 3);
}
