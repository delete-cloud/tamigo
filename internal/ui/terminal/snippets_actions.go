package terminal

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// snippetSymbolChoices are Tamio's 24 SF Symbol choices in their exact order
// (SnippetsViewController.swift:16-21).
var snippetSymbolChoices = []string{
	"terminal", "chevron.left.forwardslash.chevron.right", "arrow.clockwise", "power",
	"trash", "externaldrive", "cpu", "memorychip", "network", "globe", "lock", "key",
	"shippingbox", "hammer", "wrench.and.screwdriver", "doc.text", "folder", "clock",
	"bolt", "flame", "ladybug", "chart.bar", "server.rack", "magnifyingglass",
}

var snippetSFSymbolToLucide = map[string]theme.IconName{
	"terminal": theme.IconSquareTerminal,
	"chevron.left.forwardslash.chevron.right": theme.IconCodeXML,
	"arrow.clockwise":                         theme.IconRotateCW,
	"power":                                   theme.IconPlug,
	"trash":                                   theme.IconTrash,
	"externaldrive":                           theme.IconHardDrive,
	"cpu":                                     theme.IconCPU,
	"memorychip":                              theme.IconMemoryStick,
	"network":                                 theme.IconGlobe,
	"globe":                                   theme.IconGlobe,
	"lock":                                    theme.IconLock,
	"key":                                     theme.IconKeyRound,
	"shippingbox":                             theme.IconPackage,
	"hammer":                                  theme.IconSettings,
	"wrench.and.screwdriver":                  theme.IconSlidersHoriz,
	"doc.text":                                theme.IconFileText,
	"folder":                                  theme.IconFolder,
	"clock":                                   theme.IconClock,
	"bolt":                                    theme.IconZap,
	"flame":                                   theme.IconSparkles,
	"ladybug":                                 theme.IconBot,
	"chart.bar":                               theme.IconSlidersVert,
	"server.rack":                             theme.IconServer,
	"magnifyingglass":                         theme.IconSearch,
}

// snippetSymbolIcon resolves a stored snippet icon name (SF Symbol name in
// domain.Snippet.Icon(), or a Lucide name from older Tamigo snippets) to a
// vendored Lucide icon that is guaranteed to render.
func snippetSymbolIcon(raw string) theme.IconName {
	raw = strings.TrimSpace(raw)
	if icon, ok := snippetSFSymbolToLucide[raw]; ok {
		return icon
	}
	if icon := theme.IconName(raw); theme.HasIcon(icon) {
		return icon
	}
	return theme.IconSquareTerminal
}

type SnippetEditorDraft struct {
	ID             uuid.UUID
	IsNew          bool
	OrigAttachment map[string]string

	Name    *ui.Signal[string]
	Group   *ui.Signal[string]
	Code    *ui.Signal[string]
	Comment *ui.Signal[string]
	Symbol  *ui.Signal[string]
}

func (c *Controller) OpenSnippetEditor(sn *domain.Snippet) {
	d := &SnippetEditorDraft{
		IsNew:   sn == nil,
		Name:    ui.NewSignal(""),
		Group:   ui.NewSignal(""),
		Code:    ui.NewSignal("#!/bin/bash\n"),
		Comment: ui.NewSignal(""),
		Symbol:  ui.NewSignal("terminal"),
	}
	if sn != nil {
		d.ID = sn.ID
		d.OrigAttachment = maps.Clone(sn.Attachment)
		d.Name.Set(sn.Name)
		d.Group.Set(sn.Group)
		d.Code.Set(sn.Code)
		d.Comment.Set(sn.Comment)
		d.Symbol.Set(sn.Icon())
	}
	c.SnippetEditor.Set(d)
}

func (c *Controller) CloseSnippetEditor() {
	c.SnippetEditor.Set(nil)
}

func (c *Controller) SaveSnippetEditor() error {
	d := c.SnippetEditor.Peek()
	if d == nil {
		return nil
	}
	if c.app == nil {
		return errors.New("terminal: app state is nil")
	}
	name := strings.TrimSpace(d.Name.Peek())
	code := d.Code.Peek()
	if strings.TrimSpace(code) == "" {
		msg := trPeek(c.app, i18n.KeyTerminalCommandRequired)
		c.app.ShowToast(msg, theme.ToneDanger)
		return errors.New(msg)
	}
	sn := domain.Snippet{
		ID:         d.ID,
		Name:       name,
		Group:      strings.TrimSpace(d.Group.Peek()),
		Code:       code,
		Comment:    d.Comment.Peek(),
		Attachment: maps.Clone(d.OrigAttachment),
	}
	sn.SetIcon(d.Symbol.Peek())
	if err := c.app.SaveSnippet(sn); err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
		return err
	}
	c.SnippetEditor.Set(nil)
	return nil
}

func (c *Controller) ToggleSnippets() {
	c.SnippetDrawer.Set(!c.SnippetDrawer.Peek())
}

// RequestDeleteSnippet asks via SnippetDeleteConfirm (or deletes immediately
// when Preferences.DisableConfirmation is set), matching Tamio's SnippetActions.delete.
func (c *Controller) RequestDeleteSnippet(sn domain.Snippet) {
	if c.app == nil {
		return
	}
	confirmMsg := trPeek(c.app, i18n.KeyTerminalDeleteThisSnippet)
	if strings.TrimSpace(sn.Name) != "" {
		confirmMsg = c.app.Tf(i18n.KeyTerminalDeleteNamedSnippet, sn.Name)
	}
	perform := func() {
		c.deleteSnippetNow(sn.ID)
	}
	if c.app.Preferences.Peek().DisableConfirmation {
		perform()
		return
	}
	c.SnippetDeleteConfirm.Set(&theme.Confirm{
		Title:     confirmMsg,
		Cancel:    trPeek(c.app, i18n.KeyCommonCancel),
		Action:    trPeek(c.app, i18n.KeyCommonDelete),
		OnConfirm: perform,
	})
}

// RequestDeleteSnippetFromEditor follows Tamio's editor footer Delete…:
// it closes the editor immediately and asks through the page-level confirm dialog.
func (c *Controller) RequestDeleteSnippetFromEditor() {
	d := c.SnippetEditor.Peek()
	if d == nil || d.IsNew {
		return
	}
	sn := domain.Snippet{ID: d.ID, Name: strings.TrimSpace(d.Name.Peek())}
	c.SnippetEditor.Set(nil)
	c.RequestDeleteSnippet(sn)
}

func (c *Controller) deleteSnippetNow(id uuid.UUID) {
	if c.app == nil {
		return
	}
	if d := c.SnippetEditor.Peek(); d != nil && d.ID == id {
		c.SnippetEditor.Set(nil)
	}
	if err := c.app.DeleteSnippet(id); err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
	}
}

type batchTargetItem struct {
	Machine  domain.Machine
	Selected *ui.Signal[bool]
}

type batchRunState struct {
	cancel    context.CancelFunc
	stopTimer func()
	rows      []*ui.Signal[state.SnippetProgress]
	running   *ui.Signal[bool]
	stopping  *ui.Signal[bool]
}

type BatchRunDraft struct {
	SnippetID uuid.UUID
	Code      string
	Title     string

	Query        *ui.Signal[string]
	Targets      []*batchTargetItem
	Err          *ui.Signal[string]
	ConfirmClose *ui.Signal[bool]
	Run          *ui.Signal[*batchRunState]
}

func (c *Controller) OpenBatchRun(sn *domain.Snippet) {
	if c.app == nil || sn == nil {
		return
	}
	title := sn.Name
	if strings.TrimSpace(title) == "" {
		title = trPeek(c.app, i18n.KeyTerminalUntitled)
	}
	d := &BatchRunDraft{
		SnippetID:    sn.ID,
		Code:         sn.Code,
		Title:        title,
		Query:        ui.NewSignal(""),
		Err:          ui.NewSignal(""),
		ConfirmClose: ui.NewSignal(false),
		Run:          ui.NewSignal[*batchRunState](nil),
	}
	for _, m := range c.app.Machines.Peek() {
		d.Targets = append(d.Targets, &batchTargetItem{Machine: m, Selected: ui.NewSignal(false)})
	}
	c.BatchRun.Set(d)
}

func (c *Controller) CloseBatchRun() {
	d := c.BatchRun.Peek()
	if d == nil {
		return
	}
	c.resetBatchRun(d)
	c.BatchRun.Set(nil)
}

func (c *Controller) resetBatchRun(d *BatchRunDraft) {
	if run := d.Run.Peek(); run != nil {
		if run.stopTimer != nil {
			run.stopTimer()
			run.stopTimer = nil
		}
		run.cancel()
		d.Run.Set(nil)
	}
	d.ConfirmClose.Set(false)
}

func matchesBatchTarget(m domain.Machine, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	return q == "" || strings.Contains(strings.ToLower(m.Name), q) ||
		strings.Contains(strings.ToLower(m.RemoteAddress), q)
}

func (c *Controller) executeBatchRun(d *BatchRunDraft) {
	if c.app == nil || d == nil || c.BatchRun.Peek() != d {
		return
	}
	if d.Run.Peek() != nil {
		return
	}
	var selected []domain.Machine
	for _, t := range d.Targets {
		if t.Selected.Peek() {
			if !matchesBatchTarget(t.Machine, d.Query.Peek()) {
				return
			}
			selected = append(selected, t.Machine)
		}
	}
	if len(selected) == 0 {
		d.Err.Set(trPeek(c.app, i18n.KeyTerminalSelectAtLeastOne))
		return
	}
	var code string
	found := false
	for _, sn := range c.app.Snippets.Peek() {
		if sn.ID == d.SnippetID && sn.ID != uuid.Nil {
			code, found = sn.Code, true
			break
		}
	}
	if !found {
		d.Err.Set(trPeek(c.app, i18n.KeyTerminalBatchChanged))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	jobs, err := c.app.StartSnippetBatch(ctx, d.SnippetID, code, selected)
	if err != nil {
		cancel()
		d.Err.Set(trPeek(c.app, i18n.KeyTerminalBatchChanged))
		return
	}
	d.Err.Set("")
	c.trackBatchJobs(d, jobs, cancel)
}

func (c *Controller) trackBatchJobs(d *BatchRunDraft, jobs []*state.SnippetJob, cancel context.CancelFunc) {
	run := &batchRunState{cancel: cancel, running: ui.NewSignal(true), stopping: ui.NewSignal(false)}
	for _, job := range jobs {
		run.rows = append(run.rows, ui.NewSignal(job.Snapshot()))
	}
	d.Run.Set(run)

	window := ui.Current()
	var refresh func()
	refresh = func() {
		if d.Run.Peek() != run || c.BatchRun.Peek() != d {
			return
		}
		done := true
		for i, job := range jobs {
			if run.rows[i].Peek().Done {
				continue
			}
			p := job.Snapshot()
			run.rows[i].Set(p)
			done = done && p.Done
		}
		if done {
			run.running.Set(false)
			d.ConfirmClose.Set(false)
			run.stopTimer = nil
			cancel()
			return
		}
		run.stopTimer = window.After(150*time.Millisecond, refresh)
	}
	refresh()
}

func (c *Controller) activeSearcher() TerminalSearcher {
	tab := c.ActiveTab()
	if tab == nil {
		return nil
	}
	tab.mu.Lock()
	rend := tab.renderer
	tab.mu.Unlock()
	if rend == nil {
		rend = tab.Renderer.Peek()
	}
	s, _ := rend.(TerminalSearcher)
	return s
}

func (c *Controller) ToggleFindBar() {
	if c.FindBarOpen.Peek() {
		c.CloseFindBar()
		return
	}
	c.OpenFindBar()
}

func (c *Controller) OpenFindBar() {
	c.FindBarOpen.Set(true)
	if s := c.activeSearcher(); s != nil {
		if q := c.FindQuery.Peek(); q != "" {
			s.Search(q)
		}
		c.FindStatus.Set(s.SearchStatus())
	}
}

func (c *Controller) CloseFindBar() {
	c.FindBarOpen.Set(false)
	if s := c.activeSearcher(); s != nil {
		s.EndSearch()
	}
	c.FindStatus.Set(TerminalSearchStatus{})
}

func (c *Controller) SetFindQuery(q string) {
	c.FindQuery.Set(q)
	if s := c.activeSearcher(); s != nil {
		s.Search(q)
		c.FindStatus.Set(s.SearchStatus())
	}
}

func (c *Controller) FindNext() {
	if s := c.activeSearcher(); s != nil {
		s.SearchNext()
		c.FindStatus.Set(s.SearchStatus())
	}
}

func (c *Controller) FindPrevious() {
	if s := c.activeSearcher(); s != nil {
		s.SearchPrevious()
		c.FindStatus.Set(s.SearchStatus())
	}
}

// DisconnectTab closes the active transport while keeping the tab open so the
// user can reconnect later (Tamio's context-menu Disconnect).
func (c *Controller) DisconnectTab(tabID string) {
	tab := c.FindTab(tabID)
	if tab == nil {
		return
	}
	tab.mu.Lock()
	if tab.closed {
		tab.mu.Unlock()
		return
	}
	tab.dialSeq++
	tab.PendingSnippet = ""
	tab.mu.Unlock()
	tab.closeActiveResources(0)
	tab.HostKeyPrompt.Set(nil)
	tab.Renderer.Set(nil)
	tab.Status.Set(StatusDisconnected)
	tab.StatusMessage.Set(trPeek(c.app, i18n.KeyTerminalConnClosed))
}
