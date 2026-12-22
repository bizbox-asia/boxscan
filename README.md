# boxscan

> *"Your startup disk is almost full."* — Every developer's favorite horror story, and the exact reason this repository exists.

**A high-speed, cross-platform disk usage analyzer and interactive terminal file explorer written in Go.**
`boxscan` is a fast, lightweight `ncdu` alternative engineered to scan millions of files in seconds, pinpoint multi-gigabyte logs, `node_modules`, and Rust `target/` build caches, and clean up disk space directly from your terminal.

[![Go Version](https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platforms](https://img.shields.io/badge/Platforms-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey)](#build--cross-platform-releases)

---

## Why boxscan?

1. **Find Space Hogs in Seconds**: Concurrent directory traversal (powered by raw `SYS_GETDIRENTRIES64` + `openat` syscalls on macOS and `os.ReadDir` on Linux/Windows) scans huge trees at hundreds of thousands of entries per second.
2. **Visual Size Breakdown**: Ranks folders and files from largest to smallest (Top-K per directory, default `100`) with color-coded sizes (`> 1 GB` red, `> 500 MB` yellow, smaller green) and proportional usage bars.
3. **Interactive Drill-Down & Instant Search**: Open subdirectories (`enter`), navigate back (`b` / `backspace`), and press `/` to filter all entries in the current directory by name—even items outside the Top-K display limit.
4. **Safe In-Place Cleanup**: Press `x` or `d` to delete files or directories with `y`/`n` confirmation (`os.RemoveAll`) and automatic parent size recalculation.
5. **Flexible Speed vs. Accuracy**: Switch between exact sizing (`compatible`), non-blocking background sizing (`turbo`), structure-only enumeration (`fast`), and macOS cache-skipping (`perf-home`).

---

## Demo & Benchmarks

### Interactive Terminal UI (`boxscan`)

![boxscan Interactive TUI Demo](docs/demo-tui.png)

### Throughput Benchmark (`darwin/amd64`, Go `1.27.5`)

![boxscan Scanner Benchmark](docs/demo-benchmark.png)

| Benchmark | ns/op | Throughput | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: |
| `compatible_fast` | 28,818,508 | 181,919 ops/sec | 421,851 | 1,600 |
| `compatible_normal` | 142,644,826 | 34,240 ops/sec | 5,204,352 | 43,553 |
| `turbo_fast` | 26,987,958 | 209,979 ops/sec | 394,147 | 1,592 |
| `turbo_normal_enumerate` | 42,066,380 | 128,358 ops/sec | 1,864,657 | 18,315 |
| `turbo_fast_perf_home` | 5,759,596 | 372,838 ops/sec | 522,157 | 1,887 |
| `turbo_normal_perf_home_enum` | 12,847,099 | 139,129 ops/sec | 1,029,177 | 7,371 |
| `turbo_fast_perf_home_aggressive_lean` | 6,284,455 | 310,818 ops/sec | 567,983 | 802 |

> **Estimated 1 TB Scan Time**
> Filesystem scan duration scales with **entry count (files + directories)** rather than total byte size. Based on the measured local SSD throughput above (warm cache):
> - **~1M entries (typical 1 TB mix)**: `~2.7s` (`turbo` + `perf-home`), `~4.8s` (`turbo` + `fast`), `~29s` (`compatible` + `normal` with full file sizing).
> - **~5M entries (heavy `node_modules` / build caches)**: `~13–14s` (`turbo` + `perf-home`), `~2.5 min` (`compatible` + `normal`).
> - Cold OS caches, external HDDs, or cloud-backed directories will be slower due to metadata I/O latency.

---

## Features

- **Interactive TUI (`boxscan`)**: Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss), displaying live scan telemetry (`Phase`, `Instant` / `Average` ops/sec, `Entries`, `Dirs/Files`, `Skipped`, `Pending` metadata), breadcrumb navigation, file-type icons, proportional usage bars, `/` search, and `x`/`d` deletion.
- **Headless CLI & KPI Runner (`boxscan-cli`)**: Scriptable scanner for throughput measurement, multi-run `p50`/`p95` KPI verification (`-kpi-runs`), and CPU profiling (`-cpuprofile`).
- **macOS (Darwin) Fast Path**: Uses `SYS_GETDIRENTRIES64` (`getdirentries64`) and `openat` FD-based traversal with a bounded FD semaphore (`-fd-limit`) and prefix-trie exclude matching, with an `os.ReadDir` fallback on Linux and Windows.

### Scan Modes & Profiles

| Option | Values | Behavior |
| --- | --- | --- |
| **Modes** (`-mode`) | `compatible` *(default)* | Synchronous directory traversal and metadata collection |
| | `turbo` | Parallel directory enumeration with optional async metadata backfill |
| **Profiles** (`-profile`) | `normal` *(default)* | Full file `stat` sizing and recursive directory totals |
| | `fast` | High-speed directory/file enumeration without file `stat` sizing |
| | `perf-home` | `fast` traversal skipping macOS caches (`Library/Caches`, `CloudStorage`, `Containers`, `Logs`, `Xcode/DerivedData`, `.Trash`, `.cache`, `.npm`, `.pnpm-store`, `.bun/install/cache`) |
| | `perf-home-aggressive` | Stricter KPI exclude preset adding `Application Support`, `Mobile Documents`, `Developer`, `Downloads`, `Movies`, `Pictures`, `Music`, `workspace`, `.docker`, `.vscode` |

---

## Requirements

- Go `1.27.5` or later (see [go.mod](go.mod))

## Build & Cross-Platform Releases

Build for your current platform:

```sh
make build
# or:
go build -o boxscan ./cmd/boxscan
go build -o boxscan-cli ./cmd/boxscan-cli
```

Cross-compile static binaries (`CGO_ENABLED=0`) for **macOS**, **Linux**, and **Windows** (`amd64` & `arm64`) into `dist/`:

```sh
make build-all
```

---

## Usage

### Interactive TUI (`boxscan`)

```sh
./boxscan [flags] [path]
```

Common examples:

```sh
# Accurate disk usage scan of current directory
./boxscan .

# Fast home directory scan skipping macOS caches
./boxscan -profile perf-home ~

# Turbo enumeration with full background sizing
./boxscan -mode turbo -profile normal ~
```

**Flags (`boxscan`):**

| Flag | Default | Description |
| --- | --- | --- |
| `-path` | `.` | Target path to scan (or pass as positional argument) |
| `-mode` | `compatible` | Scan mode: `compatible` or `turbo` |
| `-profile` | *(from `-fast`)* | Profile: `fast`, `normal`, `perf-home`, `perf-home-aggressive` |
| `-fast` | `false` | Legacy shortcut to select `fast` profile when `-profile` is unset |
| `-enum-workers` | `0` (auto) | Directory enumeration worker count |
| `-stat-workers` | `0` (auto) | Metadata stat worker count |
| `-fd-limit` | `0` (auto) | Open file descriptor semaphore limit |
| `-readdir-buf-kb` | `0` (auto) | Darwin `getdirentries64` buffer size in KB |
| `-topk` | `0` (`100`) | Maximum entries retained per directory |
| `-progress-ms` | `250` | Progress update interval in milliseconds |
| `-follow-symlink` | `false` | Follow symlinked directories |
| `-exclude-default-home` | `false` | Apply `perf-home` default excludes |

**TUI Keybindings:**

| Key | Action |
| --- | --- |
| `↑` / `k`, `↓` / `j` | Move selection |
| `enter` | Open selected directory |
| `b` / `backspace` | Return to parent directory |
| `/` | Filter entries in current directory (`enter` or `esc` to exit input) |
| `x` / `d` | Delete selected file or directory (`y` to confirm, `n` / `esc` to cancel) |
| `q` / `ctrl+c` | Quit |

### CLI & Benchmark Runner (`boxscan-cli`)

```sh
./boxscan-cli [flags] [path]
```

Supports all `boxscan` flags (`-path` defaults to `~`, `-fast` defaults to `true`), plus:

| Flag | Default | Description |
| --- | --- | --- |
| `-build-tree` | `true` | Build full `Item` tree (`false` for lean enumeration) |
| `-collect-turbo-metadata` | `true` | Collect async metadata in `turbo` + `normal` mode |
| `-wait-metadata` | `false` | Wait for async metadata backfill before exiting |
| `-kpi-runs` | `0` | Run throughput KPI N times when `> 0` |
| `-kpi-min-ops` | `1000000` | Minimum `p50` ops/sec threshold for KPI pass |
| `-kpi-aggressive` | `true` | Use `perf-home-aggressive` lean profile in KPI runner |
| `-cpuprofile` | `""` | Write Go CPU profile to file |

---

## Project Structure

```text
.
├── cmd/
│   ├── boxscan/        # Interactive TUI entrypoint
│   └── boxscan-cli/    # Headless CLI & KPI benchmark runner
├── docs/               # Demo screenshots for TUI and benchmarks
├── internal/
│   ├── scanner/        # Concurrent scanner, Darwin FD/getdirentries64 fast path, prefix-trie excludes
│   └── tui/            # Bubble Tea model, views, and Lip Gloss styles
├── Makefile            # Cross-platform build, test, vet, and clean targets
└── go.mod
```

## Testing & Verification

```sh
make test
make vet
go test -bench=. -benchmem ./internal/scanner
```
