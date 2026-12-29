// Package ui implements the terminal user interface for fm.
//
// It uses bubbletea (Elm Architecture) with lipgloss for styling.
// The layout is a dual-pane file manager inspired by Norton Commander.
package ui

import "github.com/charmbracelet/lipgloss"

// Styles holds all lipgloss styles used by the UI.
type Styles struct {
	// Panes
	ActivePane   lipgloss.Style
	InactivePane lipgloss.Style

	// Entries
	DirName          lipgloss.Style
	FileName         lipgloss.Style
	ExecName         lipgloss.Style
	SymlinkName      lipgloss.Style
	ArchiveName      lipgloss.Style
	GitDirtyName     lipgloss.Style
	GitUntrackedName lipgloss.Style
	GitCleanName     lipgloss.Style
	GitHeader        lipgloss.Style
	SelectedRow      lipgloss.Style
	Cursor           lipgloss.Style
	CursorName       lipgloss.Style
	CursorSize       lipgloss.Style
	Size             lipgloss.Style
	ParentEntry      lipgloss.Style

	// Path header
	PathActive   lipgloss.Style
	PathInactive lipgloss.Style
	Separator    lipgloss.Style

	// Status bar
	Status   lipgloss.Style
	Progress lipgloss.Style
	BarFull  lipgloss.Style
	BarEmpty lipgloss.Style
	Flash    lipgloss.Style
	Warning  lipgloss.Style
	Prompt   lipgloss.Style

	// Rename input
	RenameCursor lipgloss.Style
	RenameLabel  lipgloss.Style

	// Overlays
	OverlayBorder lipgloss.Style
	OverlayTitle  lipgloss.Style
	OverlayHint   lipgloss.Style
}

// DefaultStyles returns the default set of styles matching the dfree palette.
func DefaultStyles() Styles {
	rounded := lipgloss.RoundedBorder()

	return Styles{
		ActivePane: lipgloss.NewStyle().
			Border(rounded).
			BorderForeground(lipgloss.Color("#00D4AA")).
			Padding(0, 1),

		InactivePane: lipgloss.NewStyle().
			Border(rounded).
			BorderForeground(lipgloss.Color("#444444")).
			Padding(0, 1),

		DirName:     lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5")).Bold(true),
		FileName:    lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7")),
		ExecName:    lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")),
		SymlinkName: lipgloss.NewStyle().Foreground(lipgloss.Color("#C39BD3")),
		ArchiveName: lipgloss.NewStyle().Foreground(lipgloss.Color("#C39BD3")),

		GitDirtyName:     lipgloss.NewStyle().Foreground(lipgloss.Color("#F0AD4E")),
		GitUntrackedName: lipgloss.NewStyle().Foreground(lipgloss.Color("#FF79C6")),
		GitCleanName:     lipgloss.NewStyle().Foreground(lipgloss.Color("#6BCB77")),
		GitHeader:        lipgloss.NewStyle().Foreground(lipgloss.Color("#666666")),
		SelectedRow:      lipgloss.NewStyle().Background(lipgloss.Color("#2A2A3A")),
		Cursor:           lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")).Bold(true),
		CursorName:       lipgloss.NewStyle().Foreground(lipgloss.Color("#F0C419")).Bold(true),
		CursorSize:       lipgloss.NewStyle().Foreground(lipgloss.Color("#F0C419")).Bold(true),
		Size:             lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")),
		ParentEntry:      lipgloss.NewStyle().Foreground(lipgloss.Color("#666666")),

		PathActive:   lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")).Bold(true),
		PathInactive: lipgloss.NewStyle().Foreground(lipgloss.Color("#666666")),
		Separator:    lipgloss.NewStyle().Foreground(lipgloss.Color("#333333")),

		Status:   lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")).Padding(0, 0),
		Progress: lipgloss.NewStyle().Foreground(lipgloss.Color("#F0AD4E")),
		BarFull:  lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")),
		BarEmpty: lipgloss.NewStyle().Foreground(lipgloss.Color("#333333")),
		Flash:    lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")),
		Warning:  lipgloss.NewStyle().Foreground(lipgloss.Color("#F0AD4E")).Bold(true),
		Prompt:   lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")),

		RenameCursor: lipgloss.NewStyle().Background(lipgloss.Color("#00D4AA")).Foreground(lipgloss.Color("#000000")),
		RenameLabel:  lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5")).Bold(true),

		OverlayBorder: lipgloss.NewStyle().Border(rounded).BorderForeground(lipgloss.Color("#00D4AA")),
		OverlayTitle:  lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA")).Bold(true),
		OverlayHint:   lipgloss.NewStyle().Foreground(lipgloss.Color("#666666")),
	}
}
