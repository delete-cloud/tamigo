package vault

import (
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func seedFailingForward(t *testing.T, app interface {
	SavePortForward(domain.PortForward) error
}, machineID uuid.UUID) {
	t.Helper()
	rule := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           18089,
		TargetHost:         "127.0.0.1",
		TargetPort:         80,
		UsingMachine:       &machineID,
		Attachment:         map[string]string{tunnel.AttachmentKeyBindHost: "invalid.test"},
	}
	if err := app.SavePortForward(rule); err != nil {
		t.Fatal(err)
	}
}

func waitForwardStartFailure(t *testing.T, appToast func() string, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(appToast(), "Start tunnel failed") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	if !strings.Contains(appToast(), "Start tunnel failed") {
		t.Fatal("expected start failure toast")
	}
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
}

func TestCompactForwardSwitchRevertsOnStartFailure(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleEN)
	seedFailingForward(t, app, ids[0])
	tt := ui.NewTesterWith(mountPage(app, ForwardsPage), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	mswipeParityClick(t, tt, "Start")
	waitForwardStartFailure(t, func() string {
		if toast := app.Toast.Peek(); toast != nil {
			return toast.Text
		}
		return ""
	}, tt)

	info, ok := tt.AccessByRole(ui.RoleSwitch, "Start")
	if !ok || info.Checked {
		t.Fatalf("compact switch stayed checked after failed start: found=%v checked=%v", ok, info.Checked)
	}
	mswipeParityAssertClean(t, tt)
}

func TestDesktopForwardSwitchRevertsOnStartFailure(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleEN)
	seedFailingForward(t, app, ids[0])
	tt := ui.NewTesterWith(mountPage(app, ForwardsPage), 1280, 820, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	label := "Toggle forward :18089"
	if err := tt.Click(label); err != nil {
		t.Fatalf("click desktop forward switch: %v", err)
	}
	waitForwardStartFailure(t, func() string {
		if toast := app.Toast.Peek(); toast != nil {
			return toast.Text
		}
		return ""
	}, tt)

	info, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok || info.Checked {
		t.Fatalf("desktop switch stayed checked after failed start: found=%v checked=%v", ok, info.Checked)
	}
	mswipeParityAssertClean(t, tt)
}
