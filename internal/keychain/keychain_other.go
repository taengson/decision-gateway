//go:build !darwin || !cgo

package keychain

import "errors"

func Store(string, string) error {
	return errors.New("Keychain은 macOS에서 사용할 수 있습니다")
}
func Read(string) (string, error) {
	return "", errors.New("Keychain은 macOS에서 사용할 수 있습니다")
}
