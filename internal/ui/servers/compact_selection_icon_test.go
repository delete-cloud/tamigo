package servers

import (
	"bytes"
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCompactServerCheckboxRepaintsOnSelectionChange(t *testing.T) {
	app := newTestApp(t)
	mswipeParitySeedTwoServers(t, app)
	tt := ui.NewTesterWith(mountServersWithHost(app), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	longPressRow(t, tt, "alpha")
	mswipeParityChoose(t, tt, "Toggle Selection")
	if !tt.HasExactText("1 selected") {
		t.Fatalf("expected initial selection count, got %v", tt.Texts())
	}
	cropAt := func(rect image.Rectangle) []byte {
		im := tt.Image()
		out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
		for y := range rect.Dy() {
			for x := range rect.Dx() {
				out.SetRGBA(x, y, im.RGBAAt(rect.Min.X+x, rect.Min.Y+y))
			}
		}
		return out.Pix
	}
	iconRect := func(label string) image.Rectangle {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("row %q missing", label)
		}
		return image.Rect(int(r.X)+10, int(r.Center().Y)-22, int(r.X)+46, int(r.Center().Y)+22)
	}

	betaUnchecked := cropAt(iconRect("Connect to beta"))
	mswipeParityClick(t, tt, "Connect to beta")
	if !tt.HasExactText("2 selected") {
		t.Fatalf("expected 2 selected, got %v", tt.Texts())
	}
	betaChecked := cropAt(iconRect("Connect to beta"))
	if bytes.Equal(betaUnchecked, betaChecked) {
		t.Fatal("beta checkbox pixels unchanged after selecting beta")
	}
	mswipeParityClick(t, tt, "Connect to beta")
	if !tt.HasExactText("1 selected") {
		t.Fatalf("expected 1 selected after deselect, got %v", tt.Texts())
	}
	if after := cropAt(iconRect("Connect to beta")); !bytes.Equal(betaUnchecked, after) {
		t.Fatal("beta checkbox pixels did not revert after deselecting beta")
	}
	mswipeParityAssertClean(t, tt)
}
