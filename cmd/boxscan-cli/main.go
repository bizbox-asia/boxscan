package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"runtime/pprof"
	"sort"
	"strings"
	"time"

	"github.com/bizbox-asia/boxscan/internal/scanner"
)

func main() {
	pathPtr := flag.String("path", "~", "Path to scan")
	fastPtr := flag.Bool("fast", true, "Legacy shortcut: use fast profile")
	modePtr := flag.String("mode", string(scanner.ScanModeCompatible), "Scan mode: compatible|turbo")
	profilePtr := flag.String("profile", "", "Scan profile: fast|normal|perf-home|perf-home-aggressive (default derives from -fast)")
	enumWorkersPtr := flag.Int("enum-workers", 0, "Directory enumeration workers")
	statWorkersPtr := flag.Int("stat-workers", 0, "Metadata workers")
	fdLimitPtr := flag.Int("fd-limit", 0, "File descriptor semaphore limit")
	readDirBufKBPtr := flag.Int("readdir-buf-kb", 0, "Darwin getdirentries buffer size (KB)")
	topKPtr := flag.Int("topk", 0, "Top entries per directory")
	progressMSPtr := flag.Int("progress-ms", 250, "Progress update interval in ms")
	followSymlinkPtr := flag.Bool("follow-symlink", false, "Follow symlink directories")
	excludeDefaultHomePtr := flag.Bool("exclude-default-home", false, "Apply perf-home default excludes")
	buildTreePtr := flag.Bool("build-tree", true, "Build full tree (set false for lean KPI enumerate)")
	collectTurboMetadataPtr := flag.Bool("collect-turbo-metadata", true, "Collect async metadata in turbo normal mode")
	waitMetadataPtr := flag.Bool("wait-metadata", false, "Wait for turbo+normal metadata backfill before exit")
	kpiRunsPtr := flag.Int("kpi-runs", 0, "Run throughput KPI N times (if >0)")
	kpiMinOpsPtr := flag.Float64("kpi-min-ops", 1_000_000, "KPI threshold for p50 ops/sec")
	kpiAggressivePtr := flag.Bool("kpi-aggressive", true, "Use perf-home-aggressive lean profile in KPI runner")
	cpuprofile := flag.String("cpuprofile", "", "write cpu profile to file")
	flag.Parse()

	if flag.NArg() > 0 {
		*pathPtr = flag.Arg(0)
	}

	if *cpuprofile != "" {
		f, err := os.Create(*cpuprofile)
		if err != nil {
			log.Fatal(err)
		}
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}

	profile := *profilePtr
	if profile == "" {
		if *fastPtr {
			profile = string(scanner.ScanProfileFast)
		} else {
			profile = string(scanner.ScanProfileNormal)
		}
	}

	baseOpts := scanner.ScanOptions{
		Mode:                 scanner.ScanMode(*modePtr),
		Profile:              scanner.ScanProfile(profile),
		EnumWorkers:          *enumWorkersPtr,
		StatWorkers:          *statWorkersPtr,
		FDLimit:              *fdLimitPtr,
		ReadDirBufKB:         *readDirBufKBPtr,
		TopK:                 *topKPtr,
		ProgressInterval:     time.Duration(*progressMSPtr) * time.Millisecond,
		FollowSymlink:        *followSymlinkPtr,
		BuildTree:            *buildTreePtr,
		DisableTree:          !*buildTreePtr,
		CollectTurboMetadata: *collectTurboMetadataPtr,
		DisableTurboMetadata: !*collectTurboMetadataPtr,
	}

	homeDir, _ := os.UserHomeDir()
	resolvedPath, err := scanner.ResolvePath(*pathPtr)
	if err != nil {
		fmt.Println("Error resolving path:", err)
		os.Exit(1)
	}

	if *kpiRunsPtr > 0 {
		if err := runKPI(resolvedPath, baseOpts, homeDir, *excludeDefaultHomePtr, *kpiRunsPtr, *kpiMinOpsPtr, *kpiAggressivePtr); err != nil {
			fmt.Println("KPI FAIL:", err)
			os.Exit(2)
		}
		fmt.Println("KPI PASS")
		return
	}

	opts := applyExcludePolicy(baseOpts, homeDir, *excludeDefaultHomePtr)
	result, err := runOnce(resolvedPath, opts, *waitMetadataPtr)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}
	printResult(result, opts)
}

type runResult struct {
	root    *scanner.Item
	stats   scanner.ScanStats
	elapsed time.Duration
	ops     float64
}

func runOnce(path string, opts scanner.ScanOptions, waitMetadata bool) (*runResult, error) {
	s := scanner.NewScannerWithOptions(opts)
	start := time.Now()

	var (
		root  *scanner.Item
		stats scanner.ScanStats
		err   error
	)

	if opts.Mode == scanner.ScanModeTurbo {
		var session *scanner.TurboSession
		session, err = s.ScanTurbo(path, nil)
		if err == nil {
			root = session.Root
			stats = session.Stats
			if opts.Profile == scanner.ScanProfileNormal {
				if waitMetadata && stats.PendingMetadata > 0 {
					<-session.MetadataDone
					stats.PendingMetadata = 0
					stats.Phase = "done"
				} else if stats.PendingMetadata > 0 {
					stats.Phase = "metadata"
				}
			}
		}
	} else {
		root, stats, err = s.ScanWithStats(path, nil)
	}
	if err != nil {
		return nil, err
	}

	elapsed := time.Since(start)
	ops := 0.0
	if elapsed > 0 {
		ops = float64(stats.EntriesTotal) / elapsed.Seconds()
	}
	stats.AvgOpsPerSec = ops

	return &runResult{root: root, stats: stats, elapsed: elapsed, ops: ops}, nil
}

func printResult(r *runResult, opts scanner.ScanOptions) {
	fmt.Printf("Scanned root: %s\n", r.root.Name)
	fmt.Printf("Mode/Profile: %s/%s\n", opts.Mode, opts.Profile)
	fmt.Printf("Elapsed: %v\n", r.elapsed)
	fmt.Printf("Entries: %d (dirs=%d files=%d skipped=%d)\n", r.stats.EntriesTotal, r.stats.DirsTotal, r.stats.FilesTotal, r.stats.SkippedEntries)
	fmt.Printf("Throughput: %.0f ops/sec\n", r.ops)
	fmt.Printf("Phase: %s | Pending metadata: %d\n", r.stats.Phase, r.stats.PendingMetadata)
	if len(opts.ExcludePaths) > 0 {
		fmt.Printf("Excludes (%d):\n", len(opts.ExcludePaths))
		for _, p := range opts.ExcludePaths {
			fmt.Printf("- %s\n", p)
		}
	}
	if opts.Mode == scanner.ScanModeTurbo && opts.Profile == scanner.ScanProfileNormal && r.stats.Phase == "metadata" {
		fmt.Println("Metadata backfill is asynchronous. Use -wait-metadata to wait for exact size convergence.")
	}
}

func runKPI(path string, base scanner.ScanOptions, home string, useDefaultExclude bool, runs int, threshold float64, aggressive bool) error {
	if runs < 1 {
		runs = 1
	}

	kpiProfile := scanner.ScanProfilePerfHome
	if aggressive {
		kpiProfile = scanner.ScanProfilePerfHomeAggressive
	}

	scenarios := []struct {
		name string
		opts scanner.ScanOptions
	}{
		{
			name: "turbo-fast",
			opts: scanner.ScanOptions{
				Mode:                 scanner.ScanModeTurbo,
				Profile:              kpiProfile,
				EnumWorkers:          base.EnumWorkers,
				StatWorkers:          base.StatWorkers,
				FDLimit:              base.FDLimit,
				ReadDirBufKB:         base.ReadDirBufKB,
				TopK:                 base.TopK,
				ProgressInterval:     base.ProgressInterval,
				FollowSymlink:        base.FollowSymlink,
				BuildTree:            !aggressive,
				CollectTurboMetadata: !aggressive,
			},
		},
		{
			name: "turbo-normal-enumerate",
			opts: scanner.ScanOptions{
				Mode:                 scanner.ScanModeTurbo,
				Profile:              kpiProfile,
				EnumWorkers:          base.EnumWorkers,
				StatWorkers:          base.StatWorkers,
				FDLimit:              base.FDLimit,
				ReadDirBufKB:         base.ReadDirBufKB,
				TopK:                 base.TopK,
				ProgressInterval:     base.ProgressInterval,
				FollowSymlink:        base.FollowSymlink,
				BuildTree:            !aggressive,
				CollectTurboMetadata: !aggressive,
			},
		},
	}

	var failures []string
	for _, sc := range scenarios {
		opts := applyExcludePolicy(sc.opts, home, useDefaultExclude || base.Profile == scanner.ScanProfilePerfHome || base.Profile == scanner.ScanProfilePerfHomeAggressive)
		opsRuns := make([]float64, 0, runs)
		for i := 0; i < runs; i++ {
			res, err := runOnce(path, opts, false)
			if err != nil {
				return fmt.Errorf("%s run %d failed: %w", sc.name, i+1, err)
			}
			opsRuns = append(opsRuns, res.ops)
			fmt.Printf("[%s] run %d/%d: %.0f ops/sec\n", sc.name, i+1, runs, res.ops)
		}

		sort.Float64s(opsRuns)
		p50 := percentile(opsRuns, 50)
		p95 := percentile(opsRuns, 95)
		fmt.Printf("[%s] profile=%s build-tree=%t p50=%.0f p95=%.0f min=%.0f max=%.0f threshold=%.0f\n", sc.name, opts.Profile, opts.BuildTree, p50, p95, opsRuns[0], opsRuns[len(opsRuns)-1], threshold)
		if p50 < threshold {
			failures = append(failures, fmt.Sprintf("%s p50 %.0f < threshold %.0f", sc.name, p50, threshold))
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}

	return nil
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func applyExcludePolicy(opts scanner.ScanOptions, home string, useDefaultHome bool) scanner.ScanOptions {
	if opts.Profile == scanner.ScanProfilePerfHomeAggressive {
		opts.ExcludePaths = scanner.PerfHomeAggressiveDefaultExcludes(home)
		return opts
	}
	if opts.Profile == scanner.ScanProfilePerfHome || useDefaultHome {
		opts.ExcludePaths = scanner.PerfHomeDefaultExcludes(home)
	}
	return opts
}
