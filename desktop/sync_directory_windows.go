package desktop

// Windows does not support syncing a directory through os.File.Sync.
func syncParentDirectory(path string) error { return nil }
