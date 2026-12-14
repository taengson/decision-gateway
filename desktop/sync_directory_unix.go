//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
)

func syncParentDirectory(path string) error {
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
