package apikey

import (
	"errors"
	"strings"
)

// Normalize removes incidental surrounding whitespace from a pasted credential.
// Credentials are sent as an HTTP Bearer token and must fit on a header line.
func Normalize(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("API 키를 입력해 주세요")
	}
	if len(value) > 4096 {
		return "", errors.New("API 키는 4096바이트 이하여야 합니다")
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 33 || value[i] > 126 {
			return "", errors.New("API 키에 공백, 줄바꿈 또는 사용할 수 없는 문자가 포함되어 있습니다")
		}
	}
	return value, nil
}
