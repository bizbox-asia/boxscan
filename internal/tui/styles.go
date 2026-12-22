package tui

import (
	"github.com/charmbracelet/lipgloss"
)

var (
	GlobalPadding = lipgloss.NewStyle().Padding(1, 2)

	HeaderStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FFFFFF")).
			Background(lipgloss.Color("#8A2BE2")).
			Padding(0, 2).
			Bold(true).
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#8A2BE2")).
			MarginBottom(1)

	SelectedStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#00FFCC")).
			Bold(true).
			Background(lipgloss.Color("#333333")).
			PaddingRight(1)

	FolderIcon = lipgloss.NewStyle().Foreground(lipgloss.Color("#F1C40F")).Render("")
	FileIcon   = lipgloss.NewStyle().Foreground(lipgloss.Color("#3498DB")).Render("")

	SizeGBStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF4D4D")).Bold(true)
	SizeMBStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD93D")).Bold(true)
	SizeKBStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#6BCB77"))

	FooterStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#A0A0A0")).
			Italic(true).
			MarginTop(1)

	TitleStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FFFFFF")).
			Background(lipgloss.Color("#FF5722")).
			Padding(0, 1).
			Bold(true)

	StatsStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#00FFCC")).
			Bold(true)

	IconGo    = lipgloss.NewStyle().Foreground(lipgloss.Color("#00ADD8")).Render("")
	IconMD    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Render("")
	IconJSON  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FBC02D")).Render("")
	IconJS    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F7DF1E")).Render("")
	IconYAML  = lipgloss.NewStyle().Foreground(lipgloss.Color("#CB171E")).Render("")
	IconVideo = lipgloss.NewStyle().Foreground(lipgloss.Color("#E74C3C")).Render("")
	IconImage = lipgloss.NewStyle().Foreground(lipgloss.Color("#9B59B6")).Render("")
	IconZip   = lipgloss.NewStyle().Foreground(lipgloss.Color("#E67E22")).Render("")
	IconEnv   = lipgloss.NewStyle().Foreground(lipgloss.Color("#2ECC71")).Render("")

	BreadcrumbPath = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#CCD1D1")).
			Background(lipgloss.Color("#34495E")).
			Padding(0, 1)

	BreadcrumbArrow = lipgloss.NewStyle().Foreground(lipgloss.Color("#7F8C8D"))

	BreadcrumbCurrent = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#FFFFFF")).
				Background(lipgloss.Color("#8E44AD")).
				Padding(0, 1).Bold(true)

	RowStyle = lipgloss.NewStyle().Padding(0, 1)

	SelectedRowStyle = lipgloss.NewStyle().
				Background(lipgloss.Color("#2C3E50")).
				Padding(0, 1)

	SearchBoxStyle = lipgloss.NewStyle().
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("#3498DB")).
			PaddingLeft(1).
			Width(40)
)
