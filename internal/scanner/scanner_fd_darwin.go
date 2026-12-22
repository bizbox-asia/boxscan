//go:build darwin

package scanner

import (
	"bytes"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

type fdPathRef struct {
	absolute string
}

func materializePath(ref *fdPathRef) string {
	if ref == nil {
		return ""
	}
	return ref.absolute
}

func fdPathFromFD(fd int) (string, error) {
	buf := make([]byte, 4096)
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", errno
	}
	n := bytes.IndexByte(buf, 0)
	if n < 0 {
		n = len(buf)
	}
	return string(buf[:n]), nil
}

func (s *Scanner) supportsFDTraversal() bool {
	return true
}

func (s *Scanner) enumerateTurboLeanFD(rootPath string, rt *scanRuntime, opts ScanOptions, matcher ExcludeMatcher, trackProgress bool) error {
	type fdWalkJob struct {
		fd         int
		pathRef    *fdPathRef
		matchState *trieNode
	}

	type workerAccum struct {
		entries int64
		dirs    int64
		files   int64
		skipped int64
		jobs    int
	}

	flushAccum := func(accum *workerAccum, force bool) {
		if !force && accum.jobs < 64 {
			return
		}
		if accum.entries != 0 {
			rt.entries.Add(accum.entries)
			accum.entries = 0
		}
		if accum.dirs != 0 {
			rt.dirs.Add(accum.dirs)
			accum.dirs = 0
		}
		if accum.files != 0 {
			rt.files.Add(accum.files)
			accum.files = 0
		}
		if accum.skipped != 0 {
			rt.skipped.Add(accum.skipped)
			accum.skipped = 0
		}
		accum.jobs = 0
	}

	fdLimit := opts.FDLimit
	if fdLimit < opts.EnumWorkers+2 {
		fdLimit = opts.EnumWorkers + 2
	}
	fdTokens := make(chan struct{}, fdLimit)

	acquireFD := func() {
		fdTokens <- struct{}{}
	}
	tryAcquireFD := func() bool {
		select {
		case fdTokens <- struct{}{}:
			return true
		default:
			return false
		}
	}
	releaseFD := func() {
		<-fdTokens
	}

	rootPath = filepath.Clean(rootPath)

	var trieMatcher *PrefixTrieMatcher
	var rootMatchState *trieNode
	if tm, ok := matcher.(*PrefixTrieMatcher); ok {
		trieMatcher = tm
		rootMatchState = trieMatcher.stateForPath(rootPath)
		if rootMatchState != nil && rootMatchState.terminal {
			return nil
		}
	} else if matcher != nil && matcher.Skip(rootPath) {
		return nil
	}

	acquireFD()
	rootFD, err := unix.Open(rootPath, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		releaseFD()
		return err
	}

	queueSize := opts.EnumWorkers * 256
	if queueSize < opts.EnumWorkers*4 {
		queueSize = opts.EnumWorkers * 4
	}
	workChan := make(chan fdWalkJob, queueSize)

	var inflight atomic.Int64
	inflight.Store(1)
	var closeOnce sync.Once

	enqueueGlobal := func(job fdWalkJob) bool {
		inflight.Add(1)
		select {
		case workChan <- job:
			return true
		default:
			inflight.Add(-1)
			return false
		}
	}

	processJob := func(job fdWalkJob, localStack *[]fdWalkJob, accum *workerAccum) {
		defer func() {
			if job.fd >= 0 {
				_ = unix.Close(job.fd)
				releaseFD()
			}
			if inflight.Add(-1) == 0 {
				closeOnce.Do(func() { close(workChan) })
			}
		}()

		var (
			dirPath   string
			pathReady bool
		)
		ensureDirPath := func() string {
			if pathReady {
				return dirPath
			}
			pathReady = true
			if job.pathRef != nil {
				dirPath = materializePath(job.pathRef)
				return dirPath
			}
			if job.fd >= 0 {
				p, pathErr := fdPathFromFD(job.fd)
				if pathErr == nil {
					dirPath = p
				}
			}
			return dirPath
		}

		if trackProgress {
			_ = ensureDirPath()
		}

		if job.fd < 0 {
			dirPath = materializePath(job.pathRef)
			if dirPath == "" {
				return
			}
			acquireFD()
			fd, openErr := unix.Open(dirPath, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if openErr != nil {
				releaseFD()
				accum.skipped++
				return
			}
			job.fd = fd
		}

		handleDir := func(name string) {
			child := fdWalkJob{fd: -1}

			if trieMatcher != nil {
				nextState, skip := trieMatcher.nextState(job.matchState, name)
				if skip {
					accum.skipped++
					return
				}
				child.matchState = nextState
			}

			childPath := ""
			if matcher != nil && trieMatcher == nil {
				base := ensureDirPath()
				if base == "" {
					return
				}
				childPath = filepath.Join(base, name)
				if matcher.Skip(childPath) {
					accum.skipped++
					return
				}
				child.pathRef = &fdPathRef{absolute: childPath}
			}

			if tryAcquireFD() {
				childFD, openErr := unix.Openat(job.fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
				if openErr == nil {
					child.fd = childFD
				} else {
					releaseFD()
				}
			}

			if child.fd < 0 || trackProgress {
				if childPath == "" {
					base := ensureDirPath()
					if base != "" {
						childPath = filepath.Join(base, name)
					} else if child.fd < 0 {
						return
					}
				}
				if childPath != "" {
					child.pathRef = &fdPathRef{absolute: childPath}
				}
			}

			if !enqueueGlobal(child) {
				inflight.Add(1)
				*localStack = append(*localStack, child)
			}
		}

		progressPath := ""
		if trackProgress {
			progressPath = ensureDirPath()
		}
		entriesCount, dirsCount, filesCount, readErr := s.readDirFastFD(job.fd, progressPath, &rt.currentPath, trackProgress, handleDir)
		if readErr != nil {
			accum.skipped++
		}
		accum.entries += entriesCount
		accum.dirs += dirsCount
		accum.files += filesCount
		accum.jobs++
		flushAccum(accum, false)
	}

	var workersWG sync.WaitGroup
	for i := 0; i < opts.EnumWorkers; i++ {
		workersWG.Add(1)
		go func() {
			defer workersWG.Done()
			localStack := make([]fdWalkJob, 0, 64)
			accum := &workerAccum{}
			for {
				var (
					job fdWalkJob
					ok  bool
				)
				if n := len(localStack); n > 0 {
					job = localStack[n-1]
					localStack = localStack[:n-1]
				} else {
					job, ok = <-workChan
					if !ok {
						flushAccum(accum, true)
						return
					}
				}
				processJob(job, &localStack, accum)
			}
		}()
	}

	workChan <- fdWalkJob{
		fd:         rootFD,
		matchState: rootMatchState,
	}
	workersWG.Wait()
	return nil
}
