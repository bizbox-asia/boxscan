//go:build darwin

package scanner

import (
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

var dirBufPools sync.Map // map[int]*sync.Pool

func getDirBufPool(size int) *sync.Pool {
	if p, ok := dirBufPools.Load(size); ok {
		return p.(*sync.Pool)
	}
	created := &sync.Pool{
		New: func() interface{} {
			return make([]byte, size)
		},
	}
	actual, _ := dirBufPools.LoadOrStore(size, created)
	return actual.(*sync.Pool)
}

func (s *Scanner) readDirFastFD(fd int, dirPath string, currentPath *atomic.Value, trackProgress bool, onDir func(name string)) (int64, int64, int64, error) {
	bufSize := s.opts.ReadDirBufKB * 1024
	if bufSize < 8*1024 {
		bufSize = 8 * 1024
	}
	pool := getDirBufPool(bufSize)
	buf := pool.Get().([]byte)
	defer pool.Put(buf)

	var entriesCount int64
	var dirsCount int64
	var filesCount int64
	var basep int64
	sep := string(os.PathSeparator)

	for {
		// SYS_GETDIRENTRIES64 is syscall number 344 on macOS.
		r1, _, errno := syscall.Syscall6(
			344,
			uintptr(fd),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(unsafe.Pointer(&basep)),
			0,
			0,
		)
		if errno != 0 {
			return entriesCount, dirsCount, filesCount, errno
		}
		if r1 == 0 {
			break
		}

		n := int(r1)
		bufp := 0
		for bufp < n {
			dirent := (*unix.Dirent)(unsafe.Pointer(&buf[bufp]))
			if dirent.Reclen == 0 {
				break
			}
			bufp += int(dirent.Reclen)

			if dirent.Ino == 0 {
				continue
			}

			namlen := int(dirent.Namlen)
			if namlen == 0 {
				continue
			}

			nameBytes := (*[1024]byte)(unsafe.Pointer(&dirent.Name))[:namlen:namlen]
			if namlen == 1 && nameBytes[0] == '.' {
				continue
			}
			if namlen == 2 && nameBytes[0] == '.' && nameBytes[1] == '.' {
				continue
			}

			entriesCount++
			isDir := dirent.Type == unix.DT_DIR
			var nameStr string
			if !isDir && (dirent.Type == unix.DT_UNKNOWN || (s.opts.FollowSymlink && dirent.Type == unix.DT_LNK)) {
				nameStr = string(nameBytes)
				var st unix.Stat_t
				flags := unix.AT_SYMLINK_NOFOLLOW
				if s.opts.FollowSymlink {
					flags = 0
				}
				if err := unix.Fstatat(fd, nameStr, &st, flags); err == nil {
					isDir = (st.Mode & unix.S_IFMT) == unix.S_IFDIR
				}
			}
			if isDir {
				dirsCount++
				if nameStr == "" {
					nameStr = string(nameBytes)
				}
				if trackProgress && entriesCount%1024 == 0 {
					currentPath.Store(dirPath + sep + nameStr)
				}
				if onDir != nil {
					onDir(nameStr)
				}
				continue
			}

			filesCount++
			if trackProgress && entriesCount%2048 == 0 {
				currentPath.Store(dirPath)
			}
		}
	}

	return entriesCount, dirsCount, filesCount, nil
}

// readDirFastMode reads a directory with raw getdirentries64 syscalls to maximize enumerate throughput.
func (s *Scanner) readDirFastMode(dirPath string, currentPath *atomic.Value, trackProgress bool, onDir func(path string)) (int64, int64, int64, error) {
	fd, err := unix.Open(dirPath, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return 0, 0, 0, err
	}
	defer unix.Close(fd)

	sep := string(os.PathSeparator)
	return s.readDirFastFD(fd, dirPath, currentPath, trackProgress, func(name string) {
		if onDir != nil {
			onDir(dirPath + sep + name)
		}
	})
}
