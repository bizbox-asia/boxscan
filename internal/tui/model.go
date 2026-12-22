package tui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/dustin/go-humanize"
	"github.com/bizbox-asia/boxscan/internal/scanner"
)

const (
	StatusBrowsing Status = iota
	StatusSearching
	StatusConfirmDelete
)

type Status int

type Model struct {
	Root                *scanner.Item
	Current             *scanner.Item
	Stack               []*scanner.Item
	Cursor              int
	Progress            progress.Model
	Scanning            bool
	ScanEntries         int64
	ScanDirs            int64
	ScanFiles           int64
	ScanPendingMetadata int64
	ScanSkipped         int64
	ScanInstantOps      float64
	ScanAvgOps          float64
	ScanPath            string
	ScanPhase           string
	Status              Status
	TextInput           textinput.Model
	Filtered            []*scanner.Item
	WindowWidth         int
	WindowHeight        int
	StartTime           time.Time
	YOffset             int
	SortTopK            int
	ScanErr             error
	StatusMsg           string
}

func NewModel(root *scanner.Item) Model {
	ti := textinput.New()
	ti.Placeholder = "Search..."
	ti.CharLimit = 156
	ti.Width = 20

	m := Model{
		Root:      root,
		Current:   root,
		Progress:  progress.New(progress.WithDefaultGradient()),
		TextInput: ti,
		Status:    StatusBrowsing,
		StartTime: time.Now(),
		ScanPhase: "enumerate",
		SortTopK:  100,
	}
	if root != nil {
		m.updateFiltered()
	}
	return m
}

type ScanUpdateMsg scanner.ScanUpdate
type ScanDoneMsg struct {
	Root *scanner.Item
	Err  error
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	if m.Scanning {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			if msg.String() == "q" || msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
		case ScanUpdateMsg:
			m.ScanPath = msg.Path
			m.ScanEntries = msg.EntriesTotal
			m.ScanDirs = msg.DirsTotal
			m.ScanFiles = msg.FilesTotal
			m.ScanPendingMetadata = msg.PendingMetadata
			m.ScanSkipped = msg.SkippedEntries
			m.ScanInstantOps = msg.InstantOpsPerSec
			m.ScanAvgOps = msg.AvgOpsPerSec
			if msg.Phase != "" {
				m.ScanPhase = msg.Phase
			}
		case ScanDoneMsg:
			m.Scanning = false
			if msg.Err != nil {
				m.ScanErr = msg.Err
				return m, tea.Quit
			}
			m.Root = msg.Root
			m.Current = msg.Root
			m.updateFiltered()
		case tea.WindowSizeMsg:
			m.WindowWidth = msg.Width
			m.WindowHeight = msg.Height
			m.Progress.Width = msg.Width - 10
		}
		return m, nil
	}

	switch m.Status {
	case StatusBrowsing:
		return m.updateBrowsing(msg)
	case StatusSearching:
		return m.updateSearching(msg)
	case StatusConfirmDelete:
		return m.updateConfirmDelete(msg)
	}

	return m, cmd
}

func (m *Model) updateFiltered() {
	if m.Current == nil {
		m.Filtered = nil
		return
	}
	scanner.EnsureSorted(m.Current, m.SortTopK)
	if m.TextInput.Value() == "" {
		m.Filtered = m.Current.Children
		return
	}
	m.Filtered = nil
	query := strings.ToLower(m.TextInput.Value())
	for _, child := range m.Current.Dirs {
		if strings.Contains(strings.ToLower(child.Name), query) {
			m.Filtered = append(m.Filtered, child)
		}
	}
	for _, child := range m.Current.Files {
		if strings.Contains(strings.ToLower(child.Name), query) {
			m.Filtered = append(m.Filtered, child)
		}
	}
	sort.Slice(m.Filtered, func(i, j int) bool {
		return m.Filtered[i].Size > m.Filtered[j].Size
	})
}

func (m Model) updateBrowsing(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		m.StatusMsg = ""
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			if m.Cursor > 0 {
				m.Cursor--
			}
		case "down", "j":
			if m.Cursor < len(m.Filtered)-1 {
				m.Cursor++
			}
		case "enter":
			if m.Cursor >= 0 && m.Cursor < len(m.Filtered) {
				child := m.Filtered[m.Cursor]
				if child.IsDir {
					if _, err := os.Stat(child.Path); err != nil {
						// If entry was deleted externally, prune stale node from in-memory tree.
						if os.IsNotExist(err) {
							m.subtractSizeFromAncestors(child.Size)
							m.removeItemFromCurrent(child)
							m.updateFiltered()
							m.clampCursor()
						}
						break
					}
					m.Stack = append(m.Stack, m.Current)
					m.Current = child
					m.Cursor = 0
					m.YOffset = 0
					m.updateFiltered()
				}
			}
		case "backspace", "b":
			if len(m.Stack) > 0 {
				m.Current = m.Stack[len(m.Stack)-1]
				m.Stack = m.Stack[:len(m.Stack)-1]
				m.Cursor = 0
				m.YOffset = 0
				m.updateFiltered()
			}
		case "/":
			m.Status = StatusSearching
			m.TextInput.Focus()
			return m, textinput.Blink
		case "x", "d":
			if len(m.Filtered) > 0 && m.Cursor >= 0 && m.Cursor < len(m.Filtered) {
				m.Status = StatusConfirmDelete
			}
		}
	case tea.WindowSizeMsg:
		m.WindowWidth = msg.Width
		m.WindowHeight = msg.Height
		m.Progress.Width = msg.Width - 10
	}

	viewportHeight := m.WindowHeight - 10
	if viewportHeight < 5 {
		viewportHeight = 5
	}
	if m.Cursor < m.YOffset {
		m.YOffset = m.Cursor
	} else if m.Cursor >= m.YOffset+viewportHeight {
		m.YOffset = m.Cursor - viewportHeight + 1
	}

	return m, nil
}

func (m Model) updateSearching(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "enter":
			m.Status = StatusBrowsing
			m.TextInput.Blur()
			m.Cursor = 0
			return m, nil
		}
	}
	m.TextInput, cmd = m.TextInput.Update(msg)
	m.updateFiltered()
	return m, cmd
}

func (m Model) updateConfirmDelete(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "y", "Y":
			if m.Cursor >= 0 && m.Cursor < len(m.Filtered) {
				item := m.Filtered[m.Cursor]
				if err := os.RemoveAll(item.Path); err != nil {
					m.StatusMsg = fmt.Sprintf("Delete failed: %v", err)
				} else {
					m.subtractSizeFromAncestors(item.Size)
					m.removeItemFromCurrent(item)
					m.updateFiltered()
					m.clampCursor()
				}
			}
			m.Status = StatusBrowsing
		case "n", "N", "esc":
			m.Status = StatusBrowsing
		}
	}
	return m, nil
}

func (m *Model) subtractSizeFromAncestors(delta int64) {
	if delta <= 0 {
		return
	}
	if m.Current != nil {
		m.Current.Size -= delta
		if m.Current.Size < 0 {
			m.Current.Size = 0
		}
	}
	for _, anc := range m.Stack {
		if anc == nil {
			continue
		}
		anc.Size -= delta
		if anc.Size < 0 {
			anc.Size = 0
		}
		scanner.InvalidateSort(anc)
	}
}

func (m *Model) removeItemFromCurrent(target *scanner.Item) {
	if m.Current == nil || target == nil {
		return
	}
	m.Current.Children = filterOut(m.Current.Children, target)
	m.Current.Dirs = filterOut(m.Current.Dirs, target)
	m.Current.Files = filterOut(m.Current.Files, target)
}

func (m *Model) clampCursor() {
	if m.Cursor < 0 {
		m.Cursor = 0
		return
	}
	if m.Cursor >= len(m.Filtered) && len(m.Filtered) > 0 {
		m.Cursor = len(m.Filtered) - 1
		return
	}
	if len(m.Filtered) == 0 {
		m.Cursor = 0
	}
}

func filterOut(items []*scanner.Item, target *scanner.Item) []*scanner.Item {
	var result []*scanner.Item
	for _, item := range items {
		if item.Path != target.Path {
			result = append(result, item)
		}
	}
	return result
}

func (m Model) View() string {
	if m.Scanning {
		return GlobalPadding.Render(m.scanningView())
	}
	if m.Current == nil {
		return GlobalPadding.Render("No scan results available.")
	}

	viewportHeight := m.WindowHeight - 10
	if viewportHeight < 5 {
		viewportHeight = 5
	}

	var s strings.Builder
	pathTokens := strings.Split(m.Current.Path, string(filepath.Separator))
	trail := ""
	for i, token := range pathTokens {
		if token == "" {
			continue
		}
		if i == len(pathTokens)-1 {
			trail += BreadcrumbCurrent.Render(token)
		} else {
			trail += BreadcrumbPath.Render(token) + " " + BreadcrumbArrow.Render("❯") + " "
		}
	}
	if filepath.VolumeName(m.Current.Path) == m.Current.Path || m.Current.Path == "/" || m.Current.Path == "" {
		trail = BreadcrumbCurrent.Render("ROOT")
	}

	headerTop := TitleStyle.Render(" BOXSCAN ") + " " + trail
	s.WriteString(headerTop + "\n\n")

	if m.Status == StatusSearching || m.TextInput.Value() != "" {
		s.WriteString(SearchBoxStyle.Render(m.TextInput.View()) + "\n\n")
	} else {
		s.WriteString("\n\n")
	}

	if len(m.Filtered) == 0 {
		s.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("#777777")).Italic(true).PaddingLeft(2).Render("Empty Result") + "\n")
	} else {
		start := m.YOffset
		end := start + viewportHeight
		if end > len(m.Filtered) {
			end = len(m.Filtered)
		}

		for i := start; i < end; i++ {
			item := m.Filtered[i]
			cursor := "   "
			rowStyle := RowStyle
			const maxNameLen = 40
			maxRawWidth := maxNameLen
			if m.Cursor == i {
				// SelectedStyle adds PaddingRight(1), so reserve 1 cell before styling.
				maxRawWidth = maxNameLen - 1
			}
			truncated := truncateDisplayWidth(item.Name, maxRawWidth)
			if m.Cursor == i {
				cursor = " ❯ "
				truncated = SelectedStyle.Render(truncated)
				rowStyle = SelectedRowStyle
			}

			icon := FileIcon
			if item.IsDir {
				icon = FolderIcon
			} else {
				ext := strings.ToLower(filepath.Ext(item.Name))
				switch ext {
				case ".go":
					icon = IconGo
				case ".md":
					icon = IconMD
				case ".json":
					icon = IconJSON
				case ".js", ".ts", ".jsx", ".tsx":
					icon = IconJS
				case ".yaml", ".yml":
					icon = IconYAML
				case ".mp4", ".mkv", ".avi", ".mov":
					icon = IconVideo
				case ".jpg", ".png", ".gif", ".jpeg", ".webp":
					icon = IconImage
				case ".zip", ".tar", ".gz", ".rar":
					icon = IconZip
				case ".env":
					icon = IconEnv
				}
			}

			sizeStr := humanize.Bytes(uint64(item.Size))
			sizeStyled := SizeKBStyle.Render(sizeStr)
			if item.Size > 1024*1024*1024 {
				sizeStyled = SizeGBStyle.Render(sizeStr)
			} else if item.Size > 500*1024*1024 {
				sizeStyled = SizeMBStyle.Render(sizeStr)
			}

			percent := 0.0
			if m.Current.Size > 0 {
				percent = float64(item.Size) / float64(m.Current.Size)
			}
			progressBar := m.Progress.ViewAs(percent)

			padName := maxNameLen - lipgloss.Width(truncated)
			if padName < 0 {
				padName = 0
			}
			padSize := 10 - lipgloss.Width(sizeStyled)
			if padSize < 0 {
				padSize = 0
			}

			line := fmt.Sprintf("%s %s %s%s %s  %s",
				cursor, icon,
				truncated, strings.Repeat(" ", padName),
				strings.Repeat(" ", padSize)+sizeStyled, progressBar)
			renderedLine := rowStyle.Render(line)
			if m.WindowWidth > 0 && lipgloss.Width(renderedLine) < m.WindowWidth {
				renderedLine += rowStyle.Render(strings.Repeat(" ", m.WindowWidth-lipgloss.Width(renderedLine)))
			}
			s.WriteString(renderedLine + "\n")
		}
	}

	s.WriteString("\n")
	if m.Status == StatusConfirmDelete && m.Cursor >= 0 && m.Cursor < len(m.Filtered) {
		s.WriteString(TitleStyle.Background(lipgloss.Color("#E74C3C")).Render(" DELETE? ") + lipgloss.NewStyle().Foreground(lipgloss.Color("#FAFAFA")).Render(" Delete "+m.Filtered[m.Cursor].Name+"? (y/n)") + "\n")
	} else if m.StatusMsg != "" {
		s.WriteString(TitleStyle.Background(lipgloss.Color("#E74C3C")).Render(" ERROR ") + " " + lipgloss.NewStyle().Foreground(lipgloss.Color("#FAFAFA")).Render(m.StatusMsg) + "\n")
	} else {
		s.WriteString("\n")
	}

	helpLine := "q: quit | enter: open | b: back | /: search | x: delete | arrows: navigate"
	s.WriteString(FooterStyle.Width(m.WindowWidth).Align(lipgloss.Center).Render(helpLine))

	return lipgloss.Place(m.WindowWidth, m.WindowHeight, lipgloss.Left, lipgloss.Top, s.String())
}

func (m Model) scanningView() string {
	var s strings.Builder
	elapsed := time.Since(m.StartTime).Seconds()

	instant := m.ScanInstantOps
	if instant <= 0 && elapsed > 0 {
		instant = float64(m.ScanEntries) / elapsed
	}

	s.WriteString(HeaderStyle.Render("🚀 BOXSCAN ENGINE") + "\n\n")
	s.WriteString("  Analyzing Filesystem...\n\n")
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Phase:", StatsStyle.Render(m.ScanPhase)))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Instant:", StatsStyle.Render(fmt.Sprintf("%.0f ops/sec", instant))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Average:", StatsStyle.Render(fmt.Sprintf("%.0f ops/sec", m.ScanAvgOps))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Entries:", StatsStyle.Render(fmt.Sprintf("%d", m.ScanEntries))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Dirs/Files:", StatsStyle.Render(fmt.Sprintf("%d / %d", m.ScanDirs, m.ScanFiles))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Skipped:", StatsStyle.Render(fmt.Sprintf("%d", m.ScanSkipped))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Pending:", StatsStyle.Render(fmt.Sprintf("%d", m.ScanPendingMetadata))))
	s.WriteString(fmt.Sprintf("  %-10s %s\n", "Time:", StatsStyle.Render(fmt.Sprintf("%.1fs", elapsed))))
	s.WriteString(fmt.Sprintf("\n  %-10s %s\n\n", "Path:", lipgloss.NewStyle().Foreground(lipgloss.Color("#777777")).Render(m.ScanPath)))
	// Indeterminate progress bar: move based on entries and elapsed time.
	barPhase := math.Mod(elapsed/2.0, 1.0)
	if m.ScanEntries > 0 {
		barPhase = math.Mod(float64(m.ScanEntries)/50000.0, 1.0)
	}
	if m.ScanPhase == "metadata" {
		barPhase = 0.5 + 0.5*math.Mod(elapsed/2.0, 1.0)
	}
	s.WriteString("  " + m.Progress.ViewAs(barPhase) + " \n")
	return s.String()
}

func truncateDisplayWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxWidth {
		return s
	}
	if maxWidth <= 3 {
		return strings.Repeat(".", maxWidth)
	}
	runes := []rune(s)
	truncated := s
	for len(runes) > 0 && lipgloss.Width(truncated) > maxWidth-3 {
		runes = runes[:len(runes)-1]
		truncated = string(runes)
	}
	return truncated + "..."
}
