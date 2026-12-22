package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkScanProfiles(b *testing.B) {
	root := createBenchmarkTree(b)

	cases := []struct {
		name string
		opts ScanOptions
	}{
		{name: "compatible_fast", opts: ScanOptions{Mode: ScanModeCompatible, Profile: ScanProfileFast}},
		{name: "compatible_normal", opts: ScanOptions{Mode: ScanModeCompatible, Profile: ScanProfileNormal}},
		{name: "turbo_fast", opts: ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileFast}},
		{name: "turbo_normal_enumerate", opts: ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileNormal}},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var totalOps float64
			for i := 0; i < b.N; i++ {
				s := NewScannerWithOptions(tc.opts)
				start := time.Now()

				switch tc.opts.Mode {
				case ScanModeTurbo:
					session, err := s.ScanTurbo(root, nil)
					if err != nil {
						b.Fatalf("scan turbo failed: %v", err)
					}
					elapsed := time.Since(start)
					totalOps += float64(session.Stats.EntriesTotal) / elapsed.Seconds()
					if tc.opts.Profile == ScanProfileNormal {
						b.StopTimer()
						<-session.MetadataDone
						b.StartTimer()
					}
				default:
					_, stats, err := s.ScanWithStats(root, nil)
					if err != nil {
						b.Fatalf("scan compatible failed: %v", err)
					}
					elapsed := time.Since(start)
					totalOps += float64(stats.EntriesTotal) / elapsed.Seconds()
				}
			}
			b.ReportMetric(totalOps/float64(b.N), "ops/sec")
		})
	}
}

func BenchmarkPerfHomeProfile(b *testing.B) {
	root := createHomeLikeTree(b)
	home := root
	excludes := []string{filepath.Join(home, "Library", "Caches"), filepath.Join(home, ".cache")}

	cases := []struct {
		name string
		opts ScanOptions
	}{
		{name: "turbo_fast_perf_home", opts: ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfilePerfHome, ExcludePaths: excludes}},
		{name: "turbo_normal_perf_home_enum", opts: ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileNormal, ExcludePaths: excludes}},
		{
			name: "turbo_fast_perf_home_aggressive_lean",
			opts: ScanOptions{
				Mode:                 ScanModeTurbo,
				Profile:              ScanProfilePerfHomeAggressive,
				ExcludePaths:         PerfHomeAggressiveDefaultExcludes(home),
				BuildTree:            false,
				CollectTurboMetadata: false,
			},
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var totalOps float64
			for i := 0; i < b.N; i++ {
				s := NewScannerWithOptions(tc.opts)
				start := time.Now()
				session, err := s.ScanTurbo(root, nil)
				if err != nil {
					b.Fatalf("scan failed: %v", err)
				}
				elapsed := time.Since(start)
				totalOps += float64(session.Stats.EntriesTotal) / elapsed.Seconds()
				if tc.opts.Profile == ScanProfileNormal {
					b.StopTimer()
					<-session.MetadataDone
					b.StartTimer()
				}
			}
			b.ReportMetric(totalOps/float64(b.N), "ops/sec")
		})
	}
}

func createBenchmarkTree(b *testing.B) string {
	b.Helper()
	root := b.TempDir()

	for i := 0; i < 48; i++ {
		dir := filepath.Join(root, fmt.Sprintf("d-%03d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatalf("mkdir failed: %v", err)
		}
		for j := 0; j < 4; j++ {
			sub := filepath.Join(dir, fmt.Sprintf("s-%02d", j))
			if err := os.MkdirAll(sub, 0o755); err != nil {
				b.Fatalf("mkdir sub failed: %v", err)
			}
			for k := 0; k < 24; k++ {
				name := filepath.Join(sub, fmt.Sprintf("f-%03d.dat", k))
				if err := os.WriteFile(name, []byte("benchmark-data"), 0o644); err != nil {
					b.Fatalf("write failed: %v", err)
				}
			}
		}
	}
	return root
}

func createHomeLikeTree(b *testing.B) string {
	b.Helper()
	root := b.TempDir()
	for i := 0; i < 64; i++ {
		dir := filepath.Join(root, fmt.Sprintf("workspace-%03d", i), "src", "mod")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatalf("mkdir failed: %v", err)
		}
		for j := 0; j < 20; j++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f-%03d.txt", j)), []byte("x"), 0o644); err != nil {
				b.Fatalf("write failed: %v", err)
			}
		}
	}
	_ = os.MkdirAll(filepath.Join(root, "Library", "Caches", "big"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, ".cache", "npm"), 0o755)
	return root
}
