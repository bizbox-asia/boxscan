package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFastTurboMatchesCompatibleEnumerate(t *testing.T) {
	root := createTestTree(t)

	compatible := NewScannerWithOptions(ScanOptions{Mode: ScanModeCompatible, Profile: ScanProfileFast})
	compatibleRoot, compatibleStats, err := compatible.ScanWithStats(root, nil)
	if err != nil {
		t.Fatalf("compatible fast scan failed: %v", err)
	}

	turbo := NewScannerWithOptions(ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileFast})
	turboSession, err := turbo.ScanTurbo(root, nil)
	if err != nil {
		t.Fatalf("turbo fast scan failed: %v", err)
	}
	<-turboSession.MetadataDone

	if compatibleStats.EntriesTotal != turboSession.Stats.EntriesTotal {
		t.Fatalf("entries mismatch: compatible=%d turbo=%d", compatibleStats.EntriesTotal, turboSession.Stats.EntriesTotal)
	}
	if compatibleStats.DirsTotal != turboSession.Stats.DirsTotal {
		t.Fatalf("dirs mismatch: compatible=%d turbo=%d", compatibleStats.DirsTotal, turboSession.Stats.DirsTotal)
	}
	if compatibleStats.FilesTotal != turboSession.Stats.FilesTotal {
		t.Fatalf("files mismatch: compatible=%d turbo=%d", compatibleStats.FilesTotal, turboSession.Stats.FilesTotal)
	}

	compatibleDirs := map[string]struct{}{}
	collectDirPaths(compatibleRoot, compatibleDirs)
	turboDirs := map[string]struct{}{}
	collectDirPaths(turboSession.Root, turboDirs)

	if len(compatibleDirs) != len(turboDirs) {
		t.Fatalf("directory shape mismatch: compatible=%d turbo=%d", len(compatibleDirs), len(turboDirs))
	}
	for p := range compatibleDirs {
		if _, ok := turboDirs[p]; !ok {
			t.Fatalf("missing directory in turbo result: %s", p)
		}
	}
}

func TestTurboNormalMetadataConvergesToCompatibleSize(t *testing.T) {
	root := createTestTree(t)

	compatible := NewScannerWithOptions(ScanOptions{Mode: ScanModeCompatible, Profile: ScanProfileNormal, TopK: 100})
	compatibleRoot, _, err := compatible.ScanWithStats(root, nil)
	if err != nil {
		t.Fatalf("compatible normal scan failed: %v", err)
	}

	turbo := NewScannerWithOptions(ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileNormal, TopK: 100})
	turboSession, err := turbo.ScanTurbo(root, nil)
	if err != nil {
		t.Fatalf("turbo normal scan failed: %v", err)
	}

	if turboSession.Stats.PendingMetadata == 0 {
		t.Fatalf("expected pending metadata > 0 during enumerate phase")
	}

	<-turboSession.MetadataDone
	if turboSession.Root.Size != compatibleRoot.Size {
		t.Fatalf("size mismatch after metadata backfill: compatible=%d turbo=%d", compatibleRoot.Size, turboSession.Root.Size)
	}
}

func TestSchedulerNoDeadlockHighFanout(t *testing.T) {
	root := createHighFanoutTree(t, 80, 24)
	s := NewScannerWithOptions(ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileFast, EnumWorkers: 32, FDLimit: 64})

	done := make(chan error, 1)
	go func() {
		_, err := s.ScanTurbo(root, nil)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("scan returned error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("scan timed out; potential deadlock")
	}
}

func TestSchedulerNoDeadlockWithSmallQueue(t *testing.T) {
	root := createHighFanoutTree(t, 120, 6)
	s := NewScannerWithOptions(ScanOptions{Mode: ScanModeTurbo, Profile: ScanProfileFast, EnumWorkers: 2, FDLimit: 4})

	done := make(chan error, 1)
	go func() {
		_, err := s.ScanTurbo(root, nil)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("scan returned error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("scan timed out; potential deadlock")
	}
}

func TestExcludeMatcherPerfHomeSet(t *testing.T) {
	home := "/tmp/home-user"
	m := NewPrefixTrieMatcher(PerfHomeDefaultExcludes(home))

	if !m.Skip(filepath.Join(home, "Library", "Caches", "a")) {
		t.Fatalf("expected Library/Caches path to be excluded")
	}
	if !m.Skip(filepath.Join(home, ".cache", "foo")) {
		t.Fatalf("expected .cache path to be excluded")
	}
	if m.Skip(filepath.Join(home, "workspace", "project")) {
		t.Fatalf("workspace should not be excluded")
	}
}

func TestExcludeMatcherPerfHomeAggressiveSet(t *testing.T) {
	home := "/tmp/home-user"
	m := NewPrefixTrieMatcher(PerfHomeAggressiveDefaultExcludes(home))

	if !m.Skip(filepath.Join(home, "workspace", "project")) {
		t.Fatalf("expected workspace path to be excluded for aggressive profile")
	}
	if !m.Skip(filepath.Join(home, "Downloads", "archive")) {
		t.Fatalf("expected Downloads path to be excluded for aggressive profile")
	}
	if m.Skip(filepath.Join(home, "Documents", "notes")) {
		t.Fatalf("Documents should not be excluded by aggressive defaults")
	}
}

func TestSymlinkNotFollowed(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	mustMkdirAll(t, realDir)
	mustWriteFile(t, filepath.Join(realDir, "a.txt"), 5)

	linkDir := filepath.Join(root, "link-real")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	s := NewScannerWithOptions(ScanOptions{Mode: ScanModeCompatible, Profile: ScanProfileFast, FollowSymlink: false})
	rootItem, stats, err := s.ScanWithStats(root, nil)
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}

	if stats.EntriesTotal < 2 {
		t.Fatalf("expected to count symlink entry, got entries=%d", stats.EntriesTotal)
	}
	for _, d := range rootItem.Dirs {
		if d.Name == "link-real" {
			t.Fatalf("symlink directory should not be traversed as directory")
		}
	}
}

func TestTurboAggressiveLeanNoTree(t *testing.T) {
	root := createTestTree(t)
	s := NewScannerWithOptions(ScanOptions{
		Mode:                 ScanModeTurbo,
		Profile:              ScanProfilePerfHomeAggressive,
		BuildTree:            false,
		CollectTurboMetadata: false,
	})

	session, err := s.ScanTurbo(root, nil)
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}
	<-session.MetadataDone

	if session.Root == nil {
		t.Fatalf("root must not be nil")
	}
	if len(session.Root.Dirs) != 0 || len(session.Root.Children) != 0 {
		t.Fatalf("expected no tree allocation in aggressive lean mode")
	}
	if session.Stats.EntriesTotal == 0 {
		t.Fatalf("expected entries to be counted")
	}
}

func TestExcludeDescendantRootSkippedInTurboAndCompatible(t *testing.T) {
	root := createTestTree(t)
	excludedParent := filepath.Join(root, "dirA")
	descendantRoot := filepath.Join(excludedParent, "sub")

	for _, mode := range []ScanMode{ScanModeCompatible, ScanModeTurbo} {
		s := NewScannerWithOptions(ScanOptions{
			Mode:                 mode,
			Profile:              ScanProfileFast,
			ExcludePaths:         []string{excludedParent},
			DisableTree:          true,
			DisableTurboMetadata: true,
		})
		session, err := s.ScanTurbo(descendantRoot, nil)
		if err != nil {
			t.Fatalf("mode=%s scan failed: %v", mode, err)
		}
		<-session.MetadataDone
		if session.Stats.EntriesTotal != 0 {
			t.Fatalf("mode=%s expected excluded descendant root to have 0 entries, got %d", mode, session.Stats.EntriesTotal)
		}
	}
}

func TestDisableTreeOnFastProfile(t *testing.T) {
	root := createTestTree(t)
	s := NewScannerWithOptions(ScanOptions{
		Mode:                 ScanModeTurbo,
		Profile:              ScanProfileFast,
		DisableTree:          true,
		DisableTurboMetadata: true,
	})
	session, err := s.ScanTurbo(root, nil)
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}
	<-session.MetadataDone
	if len(session.Root.Dirs) != 0 || len(session.Root.Children) != 0 {
		t.Fatalf("expected no tree allocation when DisableTree=true")
	}
	if session.Stats.EntriesTotal == 0 {
		t.Fatalf("expected entries to be counted")
	}
}

func createTestTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mustMkdirAll(t, filepath.Join(root, "dirA", "sub"))
	mustMkdirAll(t, filepath.Join(root, "dirB"))

	mustWriteFile(t, filepath.Join(root, "root-1.txt"), 5)
	mustWriteFile(t, filepath.Join(root, "root-2.txt"), 7)
	mustWriteFile(t, filepath.Join(root, "dirA", "a-1.txt"), 10)
	mustWriteFile(t, filepath.Join(root, "dirA", "a-2.log"), 20)
	mustWriteFile(t, filepath.Join(root, "dirA", "sub", "sub-1.bin"), 30)
	mustWriteFile(t, filepath.Join(root, "dirB", "b-1.dat"), 15)
	return root
}

func createHighFanoutTree(t *testing.T, dirs, filesPerDir int) string {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < dirs; i++ {
		dir := filepath.Join(root, fmt.Sprintf("dir-%03d", i), "a", "b", "c")
		mustMkdirAll(t, dir)
		for j := 0; j < filesPerDir; j++ {
			mustWriteFile(t, filepath.Join(dir, fmt.Sprintf("f-%03d.dat", j)), 8)
		}
	}
	return root
}

func collectDirPaths(item *Item, out map[string]struct{}) {
	if item == nil || !item.IsDir {
		return
	}
	out[item.Path] = struct{}{}
	for _, child := range item.Dirs {
		collectDirPaths(child, out)
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
}

func mustWriteFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir parent failed: %v", err)
	}
	buf := make([]byte, size)
	for i := range buf {
		buf[i] = byte('a' + (i % 26))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
}
