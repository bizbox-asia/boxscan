package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/bizbox-asia/boxscan/internal/scanner"
)

func TestViewNilCurrentDoesNotPanic(t *testing.T) {
	m := NewModel(nil)
	out := m.View()
	if !strings.Contains(out, "No scan results available") {
		t.Fatalf("expected fallback message, got %q", out)
	}
}

func TestDeleteKeyOnEmptyListDoesNotPanic(t *testing.T) {
	root := &scanner.Item{Name: "empty", Path: "/tmp/empty", IsDir: true}
	m := NewModel(root)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	um := updated.(Model)
	if um.Status == StatusConfirmDelete {
		t.Fatalf("expected StatusConfirmDelete not to be entered on empty list")
	}
	_ = um.View()
}

func TestViewSelectedLongNamePreservesANSIAndWidth(t *testing.T) {
	longName := strings.Repeat("a", 60) + ".txt"
	shortName := "short.txt"
	root := &scanner.Item{
		Name:  "root",
		Path:  "/tmp/root",
		IsDir: true,
		Size:  200,
		Files: []*scanner.Item{
			{Name: longName, Path: "/tmp/root/" + longName, Size: 150},
			{Name: shortName, Path: "/tmp/root/" + shortName, Size: 50},
		},
	}

	m := NewModel(root)
	m.WindowWidth = 120
	m.WindowHeight = 20
	m.Cursor = 0

	rendered := m.View()
	var selectedLine, secondLine string
	for _, line := range strings.Split(rendered, "\n") {
		if strings.Contains(line, "❯") {
			selectedLine = line
		} else if strings.Contains(line, shortName) {
			secondLine = line
		}
	}
	if selectedLine == "" || secondLine == "" {
		t.Fatalf("expected both rows in view:\n%s", rendered)
	}
	// Ensure truncation ellipsis is present and ANSI reset wasn't sliced off.
	if !strings.Contains(selectedLine, "...") {
		t.Fatalf("expected truncated ellipsis in selected line: %q", selectedLine)
	}
	if lipgloss.Width(selectedLine) != lipgloss.Width(secondLine) {
		t.Fatalf("row width mismatch: selected=%d second=%d", lipgloss.Width(selectedLine), lipgloss.Width(secondLine))
	}
}

func TestSearchFindsEntriesBeyondTopK(t *testing.T) {
	root := &scanner.Item{Name: "root", Path: "/tmp/root", IsDir: true, Size: 1000}
	root.Files = []*scanner.Item{
		{Name: "big-1.dat", Path: "/tmp/root/big-1.dat", Size: 500},
		{Name: "big-2.dat", Path: "/tmp/root/big-2.dat", Size: 400},
		{Name: "needle-small.txt", Path: "/tmp/root/needle-small.txt", Size: 10},
	}

	m := NewModel(root)
	m.SortTopK = 2
	scanner.InvalidateSort(root)
	m.updateFiltered()
	if len(m.Filtered) != 2 {
		t.Fatalf("expected TopK=2 children, got %d", len(m.Filtered))
	}

	m.TextInput.SetValue("needle")
	m.updateFiltered()
	if len(m.Filtered) != 1 || m.Filtered[0].Name != "needle-small.txt" {
		t.Fatalf("expected search to find needle-small.txt beyond TopK, got %+v", m.Filtered)
	}
}

func TestConfirmDeleteUpdatesParentSizes(t *testing.T) {
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(subDir, "victim.txt")
	if err := os.WriteFile(targetPath, []byte("1234567890"), 0o644); err != nil {
		t.Fatal(err)
	}

	victim := &scanner.Item{Name: "victim.txt", Path: targetPath, Size: 10}
	sub := &scanner.Item{Name: "sub", Path: subDir, IsDir: true, Size: 10, Files: []*scanner.Item{victim}}
	root := &scanner.Item{Name: "root", Path: tmp, IsDir: true, Size: 10, Dirs: []*scanner.Item{sub}}

	m := NewModel(root)
	m.Stack = []*scanner.Item{root}
	m.Current = sub
	m.updateFiltered()
	m.Status = StatusConfirmDelete

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	um := updated.(Model)
	if um.Current.Size != 0 {
		t.Fatalf("expected current size 0 after delete, got %d", um.Current.Size)
	}
	if um.Stack[0].Size != 0 {
		t.Fatalf("expected ancestor size 0 after delete, got %d", um.Stack[0].Size)
	}
	if len(um.Filtered) != 0 {
		t.Fatalf("expected empty filtered list after delete, got %d", len(um.Filtered))
	}
}
