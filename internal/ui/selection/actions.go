package selection

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// MachineIDs keeps batch actions in display order and excludes hidden rows.
func MachineIDs(visible []domain.Machine, selected map[uuid.UUID]bool) []uuid.UUID {
	var ids []uuid.UUID
	for _, m := range visible {
		if selected[m.ID] {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func OpenTerminals(app *state.AppState, ids []uuid.UUID) {
	for _, id := range ids {
		app.OpenTerminalForMachine(id)
	}
}

func addresses(visible []domain.Machine, selected map[uuid.UUID]bool) []string {
	var addresses []string
	for _, m := range visible {
		if addr := strings.TrimSpace(m.RemoteAddress); selected[m.ID] && addr != "" {
			addresses = append(addresses, addr)
		}
	}
	return addresses
}
func reportCopy(app *state.AppState, count int, err error) {
	if err != nil {
		app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	if count == 1 {
		app.ShowToast(app.TPeek(i18n.KeyServersCopiedAddress), theme.ToneOK)
	} else {
		app.ShowToast(app.TfPeek(i18n.KeyHomeCopiedCount, count), theme.ToneOK)
	}
}
func CopyAddresses(app *state.AppState, visible []domain.Machine, selected map[uuid.UUID]bool) {
	a := addresses(visible, selected)
	if len(a) > 0 {
		ui.Current().WriteClipboardThen(strings.Join(a, "\n"), func(err error) { reportCopy(app, len(a), err) })
	}
}
func CopyAddressButton(app *state.AppState, visible func() []domain.Machine, selected func() map[uuid.UUID]bool) {
	count := 0
	theme.CopyAction(func() string { return app.T(i18n.KeyHomeCopyAddresses) }, func() string {
		a := addresses(visible(), selected())
		count = len(a)
		return strings.Join(a, "\n")
	}, func(err error) { reportCopy(app, count, err) })
}

// DeleteConfirmed stops on the first failure, including a cleanup failure
// after a machine has already been removed.
func DeleteConfirmed(app *state.AppState, ids []uuid.UUID) {
	for i, id := range ids {
		if err := app.DeleteMachine(id); err != nil {
			deleted := i
			if _, exists := app.MachineByID(id); !exists {
				deleted++
			}
			app.ShowToast(app.TfPeek(i18n.KeyHomeDeleteFailed, deleted, err.Error()), theme.ToneDanger)
			return
		}
	}
	if len(ids) == 1 {
		app.ShowToast(app.TPeek(i18n.KeyServersDeletedOne), theme.ToneOK)
	} else {
		app.ShowToast(app.TfPeek(i18n.KeyHomeDeletedCount, len(ids)), theme.ToneOK)
	}
}

func DeletePrompt(app *state.AppState, count int) string {
	if count == 1 {
		return app.T(i18n.KeyServersDeleteOnePrompt)
	}
	return app.Tf(i18n.KeyHomeDeletePrompt, count)
}
