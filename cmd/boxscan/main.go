package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/bizbox-asia/boxscan/internal/scanner"
	"github.com/bizbox-asia/boxscan/internal/tui"
)

func main() {
	pathPtr := flag.String("path", ".", "Path to scan")
	fastPtr := flag.Bool("fast", false, "Legacy shortcut: use fast profile")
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
	flag.Parse()

	scanPath := *pathPtr
	if flag.NArg() > 0 {
		scanPath = flag.Arg(0)
	}

	profile := *profilePtr
	if profile == "" {
		if *fastPtr {
			profile = string(scanner.ScanProfileFast)
		} else {
			profile = string(scanner.ScanProfileNormal)
		}
	}

	homeDir, _ := os.UserHomeDir()
	opts := scanner.ScanOptions{
		Mode:                 scanner.ScanMode(*modePtr),
		Profile:              scanner.ScanProfile(profile),
		EnumWorkers:          *enumWorkersPtr,
		StatWorkers:          *statWorkersPtr,
		FDLimit:              *fdLimitPtr,
		ReadDirBufKB:         *readDirBufKBPtr,
		TopK:                 *topKPtr,
		ProgressInterval:     time.Duration(*progressMSPtr) * time.Millisecond,
		FollowSymlink:        *followSymlinkPtr,
		BuildTree:            true,
		CollectTurboMetadata: true,
	}
	if opts.Profile == scanner.ScanProfilePerfHomeAggressive {
		opts.ExcludePaths = scanner.PerfHomeAggressiveDefaultExcludes(homeDir)
	} else if opts.Profile == scanner.ScanProfilePerfHome || *excludeDefaultHomePtr {
		opts.ExcludePaths = scanner.PerfHomeDefaultExcludes(homeDir)
	}

	resolvedPath, err := scanner.ResolvePath(scanPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving path: %v\n", err)
		os.Exit(1)
	}

	m := tui.NewModel(nil)
	m.Scanning = true
	if opts.TopK > 0 {
		m.SortTopK = opts.TopK
	}
	p := tea.NewProgram(m, tea.WithAltScreen())

	go func() {
		s := scanner.NewScannerWithOptions(opts)
		updates := make(chan scanner.ScanUpdate, 4096)

		go func() {
			for update := range updates {
				p.Send(tui.ScanUpdateMsg(update))
			}
		}()

		var (
			root    *scanner.Item
			scanErr error
		)
		if opts.Mode == scanner.ScanModeTurbo {
			session, runErr := s.ScanTurbo(resolvedPath, updates)
			scanErr = runErr
			if scanErr == nil && opts.Profile == scanner.ScanProfileNormal {
				<-session.MetadataDone
			}
			if scanErr == nil {
				root = session.Root
			}
		} else {
			root, scanErr = s.Scan(resolvedPath, updates)
		}

		close(updates)

		p.Send(tui.ScanDoneMsg{Root: root, Err: scanErr})
	}()

	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error starting UI: %v\n", err)
		os.Exit(1)
	}
	if fm, ok := finalModel.(tui.Model); ok && fm.ScanErr != nil {
		fmt.Fprintf(os.Stderr, "Error scanning: %v\n", fm.ScanErr)
		os.Exit(1)
	}
}
