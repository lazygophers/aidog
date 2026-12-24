#include <CoreServices/CoreServices.h>
#include <stdlib.h>
#include "_cgo_export.h"

typedef struct {
	FSEventStreamRef stream;
	dispatch_queue_t queue;
} aidogWatch;

static void onEvents(ConstFSEventStreamRef stream, void *info, size_t n, void *paths,
                     const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	char **p = paths;
	for (size_t i = 0; i < n; i++) {
		aidogFSEvent((uintptr_t)info, p[i]);
	}
}

static void drained(void *unused) {}

void *aidogFSStart(const char *root, uintptr_t handle) {
	CFStringRef path = CFStringCreateWithCString(NULL, root, kCFStringEncodingUTF8);
	if (path == NULL) {
		return NULL;
	}
	CFArrayRef list = CFArrayCreate(NULL, (const void **)&path, 1, &kCFTypeArrayCallBacks);
	FSEventStreamContext ctx = {0, (void *)handle, NULL, NULL, NULL};
	FSEventStreamRef stream = FSEventStreamCreate(NULL, onEvents, &ctx, list,
		kFSEventStreamEventIdSinceNow, 0.0,
		kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagNoDefer);
	CFRelease(list);
	CFRelease(path);
	if (stream == NULL) {
		return NULL;
	}
	aidogWatch *w = malloc(sizeof(*w));
	w->stream = stream;
	w->queue = dispatch_queue_create("aidog.fsevents", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(stream, w->queue);
	if (!FSEventStreamStart(stream)) {
		FSEventStreamInvalidate(stream);
		FSEventStreamRelease(stream);
		dispatch_release(w->queue);
		free(w);
		return NULL;
	}
	return w;
}

void aidogFSStop(void *watch) {
	aidogWatch *w = watch;
	FSEventStreamStop(w->stream);
	FSEventStreamInvalidate(w->stream);
	FSEventStreamRelease(w->stream);
	// Wait for a callback already running, so that its handle can be deleted.
	dispatch_sync_f(w->queue, NULL, drained);
	dispatch_release(w->queue);
	free(w);
}
