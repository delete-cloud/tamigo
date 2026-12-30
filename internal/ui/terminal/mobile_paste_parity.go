package terminal

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type mtermParityPasteInfo struct {
	lines           int
	bytes           int
	trailingNewline bool
}

// mtermParitySummarizePaste returns metadata only; it never returns clipboard content.
func mtermParitySummarizePaste(text string) mtermParityPasteInfo {
	norm := normalizePasteNewlines(text)
	lines := strings.Count(norm, "\n")
	if norm != "" && !strings.HasSuffix(norm, "\n") {
		lines++
	}
	return mtermParityPasteInfo{
		lines:           lines,
		bytes:           len(text),
		trailingNewline: strings.HasSuffix(norm, "\n"),
	}
}

func mtermParityFormatPasteSummary(info mtermParityPasteInfo, tmpl string) string {
	return fmt.Sprintf(tmpl, info.lines, info.bytes)
}

// mtermParityRenderPasteDialog renders the confirmation modal without raw preview text.
func mtermParityRenderPasteDialog(pc *PasteController) {
	ui.DialogFor(pc.Pending, func(text string, panel ui.Element) {
		info := mtermParitySummarizePaste(text)
		panel.Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(480), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusCard))
		ui.Text(pc.tr(i18n.KeyTerminalPasteConfirmTitle)).Style(theme.FSheetTitle)
		ui.Text(pc.tr(mtermParityKeyPasteBody)).Style(theme.FBody)
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S1)).Children(func() {
			ui.Text(mtermParityFormatPasteSummary(info, pc.tr(mtermParityKeyPasteSummary))).Style(theme.MonoStyle, s.Width(s.Fill))
			if info.trailingNewline {
				ui.Text(pc.tr(mtermParityKeyPasteTrailing)).Style(theme.FHelp, s.Width(s.Fill))
			}
			ui.Text(pc.tr(mtermParityKeyPasteHidden)).Style(theme.FHelp, s.Width(s.Fill))
		})
		mtermParityPasteFeedback(pc)
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
			theme.Button(pc.tr(i18n.KeyCommonCancel), theme.ButtonSecondary, pc.CancelPaste)
			theme.Button(pc.tr(i18n.KeyTerminalPasteAction), theme.ButtonDanger, func() {
				_ = pc.ConfirmPaste()
			})
		})
	})

	// Keep feedback reachable above the modal backdrop. After confirmation
	// the dialog closes, so any outstanding warning moves to the renderer.
	ui.Show(func() bool { return pc.Pending.Get() == "" }, func() {
		mtermParityPasteFeedback(pc)
	})
}

func mtermParityPasteFeedback(pc *PasteController) {
	ui.Show(func() bool { return pc.Err != nil && pc.Err.Get() != "" }, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2),
			s.PaddingX(theme.S3), s.PaddingY(theme.S2),
			s.Background(theme.CSurfaceSolid), s.BorderWidth(1), s.BorderColor(theme.CDanger),
		).Children(func() {
			theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
			ui.Text(func() string {
				if pc.Err == nil {
					return ""
				}
				return pc.Err.Get()
			}).Style(theme.FHelp, s.Grow(1), s.MinWidth(0))
			theme.SmallButton(pc.tr(i18n.KeyCommonClose), theme.ButtonSecondary, pc.dismissError)
		})
	})
}
