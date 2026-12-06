package ui

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"github.com/charmbracelet/lipgloss"
	"github.com/felixls/fm/internal/model"
)

// permMasks maps permission bit indices (0-8) to their os.FileMode bits.
// Order: owner rwx, group rwx, others rwx.
var permMasks = [9]os.FileMode{0o400, 0o200, 0o100, 0o040, 0o020, 0o010, 0o004, 0o002, 0o001}

// permChars holds the character for each permission bit index.
const permChars = "rwxrwxrwx"

// renderInfoOverlay renders the file info overlay centered on top of base.
func (a *App) renderInfoOverlay(base string) string {
	content := a.buildInfoContent()
	box := a.styles.OverlayBorder.
		Padding(1, 3).
		Render(content)
	return a.applyOverlay(base, box)
}

func (a *App) buildInfoContent() string {
	fi := a.infoFi
	if fi == nil {
		return a.styles.OverlayHint.Render("No info available")
	}

	var sb strings.Builder

	icon := "📄"
	switch {
	case fi.IsDir():
		icon = "📁"
	case fi.Mode()&0o111 != 0:
		icon = "⚡"
	case fi.Mode()&os.ModeSymlink != 0:
		icon = "🔗"
	}

	sb.WriteString(a.styles.OverlayTitle.Render(icon + " " + fileTypeStr(fi, a.infoPath)))
	sb.WriteString("\n\n")

	ownerStr, groupStr, nlink := uidGidNlink(fi)

	labelStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5")).Bold(true)
	valueStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#ABB7B7"))

	rows := []struct{ label, value string }{
		{"Name", fi.Name()},
		{"Path", a.infoPath},
		{"Size", fmt.Sprintf("%s (%s bytes)", model.HumanSize(fi.Size()), strconv.FormatInt(fi.Size(), 10))},
		{"Modified", fi.ModTime().Format("2006-01-02 15:04:05")},
		{"Owner", ownerStr},
		{"Group", groupStr},
		{"Links", strconv.FormatUint(nlink, 10)},
	}

	maxLabel := 0
	for _, r := range rows {
		if len(r.label) > maxLabel {
			maxLabel = len(r.label)
		}
	}

	for _, r := range rows {
		fmt.Fprintf(&sb, "  %-*s  %s\n",
			maxLabel, labelStyle.Render(r.label), valueStyle.Render(r.value))
	}

	sb.WriteString("\n")
	sb.WriteString(a.renderPermEditor())
	sb.WriteString("\n")
	sb.WriteString(a.styles.OverlayHint.Render(
		"←/→ or h/l move  space toggle  enter=apply  esc=cancel"))

	return sb.String()
}

// renderPermEditor renders the interactive permission grid.
func (a *App) renderPermEditor() string {
	cursorStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("#00D4AA")).
		Foreground(lipgloss.Color("#000000")).Bold(true)
	setStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#00D4AA"))
	unsetStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#444444"))
	groupStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#7FB3D5"))

	var bits strings.Builder
	bits.WriteString("  ")

	for i := range 9 {
		if i == 3 || i == 6 {
			bits.WriteString("   ")
		}

		isSet := a.infoMode&permMasks[i] != 0
		ch := string(permChars[i])
		if !isSet {
			ch = "-"
		}

		switch {
		case i == a.infoCursor:
			bits.WriteString(cursorStyle.Render(ch))
		case isSet:
			bits.WriteString(setStyle.Render(ch))
		default:
			bits.WriteString(unsetStyle.Render(ch))
		}

		if i%3 < 2 {
			bits.WriteString(" ")
		}
	}

	oct := fmt.Sprintf("0o%03o", a.infoMode.Perm())
	sym := permString(a.infoMode)

	labels := fmt.Sprintf("  %s   %s   %s",
		groupStyle.Render("Owner"),
		groupStyle.Render("Group"),
		groupStyle.Render("Other"))

	octStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#F0C419"))
	symStr := sym[:3] + " " + sym[3:6] + " " + sym[6:]

	return fmt.Sprintf("%s\n%s\n  %s   %s %s\n",
		bits.String(),
		labels,
		groupStyle.Render("Perm:"),
		symStr,
		octStyle.Render(oct))
}

// togglePermBit toggles the permission bit at the given index (0-8).
func (a *App) togglePermBit(idx int) {
	if idx < 0 || idx >= 9 {
		return
	}
	a.infoMode ^= permMasks[idx]
}

// fileTypeStr returns a human-readable file type string.
func fileTypeStr(fi os.FileInfo, path string) string {
	mode := fi.Mode()
	switch {
	case mode&os.ModeDir != 0:
		return "Directory"
	case mode&os.ModeSymlink != 0:
		dest, err := os.Readlink(path)
		if err == nil && dest != "" {
			return "Symlink → " + dest
		}
		return "Symlink"
	case mode&os.ModeNamedPipe != 0:
		return "Named pipe"
	case mode&os.ModeSocket != 0:
		return "Socket"
	case mode&os.ModeDevice != 0:
		return "Block device"
	case mode&os.ModeCharDevice != 0:
		return "Character device"
	case mode&0o111 != 0:
		return "Executable file"
	default:
		return "Regular file"
	}
}

// uidGidNlink extracts owner name, group name, and hard link count.
func uidGidNlink(fi os.FileInfo) (string, string, uint64) {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "?", "?", 0
	}

	uid := strconv.FormatUint(uint64(stat.Uid), 10)
	gid := strconv.FormatUint(uint64(stat.Gid), 10)

	ownerStr := uid
	if u, err := user.LookupId(uid); err == nil {
		ownerStr = fmt.Sprintf("%s (%s)", u.Username, uid)
	}

	groupStr := gid
	if g, err := user.LookupGroupId(gid); err == nil {
		groupStr = fmt.Sprintf("%s (%s)", g.Name, gid)
	}

	return ownerStr, groupStr, uint64(stat.Nlink)
}

// permString returns the 9-character symbolic permission string (e.g. "rwxr-xr-x").
func permString(mode os.FileMode) string {
	p := mode.Perm()
	chars := []byte("---------")
	if p&0o400 != 0 {
		chars[0] = 'r'
	}
	if p&0o200 != 0 {
		chars[1] = 'w'
	}
	if p&0o100 != 0 {
		chars[2] = 'x'
	}
	if p&0o040 != 0 {
		chars[3] = 'r'
	}
	if p&0o020 != 0 {
		chars[4] = 'w'
	}
	if p&0o010 != 0 {
		chars[5] = 'x'
	}
	if p&0o004 != 0 {
		chars[6] = 'r'
	}
	if p&0o002 != 0 {
		chars[7] = 'w'
	}
	if p&0o001 != 0 {
		chars[8] = 'x'
	}
	return string(chars)
}
