#include <stdint.h>

void aidogHideOnDeactivate(uintptr_t window);
int aidogHookFileDrag(const char *className);
int aidogSwap(const char *a, const char *b);

// Test probes: cgo cannot live in a test file.
uintptr_t aidogNewProbe(const char *className);
int aidogProbeHides(uintptr_t probe);
void aidogProbeDrag(uintptr_t probe, const char *path);
int aidogProbeLastAnswer(uintptr_t probe);
