//go:build ios

package main

/*
#cgo CFLAGS: -x objective-c -fmodules -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

static char* meronpan_ios_bundle_resource_path(void) {
	@autoreleasepool {
		NSString *path = [[NSBundle mainBundle] resourcePath];
		if (path == nil) {
			return NULL;
		}
		const char *utf8 = [path UTF8String];
		if (utf8 == NULL) {
			return NULL;
		}
		return strdup(utf8);
	}
}
*/
import "C"

import (
	"path/filepath"
	"unsafe"
)

// On iOS, Bergamot WASM + fastText LID runtime files are packaged inside
// <App>.app/bergamot-runtime/ and served directly by bergamot.AssetHandler
// without copying them into Go heap or Application Support.
func mobileBundledRuntimeDir() string {
	cPath := C.meronpan_ios_bundle_resource_path()
	if cPath == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cPath))
	return filepath.Join(C.GoString(cPath), "bergamot-runtime")
}
