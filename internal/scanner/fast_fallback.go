//go:build !darwin

package scanner

import (
	"os"
	"path/filepath"
	"sync/atomic"
)

// readDirFastMode gracefully falls back to os.ReadDir on non-Darwin systems.
func (s *Scanner) readDirFastMode(dirPath string, currentPath *atomic.Value, trackProgress bool, onDir func(path string)) (int64, int64, int64, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return 0, 0, 0, err
	}

	var entriesCount int64
	var dirsCount int64
	var filesCount int64

	for _, e := range entries {
		entriesCount++
		name := e.Name()

		if e.IsDir() {
			dirsCount++
			if trackProgress && entriesCount%1024 == 0 {
				currentPath.Store(dirPath + string(os.PathSeparator) + name)
			}
			if onDir != nil {
				onDir(filepath.Join(dirPath, name))
			}
			continue
		}

		filesCount++
		if trackProgress && entriesCount%2048 == 0 {
			currentPath.Store(dirPath)
		}
	}

	return entriesCount, dirsCount, filesCount, nil
}
