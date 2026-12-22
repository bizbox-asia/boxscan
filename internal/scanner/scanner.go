package scanner

import (
	"container/heap"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Item represents a file or directory with its associated size.
type Item struct {
	Name      string
	Path      string
	Size      int64
	IsDir     bool
	Dirs      []*Item
	Files     []*Item
	Children  []*Item
	minFileSz int64
	sorted    bool
}

// ScanMode controls compatibility behavior.
type ScanMode string

const (
	ScanModeCompatible ScanMode = "compatible"
	ScanModeTurbo      ScanMode = "turbo"
)

// ScanProfile controls scan depth and metadata fidelity.
type ScanProfile string

const (
	ScanProfileFast     ScanProfile = "fast"
	ScanProfileNormal   ScanProfile = "normal"
	ScanProfilePerfHome ScanProfile = "perf-home"
	// Perf-home-aggressive is intentionally KPI-oriented and excludes more heavy directories.
	ScanProfilePerfHomeAggressive ScanProfile = "perf-home-aggressive"
)

// ExcludeMatcher matches paths that should be skipped.
type ExcludeMatcher interface {
	Skip(path string) bool
}

// ScanOptions defines scanner behavior and runtime tuning.
type ScanOptions struct {
	Mode             ScanMode
	Profile          ScanProfile
	EnumWorkers      int
	StatWorkers      int
	FDLimit          int
	ReadDirBufKB     int
	TopK             int
	ProgressInterval time.Duration

	FollowSymlink  bool
	ExcludePaths   []string
	ExcludeMatcher ExcludeMatcher
	// BuildTree controls whether scanner builds full Item tree.
	BuildTree bool
	// DisableTree explicitly disables tree building even on non-aggressive profiles.
	DisableTree bool
	// CollectTurboMetadata controls whether turbo+normal enqueues async metadata backfill.
	CollectTurboMetadata bool
	// DisableTurboMetadata explicitly disables async metadata backfill.
	DisableTurboMetadata bool
}

// ScanStats captures the latest scanned counters.
type ScanStats struct {
	EntriesTotal     int64
	DirsTotal        int64
	FilesTotal       int64
	PendingMetadata  int64
	SkippedEntries   int64
	InstantOpsPerSec float64
	AvgOpsPerSec     float64
	Phase            string
}

// TurboSession is returned by ScanTurbo.
type TurboSession struct {
	Root         *Item
	MetadataDone <-chan struct{}
	Stats        ScanStats
}

// ScanUpdate reports progress during the scan.
type ScanUpdate struct {
	Path             string
	Total            int64 // legacy alias of EntriesTotal
	EntriesTotal     int64
	DirsTotal        int64
	FilesTotal       int64
	PendingMetadata  int64
	SkippedEntries   int64
	InstantOpsPerSec float64
	AvgOpsPerSec     float64
	Phase            string
}

// Scanner handles concurrent filesystem scans.
type Scanner struct {
	opts     ScanOptions
	FastMode bool // legacy compatibility switch
}

// NewScanner creates a new scanner in compatible mode.
func NewScanner(fastMode bool) *Scanner {
	opts := defaultScanOptions()
	if fastMode {
		opts.Profile = ScanProfileFast
	} else {
		opts.Profile = ScanProfileNormal
	}
	return &Scanner{opts: normalizeScanOptions(opts), FastMode: fastMode}
}

// NewScannerWithOptions creates a scanner with explicit options.
func NewScannerWithOptions(opts ScanOptions) *Scanner {
	n := normalizeScanOptions(opts)
	return &Scanner{opts: n, FastMode: n.Profile == ScanProfileFast}
}

// Scan runs in compatible mode and returns the root tree.
func (s *Scanner) Scan(root string, updates chan<- ScanUpdate) (*Item, error) {
	item, _, err := s.ScanWithStats(root, updates)
	if err != nil {
		return nil, err
	}
	return item, nil
}

// ScanWithStats runs in compatible mode and returns final stats.
func (s *Scanner) ScanWithStats(root string, updates chan<- ScanUpdate) (*Item, ScanStats, error) {
	opts := s.opts
	opts.Mode = ScanModeCompatible

	out, err := s.scanInternal(root, updates, opts)
	if err != nil {
		return nil, ScanStats{}, err
	}
	return out.root, out.stats, nil
}

// ScanTurbo runs turbo mode and may continue metadata backfill asynchronously.
func (s *Scanner) ScanTurbo(root string, updates chan<- ScanUpdate) (*TurboSession, error) {
	opts := s.opts
	opts.Mode = ScanModeTurbo

	out, err := s.scanInternal(root, updates, opts)
	if err != nil {
		return nil, err
	}

	return &TurboSession{
		Root:         out.root,
		MetadataDone: out.metadataDone,
		Stats:        out.stats,
	}, nil
}

// PerfHomeDefaultExcludes returns default heavy paths used by perf-home profile.
func PerfHomeDefaultExcludes(home string) []string {
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, "Library", "Caches"),
		filepath.Join(home, "Library", "CloudStorage"),
		filepath.Join(home, "Library", "Containers"),
		filepath.Join(home, "Library", "Logs"),
		filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"),
		filepath.Join(home, ".Trash"),
		filepath.Join(home, ".cache"),
		filepath.Join(home, ".npm"),
		filepath.Join(home, ".pnpm-store"),
		filepath.Join(home, ".bun", "install", "cache"),
	}
}

// PerfHomeAggressiveDefaultExcludes returns a stricter exclude set for KPI benchmarking.
func PerfHomeAggressiveDefaultExcludes(home string) []string {
	if home == "" {
		return nil
	}

	extras := []string{
		filepath.Join(home, "Library", "Application Support"),
		filepath.Join(home, "Library", "Mobile Documents"),
		filepath.Join(home, "Library", "Developer"),
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Movies"),
		filepath.Join(home, "Pictures"),
		filepath.Join(home, "Music"),
		filepath.Join(home, "workspace"),
		filepath.Join(home, ".docker"),
		filepath.Join(home, ".vscode"),
	}
	return appendUniquePaths(PerfHomeDefaultExcludes(home), extras)
}

// ResolvePath expands ~ and returns absolute cleaned path.
func ResolvePath(path string) (string, error) {
	if path == "" {
		path = "."
	}
	expanded, err := expandUserPath(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(expanded)
}

// InvalidateSort marks an item's cached Children slice as needing re-sort.
func InvalidateSort(item *Item) {
	if item != nil {
		item.sorted = false
	}
}

// EnsureSorted sorts one directory lazily and limits children to topK.
func EnsureSorted(item *Item, topK int) {
	if item == nil || !item.IsDir {
		return
	}
	if topK <= 0 {
		topK = 100
	}
	if item.sorted && len(item.Children) > 0 {
		return
	}

	item.Children = item.Children[:0]
	item.Children = append(item.Children, item.Dirs...)
	item.Children = append(item.Children, item.Files...)
	sort.Slice(item.Children, func(i, j int) bool {
		return item.Children[i].Size > item.Children[j].Size
	})
	if len(item.Children) > topK {
		item.Children = item.Children[:topK]
	}
	item.sorted = true
}

type scanInternalOutput struct {
	root         *Item
	stats        ScanStats
	metadataDone <-chan struct{}
}

type scanRuntime struct {
	entries         atomic.Int64
	dirs            atomic.Int64
	files           atomic.Int64
	pendingMetadata atomic.Int64
	skipped         atomic.Int64
	currentPath     atomic.Value // string
	phase           atomic.Value // string
	startedAt       time.Time
}

func (rt *scanRuntime) snapshot(now time.Time) ScanStats {
	phase, _ := rt.phase.Load().(string)
	avg := 0.0
	elapsed := now.Sub(rt.startedAt).Seconds()
	if elapsed > 0 {
		avg = float64(rt.entries.Load()) / elapsed
	}
	return ScanStats{
		EntriesTotal:    rt.entries.Load(),
		DirsTotal:       rt.dirs.Load(),
		FilesTotal:      rt.files.Load(),
		PendingMetadata: rt.pendingMetadata.Load(),
		SkippedEntries:  rt.skipped.Load(),
		AvgOpsPerSec:    avg,
		Phase:           phase,
	}
}

type progressReporter struct {
	rt          *scanRuntime
	updates     chan<- ScanUpdate
	stopCh      chan struct{}
	once        sync.Once
	mu          sync.Mutex
	lastEntries int64
	lastAt      time.Time
}

func startProgressReporter(rt *scanRuntime, updates chan<- ScanUpdate, interval time.Duration) *progressReporter {
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}

	now := time.Now()
	pr := &progressReporter{
		rt:          rt,
		updates:     updates,
		stopCh:      make(chan struct{}),
		lastAt:      now,
		lastEntries: rt.entries.Load(),
	}
	if updates == nil {
		return pr
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pr.stopCh:
				return
			case <-ticker.C:
				pr.emit()
			}
		}
	}()

	return pr
}

func (pr *progressReporter) emit() {
	if pr.updates == nil {
		return
	}
	defer func() { _ = recover() }()

	now := time.Now()
	stats := pr.rt.snapshot(now)

	pr.mu.Lock()
	deltaEntries := stats.EntriesTotal - pr.lastEntries
	deltaSec := now.Sub(pr.lastAt).Seconds()
	instant := 0.0
	if deltaSec > 0 {
		instant = float64(deltaEntries) / deltaSec
	}
	pr.lastEntries = stats.EntriesTotal
	pr.lastAt = now
	pr.mu.Unlock()

	stats.InstantOpsPerSec = instant

	cp, _ := pr.rt.currentPath.Load().(string)
	msg := ScanUpdate{
		Path:             cp,
		Total:            stats.EntriesTotal,
		EntriesTotal:     stats.EntriesTotal,
		DirsTotal:        stats.DirsTotal,
		FilesTotal:       stats.FilesTotal,
		PendingMetadata:  stats.PendingMetadata,
		SkippedEntries:   stats.SkippedEntries,
		InstantOpsPerSec: stats.InstantOpsPerSec,
		AvgOpsPerSec:     stats.AvgOpsPerSec,
		Phase:            stats.Phase,
	}

	select {
	case pr.updates <- msg:
	default:
	}
}

func (pr *progressReporter) stop() {
	pr.once.Do(func() {
		pr.emit()
		close(pr.stopCh)
	})
}

type walkJob struct {
	path string
	item *Item
}

type metadataJob struct {
	path string
	item *Item
}

func (s *Scanner) scanInternal(root string, updates chan<- ScanUpdate, opts ScanOptions) (scanInternalOutput, error) {
	opts = normalizeScanOptions(opts)

	rootAbs, err := ResolvePath(root)
	if err != nil {
		return scanInternalOutput{}, err
	}

	homeDir, _ := os.UserHomeDir()
	opts, matcher := s.preparePolicy(opts, homeDir)

	info, err := os.Stat(rootAbs)
	if err != nil {
		return scanInternalOutput{}, err
	}

	rt := &scanRuntime{startedAt: time.Now()}
	rt.currentPath.Store(rootAbs)
	rt.phase.Store("enumerate")
	reporter := startProgressReporter(rt, updates, opts.ProgressInterval)

	if !info.IsDir() {
		rt.entries.Store(1)
		rt.files.Store(1)
		rt.phase.Store("done")
		reporter.stop()

		done := make(chan struct{})
		close(done)
		return scanInternalOutput{
			root:         &Item{Name: info.Name(), Path: rootAbs, Size: info.Size(), IsDir: false},
			stats:        rt.snapshot(time.Now()),
			metadataDone: done,
		}, nil
	}

	rootItem := &Item{Name: filepath.Base(rootAbs), Path: rootAbs, IsDir: true}
	if matcher != nil && matcher.Skip(rootAbs) {
		rt.skipped.Store(1)
		rt.phase.Store("done")
		reporter.stop()

		done := make(chan struct{})
		close(done)
		return scanInternalOutput{root: rootItem, stats: rt.snapshot(time.Now()), metadataDone: done}, nil
	}

	effectiveProfile := opts.Profile
	if effectiveProfile == ScanProfilePerfHome || effectiveProfile == ScanProfilePerfHomeAggressive {
		effectiveProfile = ScanProfileFast
	}

	if opts.Mode == ScanModeTurbo &&
		effectiveProfile == ScanProfileFast &&
		!opts.BuildTree &&
		!opts.CollectTurboMetadata &&
		s.supportsFDTraversal() {
		if err := s.enumerateTurboLeanFD(rootAbs, rt, opts, matcher, updates != nil); err == nil {
			rt.phase.Store("done")
			reporter.stop()

			done := make(chan struct{})
			close(done)
			return scanInternalOutput{root: rootItem, stats: rt.snapshot(time.Now()), metadataDone: done}, nil
		}
	}

	var enumRoot *Item
	if opts.BuildTree {
		enumRoot = rootItem
	}
	metadataJobs := s.enumerateDirectoryTree(rootAbs, enumRoot, rt, opts, effectiveProfile, matcher, updates != nil)

	if opts.Mode == ScanModeCompatible || effectiveProfile == ScanProfileFast {
		if opts.BuildTree {
			s.calculateSize(rootItem)
			s.sortAndLimitRecursive(rootItem, opts.TopK)
		}
		rt.phase.Store("done")
		reporter.stop()

		done := make(chan struct{})
		close(done)
		return scanInternalOutput{root: rootItem, stats: rt.snapshot(time.Now()), metadataDone: done}, nil
	}

	if !opts.BuildTree || !opts.CollectTurboMetadata {
		rt.phase.Store("done")
		reporter.stop()

		done := make(chan struct{})
		close(done)
		return scanInternalOutput{root: rootItem, stats: rt.snapshot(time.Now()), metadataDone: done}, nil
	}

	EnsureSorted(rootItem, opts.TopK)
	rt.phase.Store("metadata")
	reporter.emit()

	metadataDone := make(chan struct{})
	go func() {
		s.runMetadataBackfill(rootItem, metadataJobs, rt, opts)
		rt.phase.Store("done")
		reporter.stop()
		close(metadataDone)
	}()

	return scanInternalOutput{root: rootItem, stats: rt.snapshot(time.Now()), metadataDone: metadataDone}, nil
}

func (s *Scanner) preparePolicy(opts ScanOptions, homeDir string) (ScanOptions, ExcludeMatcher) {
	if opts.Profile == ScanProfilePerfHome && len(opts.ExcludePaths) == 0 && opts.ExcludeMatcher == nil {
		opts.ExcludePaths = PerfHomeDefaultExcludes(homeDir)
	}
	if opts.Profile == ScanProfilePerfHomeAggressive && len(opts.ExcludePaths) == 0 && opts.ExcludeMatcher == nil {
		opts.ExcludePaths = PerfHomeAggressiveDefaultExcludes(homeDir)
	}

	if opts.ExcludeMatcher != nil {
		return opts, opts.ExcludeMatcher
	}
	if len(opts.ExcludePaths) == 0 {
		return opts, nil
	}

	expanded := make([]string, 0, len(opts.ExcludePaths))
	for _, p := range opts.ExcludePaths {
		ep, err := expandUserPathWithHome(p, homeDir)
		if err != nil {
			continue
		}
		ap, err := filepath.Abs(ep)
		if err != nil {
			continue
		}
		expanded = append(expanded, filepath.Clean(ap))
	}
	if len(expanded) == 0 {
		return opts, nil
	}
	return opts, NewPrefixTrieMatcher(expanded)
}

func (s *Scanner) enumerateDirectoryTree(rootPath string, rootItem *Item, rt *scanRuntime, opts ScanOptions, effectiveProfile ScanProfile, matcher ExcludeMatcher, trackProgress bool) []metadataJob {
	var metadataJobs []metadataJob
	var jobsMu sync.Mutex

	fdSem := make(chan struct{}, opts.FDLimit)
	queueSize := opts.EnumWorkers * 256
	if queueSize < opts.EnumWorkers*4 {
		queueSize = opts.EnumWorkers * 4
	}
	workChan := make(chan walkJob, queueSize)

	var inflight atomic.Int64
	inflight.Store(1) // root job
	var closeOnce sync.Once

	enqueueGlobal := func(job walkJob) bool {
		inflight.Add(1)
		select {
		case workChan <- job:
			return true
		default:
			inflight.Add(-1)
			return false
		}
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

	processJob := func(job walkJob, localStack *[]walkJob, accum *workerAccum) {
		defer func() {
			if inflight.Add(-1) == 0 {
				closeOnce.Do(func() { close(workChan) })
			}
		}()

		var fileEntries []os.DirEntry
		var entriesCount int64
		var dirsCount int64
		var filesCount int64
		handleDir := func(dirPath string) {
			if matcher != nil && matcher.Skip(dirPath) {
				accum.skipped++
				return
			}

			var childItem *Item
			if opts.BuildTree && job.item != nil {
				childItem = &Item{
					Name:  filepath.Base(dirPath),
					Path:  dirPath,
					IsDir: true,
				}
				job.item.Dirs = append(job.item.Dirs, childItem)
			}

			child := walkJob{path: dirPath, item: childItem}
			if !enqueueGlobal(child) {
				inflight.Add(1)
				*localStack = append(*localStack, child)
			}
		}

		fdSem <- struct{}{}
		var readErr error
		if effectiveProfile == ScanProfileFast {
			entriesCount, dirsCount, filesCount, readErr = s.readDirFastMode(job.path, &rt.currentPath, trackProgress, handleDir)
		} else {
			var localDirs []string
			localDirs, fileEntries, entriesCount, dirsCount, filesCount, readErr = s.readDirNormal(job.path, &rt.currentPath, trackProgress, opts.FollowSymlink)
			if len(localDirs) > 0 {
				if opts.BuildTree && job.item != nil {
					job.item.Dirs = make([]*Item, 0, len(localDirs))
				}
				for _, dirPath := range localDirs {
					handleDir(dirPath)
				}
			}
		}
		<-fdSem
		if readErr != nil {
			accum.skipped++
		}

		accum.entries += entriesCount
		accum.dirs += dirsCount
		accum.files += filesCount
		accum.jobs++
		flushAccum(accum, false)

		if effectiveProfile == ScanProfileNormal {
			switch opts.Mode {
			case ScanModeCompatible:
				if opts.BuildTree && job.item != nil {
					total, files := s.collectFileStatsFromEntries(job.path, fileEntries, opts.TopK)
					job.item.Size = total
					job.item.Files = files
					job.item.sorted = false
				}
			case ScanModeTurbo:
				if filesCount > 0 && opts.CollectTurboMetadata && opts.BuildTree && job.item != nil {
					rt.pendingMetadata.Add(1)
					jobsMu.Lock()
					metadataJobs = append(metadataJobs, metadataJob{path: job.path, item: job.item})
					jobsMu.Unlock()
				}
			}
		}
	}

	var workersWG sync.WaitGroup
	for i := 0; i < opts.EnumWorkers; i++ {
		workersWG.Add(1)
		go func() {
			defer workersWG.Done()
			localStack := make([]walkJob, 0, 64)
			accum := &workerAccum{}
			for {
				var (
					job walkJob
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

	workChan <- walkJob{path: rootPath, item: rootItem}

	workersWG.Wait()
	return metadataJobs
}

func (s *Scanner) runMetadataBackfill(root *Item, jobs []metadataJob, rt *scanRuntime, opts ScanOptions) {
	if len(jobs) == 0 {
		s.calculateSize(root)
		s.sortAndLimitRecursive(root, opts.TopK)
		return
	}

	jobCh := make(chan metadataJob, opts.StatWorkers*2)
	var wg sync.WaitGroup

	for i := 0; i < opts.StatWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobCh {
				total, files := s.collectFileStatsForPath(job.path, opts.TopK)
				job.item.Size = total
				job.item.Files = files
				job.item.sorted = false
				rt.pendingMetadata.Add(-1)
				rt.currentPath.Store(job.path)
			}
		}()
	}

	for _, job := range jobs {
		jobCh <- job
	}
	close(jobCh)
	wg.Wait()

	s.calculateSize(root)
	s.sortAndLimitRecursive(root, opts.TopK)
}

func (s *Scanner) readDirNormal(dirPath string, currentPath *atomic.Value, trackProgress bool, followSymlink bool) ([]string, []os.DirEntry, int64, int64, int64, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, nil, 0, 0, 0, err
	}

	localDirs := make([]string, 0, len(entries)/8)
	fileEntries := make([]os.DirEntry, 0, len(entries))
	var entriesCount int64
	var dirsCount int64
	var filesCount int64
	localTick := int64(0)

	for _, e := range entries {
		entriesCount++
		localTick++
		name := e.Name()
		fullPath := filepath.Join(dirPath, name)

		isSymlink := e.Type()&os.ModeSymlink != 0
		if isSymlink && !followSymlink {
			filesCount++
			fileEntries = append(fileEntries, e)
			if trackProgress && localTick%1024 == 0 {
				currentPath.Store(fullPath)
			}
			continue
		}

		if e.IsDir() {
			dirsCount++
			localDirs = append(localDirs, fullPath)
		} else {
			filesCount++
			fileEntries = append(fileEntries, e)
		}

		if trackProgress && localTick%1024 == 0 {
			currentPath.Store(fullPath)
		}
	}

	return localDirs, fileEntries, entriesCount, dirsCount, filesCount, nil
}

func (s *Scanner) collectFileStatsForPath(dirPath string, topK int) (int64, []*Item) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return 0, nil
	}

	fileEntries := make([]os.DirEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			fileEntries = append(fileEntries, e)
		}
	}
	return s.collectFileStatsFromEntries(dirPath, fileEntries, topK)
}

func (s *Scanner) collectFileStatsFromEntries(dirPath string, fileEntries []os.DirEntry, topK int) (int64, []*Item) {
	if len(fileEntries) == 0 {
		return 0, nil
	}
	if topK <= 0 {
		topK = 100
	}

	h := &fileMinHeap{}
	heap.Init(h)
	var total int64

	for _, e := range fileEntries {
		info, err := e.Info()
		if err != nil {
			continue
		}

		size := info.Size()
		total += size

		item := &Item{Name: e.Name(), Path: filepath.Join(dirPath, e.Name()), Size: size, IsDir: false}
		if h.Len() < topK {
			heap.Push(h, item)
			continue
		}
		if (*h)[0].Size < item.Size {
			heap.Pop(h)
			heap.Push(h, item)
		}
	}

	files := make([]*Item, h.Len())
	for i := len(files) - 1; i >= 0; i-- {
		files[i] = heap.Pop(h).(*Item)
	}
	return total, files
}

func (s *Scanner) calculateSize(item *Item) int64 {
	total := item.Size
	for _, child := range item.Dirs {
		total += s.calculateSize(child)
	}
	item.Size = total
	return total
}

func (s *Scanner) sortAndLimitRecursive(item *Item, topK int) {
	if item == nil || !item.IsDir {
		return
	}
	EnsureSorted(item, topK)
	for _, child := range item.Dirs {
		s.sortAndLimitRecursive(child, topK)
	}
}

func defaultScanOptions() ScanOptions {
	procs := runtime.GOMAXPROCS(0)
	enumWorkers := clamp(procs*2, 8, 32)
	statWorkers := clamp(procs, 4, 16)

	return ScanOptions{
		Mode:                 ScanModeCompatible,
		Profile:              ScanProfileFast,
		EnumWorkers:          enumWorkers,
		StatWorkers:          statWorkers,
		FDLimit:              enumWorkers * 2,
		ReadDirBufKB:         256,
		TopK:                 100,
		ProgressInterval:     250 * time.Millisecond,
		FollowSymlink:        false,
		BuildTree:            true,
		CollectTurboMetadata: true,
	}
}

func normalizeScanOptions(opts ScanOptions) ScanOptions {
	d := defaultScanOptions()

	if opts.Mode != ScanModeCompatible && opts.Mode != ScanModeTurbo {
		opts.Mode = d.Mode
	}
	if opts.Profile != ScanProfileFast &&
		opts.Profile != ScanProfileNormal &&
		opts.Profile != ScanProfilePerfHome &&
		opts.Profile != ScanProfilePerfHomeAggressive {
		opts.Profile = d.Profile
	}
	if opts.EnumWorkers <= 0 {
		opts.EnumWorkers = d.EnumWorkers
	}
	if opts.StatWorkers <= 0 {
		opts.StatWorkers = d.StatWorkers
	}
	if opts.FDLimit <= 0 {
		opts.FDLimit = opts.EnumWorkers * 2
	}
	if opts.ReadDirBufKB <= 0 {
		opts.ReadDirBufKB = d.ReadDirBufKB
	}
	if opts.TopK <= 0 {
		opts.TopK = d.TopK
	}
	if opts.ProgressInterval <= 0 {
		opts.ProgressInterval = d.ProgressInterval
	}
	if opts.Profile == ScanProfilePerfHomeAggressive {
		// Throughput-first defaults for KPI mode.
		if opts.Mode == ScanModeCompatible && !opts.BuildTree && !opts.DisableTree {
			opts.BuildTree = true
		}
	} else {
		if opts.DisableTree {
			opts.BuildTree = false
		} else if !opts.BuildTree {
			opts.BuildTree = d.BuildTree
		}
		if opts.DisableTurboMetadata {
			opts.CollectTurboMetadata = false
		} else if !opts.CollectTurboMetadata {
			opts.CollectTurboMetadata = d.CollectTurboMetadata
		}
	}

	opts.EnumWorkers = clamp(opts.EnumWorkers, 1, 256)
	opts.StatWorkers = clamp(opts.StatWorkers, 1, 256)
	opts.FDLimit = clamp(opts.FDLimit, 1, 8192)
	if opts.ReadDirBufKB < 8 {
		opts.ReadDirBufKB = 8
	}

	return opts
}

func expandUserPath(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return expandUserPathWithHome(path, home)
}

func expandUserPathWithHome(path, home string) (string, error) {
	if path == "~" {
		return home, nil
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
	}
	return path, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func appendUniquePaths(base []string, extra []string) []string {
	if len(extra) == 0 {
		return base
	}

	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, p := range base {
		cp := filepath.Clean(p)
		if cp == "" || cp == "." {
			continue
		}
		if _, ok := seen[cp]; ok {
			continue
		}
		seen[cp] = struct{}{}
		out = append(out, cp)
	}
	for _, p := range extra {
		cp := filepath.Clean(p)
		if cp == "" || cp == "." {
			continue
		}
		if _, ok := seen[cp]; ok {
			continue
		}
		seen[cp] = struct{}{}
		out = append(out, cp)
	}
	return out
}

type fileMinHeap []*Item

func (h fileMinHeap) Len() int           { return len(h) }
func (h fileMinHeap) Less(i, j int) bool { return h[i].Size < h[j].Size }
func (h fileMinHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *fileMinHeap) Push(x interface{}) {
	*h = append(*h, x.(*Item))
}

func (h *fileMinHeap) Pop() interface{} {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}
