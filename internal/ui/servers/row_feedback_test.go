package servers

import (
	"image/color"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Check the first painted frame without moving the pointer off the row.
// A correct selection signal alone doesn't guarantee visible feedback.
func TestServerRowSelectionVisibleUnderPointer(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app := newTestApp(t)
		m := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "192.0.2.10", RemotePort: "22", Attachment: map[string]string{"auth": "none"}}
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
		tt := ui.NewTesterWith(mountServersWithTheme(app, dark), 1280, 820, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.Frame()
		r, ok := tt.Find(m.Name)
		if !ok {
			t.Fatal("missing server row")
		}
		// Sample the empty space just to the right of the name.
		fill := func() color.RGBA { return tt.Image().RGBAAt(int(r.X+r.W+8), int(r.Center().Y)) }
		tt.MoveTo(r.Center())
		hover := fill()
		tt.ClickAt(r.Center())
		clicked := fill()
		tt.MoveTo(ui.Point{})
		selected := fill()
		if clicked == hover || clicked != selected {
			t.Errorf("dark=%v hover=%v click=%v selected after pointer left=%v", dark, hover, clicked, selected)
		}
		assertHealthy(t, tt)
	}
}
