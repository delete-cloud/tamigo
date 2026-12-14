package servers

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (c *controller) openImport() {
	c.editorOpen.Set(false)
	c.importErr.Set("")
	c.importCandidates.Set([]importCandidate{})
	c.importOpen.Set(true)
}

func (c *controller) importPanel() {
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text("Import ~/.ssh/config").Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.importOpen.Set(false) })
		})

		ui.Text("Paste OpenSSH config entries or load your local ~/.ssh/config file to preview hosts before importing.").Style(theme.MutedStyle)

		ui.Show(func() bool { return c.importErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.importErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		ui.TextArea(c.importText).
			Placeholder("Host prod-web\n  HostName 203.0.113.10\n  User ubuntu\n  Port 22").
			Lines(4, 10).
			Label("SSH Config").
			Style(s.Width(s.Fill))

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			if canLoadLocalSSHConfig() {
				theme.Button("Load ~/.ssh/config", theme.ButtonSecondary, c.loadLocalSSHConfig)
			}
			theme.Button("Preview Hosts", theme.ButtonSecondary, c.parseImportPreview)
		})

		ui.Show(func() bool { return len(c.importCandidates.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("Parsed %d host(s) — select which to import:", len(c.importCandidates.Get()))
				}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))

				ui.For(c.importCandidates, func(ic importCandidate) uuid.UUID { return ic.Machine.ID }, func(ic importCandidate) {
					cand := ic
					label := fmt.Sprintf("%s (%s)", cand.Machine.Name, formatEndpoint(cand.Machine, nil))
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.SpaceSM)).Children(func() {
						ui.Checkbox(cand.Selected, label)
						if pc := cand.Machine.ProxyCommand(); pc != "" {
							theme.Badge("ProxyCommand", theme.ToneAccent)
						}
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM), s.MarginTop(theme.SpaceSM)).Children(func() {
					theme.Button("Import Selected", theme.ButtonPrimary, c.commitImport)
				})
			})
		})
	})
}

func (c *controller) loadLocalSSHConfig() {
	raw, err := readLocalSSHConfig()
	if err != nil {
		c.importErr.Set(err.Error())
		return
	}
	c.importText.Set(raw)
	c.parseImportPreview()
}

func (c *controller) parseImportPreview() {
	raw := strings.TrimSpace(c.importText.Peek())
	if raw == "" {
		c.importErr.Set("SSH config text is empty")
		c.importCandidates.Set([]importCandidate{})
		return
	}
	parsed, err := tssh.ParseSSHConfig(strings.NewReader(raw))
	if err != nil {
		c.importErr.Set("Parse failed: " + err.Error())
		c.importCandidates.Set([]importCandidate{})
		return
	}
	if len(parsed) == 0 {
		c.importErr.Set("No concrete Host entries found in SSH config")
		c.importCandidates.Set([]importCandidate{})
		return
	}
	cands := make([]importCandidate, len(parsed))
	for i, m := range parsed {
		cands[i] = importCandidate{
			Machine:  m,
			Selected: ui.NewSignal(true),
		}
	}
	c.importErr.Set("")
	c.importCandidates.Set(cands)
}

func (c *controller) commitImport() {
	cands := c.importCandidates.Peek()
	selected := make([]domain.Machine, 0, len(cands))
	for _, cand := range cands {
		if cand.Selected.Peek() {
			selected = append(selected, cand.Machine)
		}
	}
	if len(selected) == 0 {
		c.importErr.Set("Select at least one host to import")
		return
	}
	n, err := c.app.ImportMachines(selected)
	if err != nil {
		c.importErr.Set("Import failed: " + err.Error())
		return
	}
	c.importErr.Set("")
	c.importCandidates.Set([]importCandidate{})
	c.importText.Set("")
	c.importOpen.Set(false)
	c.app.ShowToast(fmt.Sprintf("Imported %d server(s)", n), theme.ToneOK)
}
