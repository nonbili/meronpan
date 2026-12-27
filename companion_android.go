//go:build android

package main

/*
#include <jni.h>

static inline jsize meronpanArrayLength(JNIEnv *env, jbyteArray array) {
	return array == NULL ? 0 : (*env)->GetArrayLength(env, array);
}

static inline void meronpanReadArray(JNIEnv *env, jbyteArray array, jsize length, void *out) {
	(*env)->GetByteArrayRegion(env, array, 0, length, (jbyte *)out);
}

static inline jbyteArray meronpanNewArray(JNIEnv *env, const void *data, jsize length) {
	jbyteArray array = (*env)->NewByteArray(env, length);
	if (array != NULL && length > 0) {
		(*env)->SetByteArrayRegion(env, array, 0, length, (const jbyte *)data);
	}
	return array;
}
*/
import "C"

import (
	"path/filepath"
	"sync/atomic"
	"unsafe"

	"github.com/nonbili/meronpan/companion"
)

// The service can start without the Wails app, which is what usually knows the
// files directory, so TranslationService.java passes it.
var companionFilesDir atomic.Pointer[string]

var companionService = companion.NewService(func() companion.Engine {
	// The same directories as appStateDir and mobileBundledRuntimeDir.
	dir := filepath.Join(*companionFilesDir.Load(), "meronpan")
	return sharedMobileEngine(dir, filepath.Join(dir, "bergamot", "runtime"))
})

func jniBytes(env *C.JNIEnv, array C.jbyteArray) []byte {
	length := C.meronpanArrayLength(env, array)
	if length == 0 {
		return nil
	}
	out := make([]byte, int(length))
	C.meronpanReadArray(env, array, length, unsafe.Pointer(&out[0]))
	return out
}

//export Java_jp_nonbili_meronpan_TranslationService_nativeCall
func Java_jp_nonbili_meronpan_TranslationService_nativeCall(env *C.JNIEnv, _class C.jclass, filesDir, method, payload C.jbyteArray, metered C.jboolean) C.jbyteArray {
	dir := string(jniBytes(env, filesDir))
	companionFilesDir.Store(&dir)
	// Replies are JSON objects, so never empty.
	reply := companionService.Handle(string(jniBytes(env, method)), jniBytes(env, payload), metered != 0)
	return C.meronpanNewArray(env, unsafe.Pointer(&reply[0]), C.jsize(len(reply)))
}

//export Java_jp_nonbili_meronpan_TranslationService_nativeCancelAll
func Java_jp_nonbili_meronpan_TranslationService_nativeCancelAll(_env *C.JNIEnv, _class C.jclass) {
	companionService.CancelAll()
}
