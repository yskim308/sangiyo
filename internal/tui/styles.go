package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

var (
	colorAccent  = lipgloss.Color("63")  // indigo
	colorCyan    = lipgloss.Color("45")  // cyan
	colorGreen   = lipgloss.Color("42")  // explicit BT / applied
	colorAmber   = lipgloss.Color("214") // inferred BT / saved
	colorRed     = lipgloss.Color("203") // error / hidden
	colorMuted   = lipgloss.Color("244")
	colorSubtle  = lipgloss.Color("238")
	colorSurface = lipgloss.Color("236")
	colorText    = lipgloss.Color("252")

	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorText).
			Background(lipgloss.Color("235")).
			Padding(0, 1)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231")).
			Background(colorAccent).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	stylePillActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colorCyan).
			Padding(0, 1)

	stylePillInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	stylePane = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorSubtle).
			Padding(0, 1)

	styleSelectedRow = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("231")).
				Background(colorSurface)

	styleNormalRow = lipgloss.NewStyle().
			Foreground(colorText)

	styleBadgeExplicit = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("232")).
				Background(colorGreen).
				Padding(0, 1)

	styleBadgeInferred = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("232")).
				Background(colorAmber).
				Padding(0, 1)

	styleBadgeMuted = lipgloss.NewStyle().
			Foreground(colorMuted).
			Background(lipgloss.Color("237")).
			Padding(0, 1)

	styleTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231"))

	styleLabel = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorCyan)

	styleMuted = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleFooter = lipgloss.NewStyle().
			Foreground(colorMuted).
			Background(lipgloss.Color("235")).
			Padding(0, 1)

	styleStatusOK = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorGreen)

	styleStatusErr = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorRed)

	styleModal = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(colorAccent).
			Background(lipgloss.Color("235")).
			Padding(1, 2)
)

// padTruncate fits s into exactly width terminal cells (handling 2-cell Korean CJK runes cleanly).
func padTruncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	w := runewidth.StringWidth(s)
	if w > width {
		if width <= 1 {
			return runewidth.Truncate(s, width, "")
		}
		s = runewidth.Truncate(s, width, "…")
		w = runewidth.StringWidth(s)
	}
	if w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}

// wrapText wraps text cleanly to maxWidth terminal cells (CJK-aware).
func wrapText(s string, maxWidth int) string {
	if maxWidth <= 10 {
		return s
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if runewidth.StringWidth(para) <= maxWidth {
			out = append(out, para)
			continue
		}
		var line strings.Builder
		lineW := 0
		for _, r := range para {
			rw := runewidth.RuneWidth(r)
			if lineW+rw > maxWidth {
				out = append(out, line.String())
				line.Reset()
				lineW = 0
			}
			line.WriteRune(r)
			lineW += rw
		}
		if line.Len() > 0 {
			out = append(out, line.String())
		}
	}
	return strings.Join(out, "\n")
}
