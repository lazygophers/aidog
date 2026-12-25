#include <stdlib.h>

void aidogMenuBarInstall(const void *icon, int iconLen);
void aidogMenuBarRender(const char *titleJSON, const char *fallback, const char *status, const char *quota, int running);
double aidogMeasure(const char *text, double size);
