//go:build darwin && cgo

package keychain

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>

static OSStatus store(const char *account, const char *value) {
    return SecKeychainAddGenericPassword(NULL, 22, "local.decision-gateway", (UInt32)strlen(account), account, (UInt32)strlen(value), value, NULL);
}
static OSStatus fetch(const char *account, UInt32 *length, void **data) {
    return SecKeychainFindGenericPassword(NULL, 22, "local.decision-gateway", (UInt32)strlen(account), account, length, data, NULL);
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
	var length C.UInt32
	var data unsafe.Pointer
	if C.fetch(a, &length, &data) != 0 {
		return "", errors.New("Keychain API 키를 읽지 못했습니다")
	}
	defer C.SecKeychainItemFreeContent(nil, data)
	return C.GoStringN((*C.char)(data), C.int(length)), nil
}
