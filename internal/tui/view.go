package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func (m Model) View() tea.View {
	if m.width == 0 || m.height == 0 {
		v := tea.NewView("Loading sangiyo...")
		v.AltScreen = true
		return v
	}

	header := m.renderHeader()
	filterBar := m.renderFilterBar()
	body := m.renderBody()
	footer := m.renderFooter()

	screen := lipgloss.JoinVertical(lipgloss.Left, header, filterBar, body, footer)

	var v tea.View
	switch m.mode {
	case modeFilterMenu:
		v = tea.NewView(m.overlayModal(m.renderFilterMenu()))
	case modeHelp:
		v = tea.NewView(m.overlayModal(m.renderHelpModal()))
	case modeEditCareer:
		modal := m.renderEditCareerModal()
		v = tea.NewView(m.overlayModal(modal))
		if cur := m.careerInput.Cursor(); cur != nil {
			modalW := lipgloss.Width(modal)
			modalH := lipgloss.Height(modal)
			offsetX := max(0, (m.width-modalW)/2) + 3  // border(1) + left pad(2)
			offsetY := max(0, (m.height-modalH)/2) + 4 // border(1) + top pad(1) + title(1) + blank(1)
			cur.Position.X += offsetX
			cur.Position.Y += offsetY
			v.Cursor = cur
		}
	default:
		v = tea.NewView(screen)
		if m.mode == modeSearch {
			if cur := m.searchInput.Cursor(); cur != nil {
				cur.Position.X += 9 // left pad(1) + "Search: "(8)
				cur.Position.Y += 1 // below header(1)
				v.Cursor = cur
			}
		}
	}

	v.AltScreen = true
	return v
}

func (m Model) renderHeader() string {
	jobsLabel := fmt.Sprintf("[1] Jobs (%d)", m.totalJobs)
	compsLabel := fmt.Sprintf("[2] Companies (%d)", m.totalComps)

	var t1, t2 string
	if m.tab == tabJobs {
		t1 = styleTabActive.Render(jobsLabel)
		t2 = styleTabInactive.Render(compsLabel)
	} else {
		t1 = styleTabInactive.Render(jobsLabel)
		t2 = styleTabActive.Render(compsLabel)
	}

	syncBadge := styleMuted.Render("Sync: idle")
	if m.syncing {
		syncBadge = styleBadgeInferred.Render("Syncing...")
	}

	left := styleHeader.Render(" sangiyo ") + " " + t1 + " " + t2
	gap := max(1, m.width-lipgloss.Width(left)-lipgloss.Width(syncBadge)-2)
	return lipgloss.NewStyle().
		Width(m.width).
		Background(lipgloss.Color("235")).
		Render(left + strings.Repeat(" ", gap) + syncBadge)
}

func (m Model) renderFilterBar() string {
	if m.mode == modeSearch {
		return lipgloss.NewStyle().
			Width(m.width).
			Padding(0, 1).
			Render(styleLabel.Render("Search: ") + m.searchInput.View())
	}

	var parts []string
	if m.tab == tabJobs {
		for i, lbl := range jobFilterLabels {
			pill := fmt.Sprintf("%s (%d)", lbl, m.jobFilterCount(i))
			if i == m.jobFilterIdx {
				if m.jobFilterNot && i > 0 {
					pill = fmt.Sprintf("NOT %s (%d)", lbl, len(m.allJobs))
					parts = append(parts, styleBadgeInferred.Render(pill))
				} else {
					parts = append(parts, stylePillActive.Render(pill))
				}
			} else {
				parts = append(parts, stylePillInactive.Render(pill))
			}
		}
		if m.jobSearch != "" {
			parts = append(parts, styleLabel.Render(fmt.Sprintf(" /%s (%d · Esc clear)", m.jobSearch, len(m.jobs))))
		}
	} else {
		for i, lbl := range companyStatusLabels {
			pill := fmt.Sprintf("%s (%d)", lbl, m.companyStatusCount(i))
			if i == m.compStatusIdx {
				parts = append(parts, stylePillActive.Render(pill))
			} else {
				parts = append(parts, stylePillInactive.Render(pill))
			}
		}
		ats := companyATSOptions[m.compATSIdx]
		if ats != "" {
			prefix := "ATS:"
			cnt := m.atsCounts[ats]
			if m.compATSNot {
				prefix = "NOT ATS:"
				cnt = len(m.allCompanies)
			}
			parts = append(parts, styleBadgeInferred.Render(fmt.Sprintf("%s%s (%d)", prefix, ats, cnt)))
		}
		if m.compSearch != "" {
			parts = append(parts, styleLabel.Render(fmt.Sprintf(" /%s (%d · Esc clear)", m.compSearch, len(m.companies))))
		}
	}

	return lipgloss.NewStyle().Width(m.width).MaxHeight(1).Padding(0, 1).Render(strings.Join(parts, " "))
}

func (m Model) renderBody() string {
	leftW := m.leftPaneWidth()
	rightW := m.rightPaneWidth()
	h := m.listHeight()
	innerH := max(3, h-2)

	var leftContent, rightContent string
	if m.tab == tabJobs {
		leftContent = m.renderJobsList(leftW-4, innerH)
		rightContent = m.jobViewport.View()
	} else {
		leftContent = m.renderCompaniesList(leftW-4, innerH)
		rightContent = m.compViewport.View()
	}

	leftPane := stylePane.Width(leftW).Height(h).MaxHeight(h).Render(leftContent)
	rightPane := stylePane.Width(rightW).Height(h).MaxHeight(h).Render(rightContent)
	return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
}

func (m Model) renderJobsList(innerW, h int) string {
	if len(m.jobs) == 0 {
		return styleMuted.Render("No jobs match the current filter.\n\nPress 'r' to sync jobs or '[' / ']' to change filter.")
	}

	compW := 14
	btW := 4
	stW := 3
	titleW := max(10, innerW-compW-btW-stW-3)

	header := styleMuted.Render(
		padTruncate("ST", stW) + " " +
			padTruncate("BT", btW) + " " +
			padTruncate("Company", compW) + " " +
			padTruncate("Title", titleW),
	)

	visible := max(1, h-1)
	end := min(len(m.jobs), m.jobScroll+visible)

	rows := []string{header}
	for i := m.jobScroll; i < end; i++ {
		j := m.jobs[i]
		st := " "
		switch j.Status {
		case "saved":
			st = "★"
		case "applied":
			st = "✓"
		case "new":
			st = "•"
		case "dismissed":
			st = "×"
		}
		bt := "   "
		switch j.BTSignal {
		case "EXPLICIT":
			bt = "EXP"
		case "INFERRED":
			bt = "INF"
		}

		prefix := " "
		if i == m.jobIdx {
			prefix = ">"
		}
		line := prefix + padTruncate(st, stW-1) + " " +
			padTruncate(bt, btW) + " " +
			padTruncate(j.CompanyName, compW) + " " +
			padTruncate(j.Title, titleW)

		if i == m.jobIdx {
			rows = append(rows, styleSelectedRow.Render(line))
		} else {
			rows = append(rows, styleNormalRow.Render(line))
		}
	}

	return strings.Join(rows, "\n")
}

func (m Model) renderCompaniesList(innerW, h int) string {
	if len(m.companies) == 0 {
		return styleMuted.Render("No companies match the current filter.\n\nPress 'f' for options or 'R' to sync MMA companies.")
	}

	atsW := 10
	jobsW := 5
	regW := 14
	nameW := max(10, innerW-atsW-jobsW-regW-4)

	header := styleMuted.Render(
		" " + padTruncate("Company", nameW) + " " +
			padTruncate("Region", regW) + " " +
			padTruncate("ATS", atsW) + " " +
			padTruncate("Jobs", jobsW),
	)

	visible := max(1, h-1)
	end := min(len(m.companies), m.compScroll+visible)

	rows := []string{header}
	for i := m.compScroll; i < end; i++ {
		c := m.companies[i]
		ats := c.ATSType
		if ats == "" {
			ats = "-"
		}
		if c.CareerURLSource == "manual" {
			ats += "*"
		}
		jCnt := fmt.Sprintf("%d", m.jobCounts[c.ID])

		prefix := " "
		if i == m.compIdx {
			prefix = ">"
		}
		line := prefix +
			padTruncate(c.NormalizedName, nameW) + " " +
			padTruncate(c.Region, regW) + " " +
			padTruncate(ats, atsW) + " " +
			padTruncate(jCnt, jobsW)

		if i == m.compIdx {
			rows = append(rows, styleSelectedRow.Render(line))
		} else {
			rows = append(rows, styleNormalRow.Render(line))
		}
	}

	return strings.Join(rows, "\n")
}

func (m *Model) refreshDetailViewport() {
	wrapW := max(20, m.rightPaneWidth()-6)

	if m.tab == tabJobs {
		if len(m.jobs) == 0 {
			m.jobViewport.SetContent(styleMuted.Render("Select a job to inspect its details and description."))
			return
		}
		j := m.jobs[m.jobIdx]

		var badge string
		switch j.BTSignal {
		case "EXPLICIT":
			badge = styleBadgeExplicit.Render("EXPLICIT 병특")
		case "INFERRED":
			badge = styleBadgeInferred.Render("INFERRED JUNIOR")
		default:
			badge = styleBadgeMuted.Render("DESIGNATED CO.")
		}

		var b strings.Builder
		b.WriteString(badge + "  " + styleBadgeMuted.Render(strings.ToUpper(j.Source)) + "  " + styleBadgeMuted.Render(strings.ToUpper(j.Status)) + "\n\n")
		b.WriteString(styleTitle.Render(wrapText(j.Title, wrapW)) + "\n\n")
		b.WriteString(styleLabel.Render("Company:    ") + j.CompanyName + "\n")
		if j.Department != "" {
			b.WriteString(styleLabel.Render("Department: ") + j.Department + "\n")
		}
		if j.Experience != "" {
			b.WriteString(styleLabel.Render("Experience: ") + j.Experience + "\n")
		}
		if j.Location != "" {
			b.WriteString(styleLabel.Render("Location:   ") + wrapText(j.Location, wrapW-12) + "\n")
		}
		if j.Deadline != "" {
			b.WriteString(styleLabel.Render("Deadline:   ") + j.Deadline + "\n")
		}
		b.WriteString(styleLabel.Render("URL:        ") + styleMuted.Render(wrapText(j.URL, wrapW-12)) + "\n")
		b.WriteString("\n" + styleMuted.Render(strings.Repeat("─", wrapW)) + "\n\n")

		switch {
		case strings.TrimSpace(j.Description) != "":
			b.WriteString(wrapText(j.Description, wrapW))
		case m.loadingDesc == j.ID:
			b.WriteString(styleMuted.Render("Loading job description..."))
		default:
			b.WriteString(styleMuted.Render("No inline description available. Press 'o' to open in browser."))
		}

		m.jobViewport.SetContent(b.String())
		return
	}

	// Companies detail pane
	if len(m.companies) == 0 {
		m.compViewport.SetContent(styleMuted.Render("Select a company to inspect its MMA and ATS details."))
		return
	}
	c := m.companies[m.compIdx]

	var b strings.Builder
	b.WriteString(styleTitle.Render(c.NormalizedName))
	if c.RawName != c.NormalizedName {
		b.WriteString("  " + styleMuted.Render("("+c.RawName+")"))
	}
	b.WriteString("\n\n")
	b.WriteString(styleLabel.Render("Service:    ") + c.ServiceType + " / " + c.IndustryName + "\n")
	if c.SizeName != "" {
		b.WriteString(styleLabel.Render("Size:       ") + c.SizeName + "\n")
	}
	if c.DesignatedYear != "" {
		b.WriteString(styleLabel.Render("Designated: ") + c.DesignatedYear + "\n")
	}
	b.WriteString(styleLabel.Render("Address:    ") + wrapText(c.Address, wrapW-12) + "\n")
	b.WriteString(styleLabel.Render("Homepage:   ") + nonEmptyOrDash(c.HomepageURL) + "\n")
	b.WriteString(styleLabel.Render("Career URL: ") + nonEmptyOrDash(c.CareerURL) + "\n")
	atsInfo := nonEmptyOrDash(c.ATSType)
	if c.CareerURLSource != "" {
		atsInfo += " (" + c.CareerURLSource + ")"
	}
	b.WriteString(styleLabel.Render("ATS:        ") + atsInfo + "\n")
	if c.Hidden {
		b.WriteString(styleStatusErr.Render("Status:     HIDDEN (press B to unhide)") + "\n")
	}

	b.WriteString("\n" + styleMuted.Render(strings.Repeat("─", wrapW)) + "\n\n")
	if m.selectedCompID == c.ID && len(m.selectedCompJobs) > 0 {
		b.WriteString(styleLabel.Render(fmt.Sprintf("Scraped Jobs (%d):", len(m.selectedCompJobs))) + "\n\n")
		for _, j := range m.selectedCompJobs {
			tag := ""
			if j.BTSignal == "EXPLICIT" {
				tag = "[병특] "
			} else if j.IsJunior {
				tag = "[JR] "
			}
			b.WriteString("• " + tag + wrapText(j.Title, wrapW-4) + "\n")
		}
	} else {
		b.WriteString(styleMuted.Render("No scraped jobs for this company yet.\nPress 'e' to set/lock a career URL, or 'h' to check its homepage."))
	}

	m.compViewport.SetContent(b.String())
}

func (m Model) renderFooter() string {
	var hints string
	if m.tab == tabJobs {
		hints = "j/k:Move  J/K:Scroll  [/]:Filter  f:Options  /:Search  o:Open  s:Save  a:Applied  x:Dismiss  B:HideCo  r:SyncJobs  Tab:Companies  ?:Help  q:Quit"
	} else {
		hints = "j/k:Move  [/]:Status  f:Options  /:Search  e:SetURL  o:Open  h:Homepage  B:Hide  R:SyncMMA  D:Discover  Tab:Jobs  ?:Help  q:Quit"
	}

	avail := max(10, m.width-2)
	statusText := m.statusMsg
	if m.statusErr {
		statusText = "Error: " + statusText
	}
	// Reserve room for keybind hints so a long status message doesn't crowd them out.
	maxStatus := max(16, avail/3)
	statusTrimmed := strings.TrimSpace(padTruncate(statusText, maxStatus))
	var statusStyled string
	if m.statusErr {
		statusStyled = styleStatusErr.Render(statusTrimmed)
	} else {
		statusStyled = styleStatusOK.Render(statusTrimmed)
	}

	sep := "  │  "
	rem := max(0, avail-lipgloss.Width(statusStyled)-len(sep))
	hintsTrimmed := strings.TrimSpace(padTruncate(hints, rem))

	line := statusStyled + styleMuted.Render(sep+hintsTrimmed)
	return styleFooter.Width(m.width).MaxHeight(1).Render(line)
}

func (m Model) renderFilterMenu() string {
	var b strings.Builder
	if m.tab == tabJobs {
		b.WriteString(styleTitle.Render("Jobs Filter / Options") + "\n\n")
		notBox := "[ ]"
		if m.jobFilterNot {
			notBox = "[x]"
		}
		notCursor := "  "
		if m.filterMenuIdx == 0 {
			notCursor = "> "
		}
		b.WriteString(fmt.Sprintf("%s%s NOT (invert active filter)\n\n", notCursor, notBox))

		for i, lbl := range jobFilterLabels {
			cursor := "  "
			if i+1 == m.filterMenuIdx {
				cursor = "> "
			}
			active := ""
			if i == m.jobFilterIdx {
				active = " (active)"
			}
			b.WriteString(fmt.Sprintf("%s%s (%d)%s\n", cursor, lbl, m.jobFilterCount(i), active))
		}
	} else {
		b.WriteString(styleTitle.Render("Companies Filter / Options") + "\n\n")
		notBox := "[ ]"
		if m.compATSNot {
			notBox = "[x]"
		}
		notCursor := "  "
		if m.filterMenuIdx == 0 {
			notCursor = "> "
		}
		b.WriteString(fmt.Sprintf("%s%s NOT (invert ATS filter)\n\n", notCursor, notBox))

		b.WriteString(styleLabel.Render("Status:") + "\n")
		for i, lbl := range companyStatusLabels {
			cursor := "  "
			if i+1 == m.filterMenuIdx {
				cursor = "> "
			}
			active := ""
			if i == m.compStatusIdx {
				active = " (active)"
			}
			b.WriteString(fmt.Sprintf("%s%s (%d)%s\n", cursor, lbl, m.companyStatusCount(i), active))
		}
		b.WriteString("\n" + styleLabel.Render("ATS Type:") + "\n")
		for j, ats := range companyATSOptions {
			idx := 1 + len(companyStatusLabels) + j
			cursor := "  "
			if idx == m.filterMenuIdx {
				cursor = "> "
			}
			active := ""
			if j == m.compATSIdx {
				active = " (active)"
			}
			if ats == "" {
				b.WriteString(fmt.Sprintf("%sAny ATS (%d)%s\n", cursor, m.compCountsTab.All, active))
			} else {
				b.WriteString(fmt.Sprintf("%s%s (%d)%s\n", cursor, ats, m.atsCounts[ats], active))
			}
		}
	}
	b.WriteString("\n" + styleMuted.Render("j/k: move · Enter: select · !: toggle NOT · Esc: close"))
	return styleModal.Render(b.String())
}

func (m Model) renderEditCareerModal() string {
	name := ""
	if len(m.companies) > 0 {
		name = m.companies[m.compIdx].NormalizedName
	}
	var b strings.Builder
	b.WriteString(styleTitle.Render("Set & Lock Career URL — "+name) + "\n\n")
	b.WriteString(m.careerInput.View() + "\n\n")
	b.WriteString(styleMuted.Render("Auto-fingerprints ATS & locks as manual · Enter: save · Esc: cancel"))
	return styleModal.Width(min(78, m.width-6)).Render(b.String())
}

func (m Model) renderHelpModal() string {
	help := styleTitle.Render("sangiyo Keybindings") + "\n\n" +
		styleLabel.Render("Global") + "\n" +
		"  Tab / 1 / 2   Switch between Jobs and Companies\n" +
		"  /             Search (use -word or !word to exclude; Esc clears)\n" +
		"  f / !         Open Filter / Options menu / Toggle NOT inversion\n" +
		"  [ / ]         Quick-cycle filter tabs\n" +
		"  j/k, g/G      Move list cursor (top/bottom)\n" +
		"  J/K, Ctrl+d/u Scroll right-hand detail pane\n" +
		"  ? / q         Help / Quit\n\n" +
		styleLabel.Render("Jobs Tab") + "\n" +
		"  o / Enter     Open job URL in browser\n" +
		"  s / a / x     Save / Mark Applied / Dismiss\n" +
		"  B             Hide company\n" +
		"  r             Sync jobs (MMA API + Tier-1 ATS)\n\n" +
		styleLabel.Render("Companies Tab") + "\n" +
		"  e             Set & lock career URL inline\n" +
		"  o / h         Open career URL / homepage in browser\n" +
		"  B             Toggle hide/unhide company\n" +
		"  R / D         Sync MMA companies / Run Pass 1 discovery\n\n" +
		styleMuted.Render("Press Esc or ? to close")
	return styleModal.Render(help)
}

func (m Model) overlayModal(modal string) string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal)
}

func (m Model) jobFilterCount(idx int) int {
	switch idx {
	case 0:
		return m.jobCountsTab.All
	case 1:
		return m.jobCountsTab.Explicit
	case 2:
		return m.jobCountsTab.Junior
	case 3:
		return m.jobCountsTab.New
	case 4:
		return m.jobCountsTab.Saved
	case 5:
		return m.jobCountsTab.Applied
	case 6:
		return m.jobCountsTab.Dismissed
	default:
		return 0
	}
}

func (m Model) companyStatusCount(idx int) int {
	switch idx {
	case 0:
		return m.compCountsTab.All
	case 1:
		return m.compCountsTab.Matched
	case 2:
		return m.compCountsTab.Unmatched
	case 3:
		return m.compCountsTab.Manual
	case 4:
		return m.compCountsTab.Hidden
	default:
		return 0
	}
}

func nonEmptyOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
