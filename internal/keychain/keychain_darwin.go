//go:build darwin && cgo

package keychain

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>

static CFMutableDictionaryRef query(const char *account) {
    CFStringRef name = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
    if (!name) return NULL;
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    if (q) {
        CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
        CFDictionarySetValue(q, kSecAttrService, CFSTR("local.decision-gateway"));
        CFDictionarySetValue(q, kSecAttrAccount, name);
    }
    CFRelease(name);
    return q;
}
static OSStatus store(const char *account, const char *value) {
    CFMutableDictionaryRef q = query(account);
    if (!q) return errSecAllocate;
    CFDataRef data = CFDataCreate(NULL, (const UInt8 *)value, (CFIndex)strlen(value));
    if (!data) { CFRelease(q); return errSecAllocate; }
    CFDictionarySetValue(q, kSecValueData, data);
    OSStatus status = SecItemAdd(q, NULL);
    CFRelease(data); CFRelease(q);
    return status;
}
static OSStatus fetch(const char *account, CFDataRef *data) {
    CFMutableDictionaryRef q = query(account);
    if (!q) return errSecAllocate;
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
    OSStatus status = SecItemCopyMatching(q, (CFTypeRef *)data);
    CFRelease(q);
    return status;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func Store(ref, value string) error {
	a, v := C.CString(ref), C.CString(value)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(v))
	if C.store(a, v) != 0 {
		return errors.New("Keychain에 API 키를 저장하지 못했습니다")
	}
	return nil
}
func Read(ref string) (string, error) {
	a := C.CString(ref)
	defer C.free(unsafe.Pointer(a))
	var data C.CFDataRef
	if C.fetch(a, &data) != 0 {
		return "", errors.New("Keychain API 키를 읽지 못했습니다")
	}
	defer C.CFRelease(C.CFTypeRef(data))
	return C.GoStringN((*C.char)(unsafe.Pointer(C.CFDataGetBytePtr(data))), C.int(C.CFDataGetLength(data))), nil
}
