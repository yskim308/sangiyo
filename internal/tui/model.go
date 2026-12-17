package tui

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"sangiyo/internal/company"
	"sangiyo/internal/config"
	"sangiyo/internal/db"
	"sangiyo/internal/discover"
	"sangiyo/internal/ingest"
	"sangiyo/internal/jobs"
	"sangiyo/internal/mma"
	"sangiyo/internal/search"
)

type activeTab int

const (
	tabJobs activeTab = iota
	tabCompanies
)

type inputMode int

const (
	modeNormal inputMode = iota
	modeSearch
	modeEditCareer
	modeFilterMenu
	modeHelp
)

var jobFilterLabels = []string{
	"All",
	"Explicit",
	"Junior",
	"New",
	"Saved",
	"Applied",
	"Dismissed",
}

var companyStatusLabels = []string{
	"All",
	"Matched",
	"Unmatched",
	"Manual",
	"Hidden",
}

var companyATSOptions = []string{
	"", // Any
	"greeting",
	"ninehire",
	"greenhouse",
	"lever",
	"ashby",
	"notion",
	"custom",
}

// Messages returned by async Bubble Tea commands.
type jobsLoadedMsg struct {
	jobs   []db.Job
	counts db.JobCounts
	err    error
}

type companiesLoadedMsg struct {
	companies  []db.Company
	jobCounts  map[int64]int
	compCounts db.CompanyCounts
	atsCounts  map[string]int
	err        error
}

type compJobsLoadedMsg struct {
	companyID int64
	jobs      []db.Job
}

type jobDescLoadedMsg struct {
	jobID int64
	desc  string
	err   error
}

type syncDoneMsg struct {
	kind    string
	summary string
	err     error
}

type careerSavedMsg struct {
	companyName string
	url         string
	ats         string
	err         error
}

// Model is the root Bubble Tea state for sangiyo.
type Model struct {
	cfg   config.Config
	store *db.Store

	width  int
	height int

	tab  activeTab
	mode inputMode

	// Jobs state
	allJobs      []db.Job
	jobs         []db.Job
	jobIdx       int
	jobScroll    int
	jobFilterIdx int
	jobFilterNot bool
	jobSearch    string
	jobViewport  viewport.Model
	loadingDesc  int64

	// Companies state
	allCompanies     []db.Company
	companies        []db.Company
	jobCounts        map[int64]int
	compIdx          int
	compScroll       int
	compStatusIdx    int
	compATSIdx       int
	compATSNot       bool
	compSearch       string
	compViewport     viewport.Model
	selectedCompID   int64
	selectedCompJobs []db.Job

	// Saved search before entering modeSearch (restored on Esc)
	prevSearch string

	// Filter menu cursor
	filterMenuIdx int

	// Inputs
	searchInput textinput.Model
	careerInput textinput.Model

	// Status & background sync
	syncing    bool
	statusMsg  string
	statusErr  bool
	jobCountsTab  db.JobCounts
	compCountsTab db.CompanyCounts
	atsCounts     map[string]int
	totalJobs  int
	totalComps int
}

// Run launches the interactive Bubble Tea v2 TUI.
func Run(cfg config.Config, store *db.Store) error {
	m := NewModel(cfg, store)
	p := tea.NewProgram(m)
	_, err := p.Run()
	return err
}

// NewModel initializes the TUI model.
func NewModel(cfg config.Config, store *db.Store) Model {
	si := textinput.New()
	si.Placeholder = "Search... (use -word or !word to exclude · Enter to apply)"
	si.CharLimit = 100
	si.SetVirtualCursor(false) // use real hardware cursor so CJK/Korean IME preedit renders inline

	ci := textinput.New()
	ci.Placeholder = "https://company.greetinghr.com/... (Enter to save & lock)"
	ci.CharLimit = 300
	ci.SetVirtualCursor(false)

	return Model{
		cfg:          cfg,
		store:        store,
		tab:          tabJobs,
		mode:         modeNormal,
		jobCounts:    make(map[int64]int),
		jobViewport:  viewport.New(viewport.WithWidth(60), viewport.WithHeight(20)),
		compViewport: viewport.New(viewport.WithWidth(60), viewport.WithHeight(20)),
		searchInput:  si,
		careerInput:  ci,
		statusMsg:    "Ready. Press ? for keybindings.",
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadJobsCmd(), m.loadCompaniesCmd())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeViewports()
		m.refreshDetailViewport()
		return m, nil

	case jobsLoadedMsg:
		if msg.err != nil {
			m.setErr(msg.err)
			return m, nil
		}
		m.allJobs = msg.jobs
		m.jobCountsTab = msg.counts
		m.totalJobs = msg.counts.All
		m.applyJobSearch()
		return m, m.maybeFetchSelectedJobDesc()

	case companiesLoadedMsg:
		if msg.err != nil {
			m.setErr(msg.err)
			return m, nil
		}
		m.allCompanies = msg.companies
		if msg.jobCounts != nil {
			m.jobCounts = msg.jobCounts
		}
		m.compCountsTab = msg.compCounts
		if msg.atsCounts != nil {
			m.atsCounts = msg.atsCounts
		}
		m.totalComps = msg.compCounts.All
		m.applyCompanySearch()
		return m, m.loadSelectedCompanyJobsCmd()

	case compJobsLoadedMsg:
		if len(m.companies) > 0 && m.companies[m.compIdx].ID == msg.companyID {
			m.selectedCompID = msg.companyID
			m.selectedCompJobs = msg.jobs
			m.refreshDetailViewport()
		}
		return m, nil

	case jobDescLoadedMsg:
		if m.loadingDesc == msg.jobID {
			m.loadingDesc = 0
		}
		if msg.err == nil && msg.desc != "" {
			for i := range m.allJobs {
				if m.allJobs[i].ID == msg.jobID {
					m.allJobs[i].Description = msg.desc
					break
				}
			}
			for i := range m.jobs {
				if m.jobs[i].ID == msg.jobID {
					m.jobs[i].Description = msg.desc
					break
				}
			}
			m.refreshDetailViewport()
		}
		return m, nil

	case syncDoneMsg:
		m.syncing = false
		if msg.err != nil {
			m.setErr(fmt.Errorf("%s failed: %w", msg.kind, msg.err))
		} else {
			m.setStatus(msg.summary)
		}
		return m, tea.Batch(m.loadJobsCmd(), m.loadCompaniesCmd())

	case careerSavedMsg:
		if msg.err != nil {
			m.setErr(msg.err)
			return m, nil
		}
		m.setStatus(fmt.Sprintf("Locked %s -> %s [%s]", msg.companyName, msg.url, msg.ats))
		return m, m.loadCompaniesCmd()

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// Always allow Ctrl+C to quit.
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}

	switch m.mode {
	case modeSearch:
		return m.handleSearchKey(msg)
	case modeEditCareer:
		return m.handleEditCareerKey(msg)
	case modeFilterMenu:
		return m.handleFilterMenuKey(msg)
	case modeHelp:
		if msg.String() == "?" || msg.String() == "esc" || msg.String() == "q" || msg.String() == "enter" {
			m.mode = modeNormal
		}
		return m, nil
	}

	// Normal mode global keys
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = modeHelp
		return m, nil
	case "tab":
		if m.tab == tabJobs {
			m.tab = tabCompanies
		} else {
			m.tab = tabJobs
		}
		m.refreshDetailViewport()
		if m.tab == tabCompanies {
			return m, m.loadSelectedCompanyJobsCmd()
		}
		return m, m.maybeFetchSelectedJobDesc()
	case "1":
		m.tab = tabJobs
		m.refreshDetailViewport()
		return m, m.maybeFetchSelectedJobDesc()
	case "2":
		m.tab = tabCompanies
		m.refreshDetailViewport()
		return m, m.loadSelectedCompanyJobsCmd()
	case "/":
		m.mode = modeSearch
		if m.tab == tabJobs {
			m.prevSearch = m.jobSearch
			m.searchInput.SetValue(m.jobSearch)
		} else {
			m.prevSearch = m.compSearch
			m.searchInput.SetValue(m.compSearch)
		}
		m.searchInput.CursorEnd()
		m.searchInput.Focus()
		return m, textinput.Blink
	case "f":
		m.mode = modeFilterMenu
		m.filterMenuIdx = 0
		return m, nil
	case "!":
		if m.tab == tabJobs && m.jobFilterIdx > 0 {
			m.jobFilterNot = !m.jobFilterNot
			m.jobIdx = 0
			m.jobScroll = 0
			return m, m.loadJobsCmd()
		}
		if m.tab == tabCompanies && m.compATSIdx > 0 {
			m.compATSNot = !m.compATSNot
			m.compIdx = 0
			m.compScroll = 0
			return m, m.loadCompaniesCmd()
		}
		return m, nil
	case "esc":
		// Clear active search if any.
		if m.tab == tabJobs && m.jobSearch != "" {
			m.jobSearch = ""
			m.applyJobSearch()
			m.setStatus("Cleared job search.")
			return m, m.maybeFetchSelectedJobDesc()
		}
		if m.tab == tabCompanies && m.compSearch != "" {
			m.compSearch = ""
			m.applyCompanySearch()
			m.setStatus("Cleared company search.")
			return m, m.loadSelectedCompanyJobsCmd()
		}
		return m, nil
	}

	if m.tab == tabJobs {
		return m.handleJobsKey(msg)
	}
	return m.handleCompaniesKey(msg)
}

func (m Model) handleJobsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "j", "down":
		if m.jobIdx < len(m.jobs)-1 {
			m.jobIdx++
			m.ensureJobVisible()
			m.jobViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.maybeFetchSelectedJobDesc()
		}
	case "k", "up":
		if m.jobIdx > 0 {
			m.jobIdx--
			m.ensureJobVisible()
			m.jobViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.maybeFetchSelectedJobDesc()
		}
	case "g":
		if len(m.jobs) > 0 {
			m.jobIdx = 0
			m.ensureJobVisible()
			m.jobViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.maybeFetchSelectedJobDesc()
		}
	case "G":
		if len(m.jobs) > 0 {
			m.jobIdx = len(m.jobs) - 1
			m.ensureJobVisible()
			m.jobViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.maybeFetchSelectedJobDesc()
		}
	case "J", "ctrl+d", "pgdown":
		m.jobViewport.HalfPageDown()
	case "K", "ctrl+u", "pgup":
		m.jobViewport.HalfPageUp()
	case "]":
		m.jobFilterIdx = (m.jobFilterIdx + 1) % len(jobFilterLabels)
		m.jobIdx = 0
		m.jobScroll = 0
		return m, m.loadJobsCmd()
	case "[":
		m.jobFilterIdx = (m.jobFilterIdx - 1 + len(jobFilterLabels)) % len(jobFilterLabels)
		m.jobIdx = 0
		m.jobScroll = 0
		return m, m.loadJobsCmd()
	case "o", "enter":
		if len(m.jobs) > 0 {
			u := m.jobs[m.jobIdx].URL
			if err := openBrowser(u); err != nil {
				m.setErr(err)
			} else {
				m.setStatus("Opened: " + u)
			}
		}
	case "s":
		if len(m.jobs) > 0 {
			j := m.jobs[m.jobIdx]
			next := "saved"
			if j.Status == "saved" {
				next = "new"
			}
			_ = m.store.UpdateJobStatus(context.Background(), j.ID, next)
			m.setStatus(fmt.Sprintf("Marked %q as %s", j.Title, next))
			return m, m.loadJobsCmd()
		}
	case "a":
		if len(m.jobs) > 0 {
			j := m.jobs[m.jobIdx]
			next := "applied"
			if j.Status == "applied" {
				next = "saved"
			}
			_ = m.store.UpdateJobStatus(context.Background(), j.ID, next)
			m.setStatus(fmt.Sprintf("Marked %q as %s", j.Title, next))
			return m, m.loadJobsCmd()
		}
	case "x":
		if len(m.jobs) > 0 {
			j := m.jobs[m.jobIdx]
			next := "dismissed"
			if j.Status == "dismissed" {
				next = "new"
			}
			_ = m.store.UpdateJobStatus(context.Background(), j.ID, next)
			m.setStatus(fmt.Sprintf("Marked %q as %s", j.Title, next))
			return m, m.loadJobsCmd()
		}
	case "B":
		if len(m.jobs) > 0 && m.jobs[m.jobIdx].CompanyID > 0 {
			j := m.jobs[m.jobIdx]
			_ = m.store.SetCompanyHidden(context.Background(), j.CompanyID, true)
			m.setStatus(fmt.Sprintf("Hidden company: %s", j.CompanyName))
			return m, tea.Batch(m.loadJobsCmd(), m.loadCompaniesCmd())
		}
	case "r":
		if !m.syncing {
			m.syncing = true
			m.setStatus("Syncing jobs from MMA API + Tier-1 ATS boards...")
			return m, m.syncJobsCmd()
		}
	}
	return m, nil
}

func (m Model) handleCompaniesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "j", "down":
		if m.compIdx < len(m.companies)-1 {
			m.compIdx++
			m.ensureCompVisible()
			m.compViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.loadSelectedCompanyJobsCmd()
		}
	case "k", "up":
		if m.compIdx > 0 {
			m.compIdx--
			m.ensureCompVisible()
			m.compViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.loadSelectedCompanyJobsCmd()
		}
	case "g":
		if len(m.companies) > 0 {
			m.compIdx = 0
			m.ensureCompVisible()
			m.compViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.loadSelectedCompanyJobsCmd()
		}
	case "G":
		if len(m.companies) > 0 {
			m.compIdx = len(m.companies) - 1
			m.ensureCompVisible()
			m.compViewport.GotoTop()
			m.refreshDetailViewport()
			return m, m.loadSelectedCompanyJobsCmd()
		}
	case "J", "ctrl+d", "pgdown":
		m.compViewport.HalfPageDown()
	case "K", "ctrl+u", "pgup":
		m.compViewport.HalfPageUp()
	case "]":
		m.compStatusIdx = (m.compStatusIdx + 1) % len(companyStatusLabels)
		m.compIdx = 0
		m.compScroll = 0
		return m, m.loadCompaniesCmd()
	case "[":
		m.compStatusIdx = (m.compStatusIdx - 1 + len(companyStatusLabels)) % len(companyStatusLabels)
		m.compIdx = 0
		m.compScroll = 0
		return m, m.loadCompaniesCmd()
	case "o", "enter":
		if len(m.companies) > 0 {
			c := m.companies[m.compIdx]
			u := c.CareerURL
			if u == "" {
				u = c.HomepageURL
			}
			if u == "" {
				m.setStatus("No career or homepage URL for " + c.NormalizedName)
			} else if err := openBrowser(u); err != nil {
				m.setErr(err)
			} else {
				m.setStatus("Opened: " + u)
			}
		}
	case "h":
		if len(m.companies) > 0 {
			c := m.companies[m.compIdx]
			if c.HomepageURL == "" {
				m.setStatus("No homepage URL for " + c.NormalizedName)
			} else if err := openBrowser(c.HomepageURL); err != nil {
				m.setErr(err)
			} else {
				m.setStatus("Opened homepage: " + c.HomepageURL)
			}
		}
	case "e":
		if len(m.companies) > 0 {
			c := m.companies[m.compIdx]
			m.mode = modeEditCareer
			m.careerInput.SetValue(c.CareerURL)
			m.careerInput.CursorEnd()
			m.careerInput.Focus()
			return m, textinput.Blink
		}
	case "B":
		if len(m.companies) > 0 {
			c := m.companies[m.compIdx]
			next := !c.Hidden
			_ = m.store.SetCompanyHidden(context.Background(), c.ID, next)
			if next {
				m.setStatus("Hidden company: " + c.NormalizedName)
			} else {
				m.setStatus("Unhidden company: " + c.NormalizedName)
			}
			return m, tea.Batch(m.loadCompaniesCmd(), m.loadJobsCmd())
		}
	case "R":
		if !m.syncing {
			m.syncing = true
			m.setStatus("Syncing MMA companies (산업기능요원 / 정보처리)...")
			return m, m.syncCompaniesCmd()
		}
	case "D":
		if !m.syncing {
			m.syncing = true
			m.setStatus("Running Pass 1 homepage discovery...")
			return m, m.discoverCmd()
		}
	}
	return m, nil
}

func (m Model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeNormal
		m.searchInput.Blur()
		if m.tab == tabJobs {
			m.jobSearch = m.prevSearch
			m.applyJobSearch()
			return m, m.maybeFetchSelectedJobDesc()
		}
		m.compSearch = m.prevSearch
		m.applyCompanySearch()
		return m, m.loadSelectedCompanyJobsCmd()
	case "enter":
		val := strings.TrimSpace(m.searchInput.Value())
		m.mode = modeNormal
		m.searchInput.Blur()
		if m.tab == tabJobs {
			m.jobSearch = val
			m.applyJobSearch()
			return m, m.maybeFetchSelectedJobDesc()
		}
		m.compSearch = val
		m.applyCompanySearch()
		return m, m.loadSelectedCompanyJobsCmd()
	}

	var cmd tea.Cmd
	m.searchInput, cmd = m.searchInput.Update(msg)
	val := strings.TrimSpace(m.searchInput.Value())
	if m.tab == tabJobs {
		m.jobSearch = val
		m.jobIdx = 0
		m.jobScroll = 0
		m.applyJobSearch()
	} else {
		m.compSearch = val
		m.compIdx = 0
		m.compScroll = 0
		m.applyCompanySearch()
	}
	return m, cmd
}

func (m Model) handleEditCareerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeNormal
		m.careerInput.Blur()
		return m, nil
	case "enter":
		val := strings.TrimSpace(m.careerInput.Value())
		m.mode = modeNormal
		m.careerInput.Blur()
		if len(m.companies) == 0 || val == "" {
			return m, nil
		}
		target := m.companies[m.compIdx]
		m.setStatus("Fingerprinting & saving career URL for " + target.NormalizedName + "...")
		return m, m.saveManualCareerCmd(target, val)
	}
	var cmd tea.Cmd
	m.careerInput, cmd = m.careerInput.Update(msg)
	return m, cmd
}

func (m Model) handleFilterMenuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// Index 0 is the "NOT (invert filter)" toggle in both tabs.
	maxItems := 1 + len(jobFilterLabels)
	if m.tab == tabCompanies {
		maxItems = 1 + len(companyStatusLabels) + len(companyATSOptions)
	}

	switch msg.String() {
	case "esc", "f", "q":
		m.mode = modeNormal
		return m, nil
	case "!":
		if m.tab == tabJobs {
			m.jobFilterNot = !m.jobFilterNot
			m.jobIdx = 0
			m.jobScroll = 0
			return m, m.loadJobsCmd()
		}
		m.compATSNot = !m.compATSNot
		m.compIdx = 0
		m.compScroll = 0
		return m, m.loadCompaniesCmd()
	case "j", "down":
		if m.filterMenuIdx < maxItems-1 {
			m.filterMenuIdx++
		}
	case "k", "up":
		if m.filterMenuIdx > 0 {
			m.filterMenuIdx--
		}
	case "enter", " ":
		if m.filterMenuIdx == 0 {
			if m.tab == tabJobs {
				m.jobFilterNot = !m.jobFilterNot
				m.jobIdx = 0
				m.jobScroll = 0
				return m, m.loadJobsCmd()
			}
			m.compATSNot = !m.compATSNot
			m.compIdx = 0
			m.compScroll = 0
			return m, m.loadCompaniesCmd()
		}

		m.mode = modeNormal
		idx := m.filterMenuIdx - 1
		if m.tab == tabJobs {
			m.jobFilterIdx = idx
			if idx == 0 {
				m.jobFilterNot = false
			}
			m.jobIdx = 0
			m.jobScroll = 0
			return m, m.loadJobsCmd()
		}
		if idx < len(companyStatusLabels) {
			m.compStatusIdx = idx
		} else {
			m.compATSIdx = idx - len(companyStatusLabels)
			if m.compATSIdx == 0 {
				m.compATSNot = false
			}
		}
		m.compIdx = 0
		m.compScroll = 0
		return m, m.loadCompaniesCmd()
	}
	return m, nil
}

// --- Async Commands ---

func (m Model) loadJobsCmd() tea.Cmd {
	opts := db.ListJobsOptions{Negate: m.jobFilterNot}
	switch m.jobFilterIdx {
	case 1:
		opts.BTSignal = "EXPLICIT"
	case 2:
		opts.JuniorOnly = true
	case 3:
		opts.Status = "new"
	case 4:
		opts.Status = "saved"
	case 5:
		opts.Status = "applied"
	case 6:
		opts.Status = "dismissed"
		opts.IncludeDismissed = true
	}
	store := m.store
	return func() tea.Msg {
		list, err := store.ListJobs(context.Background(), opts)
		if err != nil {
			return jobsLoadedMsg{err: err}
		}
		counts, _ := store.JobFilterCounts(context.Background())
		return jobsLoadedMsg{jobs: list, counts: counts}
	}
}

func (m Model) loadCompaniesCmd() tea.Cmd {
	opts := db.ListCompaniesOptions{
		ATSType:   companyATSOptions[m.compATSIdx],
		NegateATS: m.compATSNot,
	}
	switch m.compStatusIdx {
	case 1:
		opts.MatchedOnly = true
	case 2:
		opts.UnmatchedOnly = true
	case 3:
		opts.ManualOnly = true
	case 4:
		opts.HiddenOnly = true
	}
	store := m.store
	return func() tea.Msg {
		list, err := store.ListCompanies(context.Background(), opts)
		if err != nil {
			return companiesLoadedMsg{err: err}
		}
		counts, _ := store.JobCountsByCompany(context.Background())
		compCounts, _ := store.CompanyFilterCounts(context.Background())
		atsCounts, _ := store.ATSSummary(context.Background())
		return companiesLoadedMsg{
			companies:  list,
			jobCounts:  counts,
			compCounts: compCounts,
			atsCounts:  atsCounts,
		}
	}
}

func (m *Model) applyJobSearch() {
	m.jobs = search.FilterJobs(m.allJobs, m.jobSearch)
	if m.jobIdx >= len(m.jobs) {
		m.jobIdx = max(0, len(m.jobs)-1)
	}
	m.ensureJobVisible()
	m.jobViewport.GotoTop()
	m.refreshDetailViewport()
}

func (m *Model) applyCompanySearch() {
	m.companies = search.FilterCompanies(m.allCompanies, m.compSearch)
	if m.compIdx >= len(m.companies) {
		m.compIdx = max(0, len(m.companies)-1)
	}
	m.ensureCompVisible()
	m.compViewport.GotoTop()
	m.refreshDetailViewport()
}

func (m Model) loadSelectedCompanyJobsCmd() tea.Cmd {
	if len(m.companies) == 0 {
		return nil
	}
	cid := m.companies[m.compIdx].ID
	store := m.store
	return func() tea.Msg {
		list, _ := store.ListJobsByCompany(context.Background(), cid)
		return compJobsLoadedMsg{companyID: cid, jobs: list}
	}
}

func (m *Model) maybeFetchSelectedJobDesc() tea.Cmd {
	if m.tab != tabJobs || len(m.jobs) == 0 {
		return nil
	}
	j := m.jobs[m.jobIdx]
	if strings.TrimSpace(j.Description) != "" || j.URL == "" || m.loadingDesc == j.ID {
		return nil
	}
	m.loadingDesc = j.ID
	store := m.store
	return func() tea.Msg {
		desc, err := jobs.FetchDescription(context.Background(), j.URL)
		if err == nil && strings.TrimSpace(desc) != "" {
			_ = store.UpdateJobDescription(context.Background(), j.ID, desc)
		}
		return jobDescLoadedMsg{jobID: j.ID, desc: desc, err: err}
	}
}

func (m Model) saveManualCareerCmd(c db.Company, rawURL string) tea.Cmd {
	store := m.store
	return func() tea.Msg {
		clean := company.NormalizeHomepage(rawURL)
		ats := discover.NewDiscoverer().FingerprintCareerURL(context.Background(), clean)
		err := store.UpdateCompanyCareer(context.Background(), c.ID, clean, ats, "manual")
		return careerSavedMsg{companyName: c.NormalizedName, url: clean, ats: ats, err: err}
	}
}

func (m Model) syncJobsCmd() tea.Cmd {
	cfg := m.cfg
	store := m.store
	return func() tea.Msg {
		var mmaClient *jobs.MMAClient
		includeMMA := cfg.JobsAPIKey != "" && cfg.JobsURL != ""
		if includeMMA {
			mmaClient = jobs.NewMMAClient(cfg.JobsURL, cfg.JobsAPIKey)
		}
		reg := jobs.NewDefaultRegistry()
		res, err := ingest.SyncJobs(context.Background(), store, mmaClient, reg, ingest.SyncJobsOptions{
			IncludeMMA:   includeMMA,
			ServiceType:  "산업기능요원",
			IndustryCode: "11111",
			Workers:      10,
		}, nil)
		summary := fmt.Sprintf("Synced %d boards: %d jobs (%d new, %d updated)", res.CompaniesScanned, res.JobsFetched, res.NewJobs, res.UpdatedJobs)
		return syncDoneMsg{kind: "Job sync", summary: summary, err: err}
	}
}

func (m Model) syncCompaniesCmd() tea.Cmd {
	cfg := m.cfg
	store := m.store
	return func() tea.Msg {
		if err := cfg.ValidateCompanies(); err != nil {
			return syncDoneMsg{kind: "Company sync", err: err}
		}
		client := mma.NewClient(cfg.CompaniesURL, cfg.CompaniesAPIKey)
		res, err := ingest.SyncCompanies(context.Background(), client, store, ingest.SyncOptions{
			Filter:   mma.DefaultCompanyFilter(),
			PageSize: 500,
		}, nil)
		summary := fmt.Sprintf("Synced MMA companies: %d matched & upserted", res.TotalSaved)
		return syncDoneMsg{kind: "Company sync", summary: summary, err: err}
	}
}

func (m Model) discoverCmd() tea.Cmd {
	store := m.store
	return func() tea.Msg {
		res, err := discover.NewDiscoverer().Run(context.Background(), store, discover.Options{
			Workers: 20,
		}, nil)
		summary := fmt.Sprintf("Discovery: probed %d -> %d found, %d missed", res.Total, res.Found, res.Missed)
		return syncDoneMsg{kind: "Discovery", summary: summary, err: err}
	}
}

// --- Helpers ---

func (m *Model) listHeight() int {
	// header(1) + filterbar(1) + footer(1) = 3; body panes include their own top/bottom borders.
	h := m.height - 3
	if h < 5 {
		return 5
	}
	return h
}

func (m *Model) leftPaneWidth() int {
	w := int(float64(m.width) * 0.46)
	if w < 30 {
		w = 30
	}
	return w
}

func (m *Model) rightPaneWidth() int {
	w := m.width - m.leftPaneWidth()
	if w < 30 {
		w = 30
	}
	return w
}

func (m *Model) resizeViewports() {
	rw := max(20, m.rightPaneWidth()-4)
	rh := max(3, m.listHeight()-2)
	m.jobViewport.SetWidth(rw)
	m.jobViewport.SetHeight(rh)
	m.compViewport.SetWidth(rw)
	m.compViewport.SetHeight(rh)
}

func (m *Model) ensureJobVisible() {
	visible := max(1, m.listHeight()-3)
	if m.jobIdx < m.jobScroll {
		m.jobScroll = m.jobIdx
	} else if m.jobIdx >= m.jobScroll+visible {
		m.jobScroll = m.jobIdx - visible + 1
	}
}

func (m *Model) ensureCompVisible() {
	visible := max(1, m.listHeight()-3)
	if m.compIdx < m.compScroll {
		m.compScroll = m.compIdx
	} else if m.compIdx >= m.compScroll+visible {
		m.compScroll = m.compIdx - visible + 1
	}
}

func (m *Model) setStatus(msg string) {
	m.statusMsg = msg
	m.statusErr = false
}

func (m *Model) setErr(err error) {
	m.statusMsg = err.Error()
	m.statusErr = true
}

func openBrowser(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "linux":
		cmd = exec.Command("xdg-open", rawURL)
	default:
		return fmt.Errorf("unsupported OS for opening browser: %s", runtime.GOOS)
	}
	return cmd.Start()
}
