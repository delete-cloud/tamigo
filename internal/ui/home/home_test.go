package home_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/home"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func newTestAppState(t *testing.T) *state.AppState {
	t.Helper()
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })

	app, err := state.NewAppState(state.Options{Vault: vs})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func TestHelpersFormattingAndFlags(t *testing.T) {
	flagCases := map[string]string{
		"JP Tokyo 01":   "🇯🇵",
		"us-sjc-1":      "🇺🇸",
		"SG-EDGE-1":     "🇸🇬",
		"UK London":     "🇬🇧",
		"KR ICN ORACLE": "🇰🇷",
		"prod-db-01":    "",
	}
	for label, want := range flagCases {
		if got := home.CountryFlag(label); got != want {
			t.Errorf("CountryFlag(%q) = %q, want %q", label, got, want)
		}
	}

	if got := home.FormatOSBadge("Ubuntu 24.04.1 LTS"); got != "Ubuntu 24.04.1" {
		t.Fatalf("FormatOSBadge = %q, want Ubuntu 24.04.1", got)
	}
	if got := home.FormatOSBadge("Arch Linux ARM"); got != "Arch Linux" {
		t.Fatalf("FormatOSBadge(Arch) = %q, want Arch Linux", got)
	}
	if got := home.FormatUptime(41*86400 + 5*3600 + 120); got != "up 41d 5h" {
		t.Fatalf("FormatUptime = %q, want up 41d 5h", got)
	}
	if got := home.FormatBytes(1536 * 1024); got != "1.5 MB" {
		t.Fatalf("FormatBytes = %q, want 1.5 MB", got)
	}
	if got := home.FormatRate(2048); got != "2.0 KB/s" {
		t.Fatalf("FormatRate = %q, want 2.0 KB/s", got)
	}

	fs := domain.FileSystemInfo{
		Mounts: []domain.FileSystemMount{
			{MountPoint: "/boot", Percent: 12},
			{MountPoint: "/", Percent: 48, Used: "48G", Size: "100G"},
		},
	}
	pm, ok := home.PrimaryMount(fs)
	if !ok || pm.MountPoint != "/" || pm.Percent != 48 {
		t.Fatalf("PrimaryMount = (%+v, %v), want / 48%%", pm, ok)
	}

	netInfo := domain.NetworkInfo{
		Interfaces: []domain.NetworkInterface{
			{Device: "lo", RxBytesPerSec: 99999, TxBytesPerSec: 99999},
			{Device: "eth0", RxBytesPerSec: 1000, TxBytesPerSec: 2000, RxBytesTotal: 10, TxBytesTotal: 20},
		},
	}
	rx, tx, rxTot, txTot := home.AggregateNetwork(netInfo)
	if rx != 1000 || tx != 2000 || rxTot != 10 || txTot != 20 {
		t.Fatalf("AggregateNetwork excluded loopback failed: got %d %d %d %d", rx, tx, rxTot, txTot)
	}
}

func TestHomeDesktopFilteringActionsAndMobileStacking(t *testing.T) {
	app := newTestAppState(t)

	m1 := domain.Machine{
		ID:            uuid.New(),
		Name:          "JP Tokyo 01",
		RemoteAddress: "10.0.1.10",
		RemotePort:    "22",
		Group:         "Production",
	}
	m2 := domain.Machine{
		ID:            uuid.New(),
		Name:          "SG Edge 02",
		RemoteAddress: "10.0.2.20",
		RemotePort:    "2222",
		Group:         "Edge",
	}
	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine m1: %v", err)
	}
	if err := app.SaveMachine(m2); err != nil {
		t.Fatalf("SaveMachine m2: %v", err)
	}

	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m1.ID: {
			MachineID: m1.ID.String(),
			Scope:     domain.MonitorScopeFull,
			Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 37, SumUser: 25, SumSystem: 10, SumIOWait: 2}},
			Memory:    domain.MemoryInfo{MemTotal: 16 * 1024 * 1024, PhyUsed: 8 * 1024 * 1024},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "100G", Used: "45G", Percent: 45}},
			},
			System: domain.SystemInfo{ReleaseName: "Ubuntu 24.04 LTS", UptimeSec: 10 * 86400},
		},
	})

	// Desktop 1280x800 test.
	tt := ui.NewTester(func() { home.Page(app) }, 1280, 800)
	defer tt.Close()
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"Fleet Overview", "2 servers · 1 live", "🇯🇵 JP Tokyo 01", "🇸🇬 SG Edge 02", "Ubuntu 24.04 · up 10d 0h", "37%", "50%", "45%"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("desktop home missing %q in %v", want, texts)
		}
	}

	// Filter to "Edge" group -> hides JP Tokyo 01, keeps SG Edge 02.
	if err := tt.Click("Edge"); err != nil {
		t.Fatalf("Click(Edge): %v", err)
	}
	tt.Frame()
	texts = tt.Texts()
	if !slices.Contains(texts, "🇸🇬 SG Edge 02") {
		t.Fatalf("expected SG Edge 02 under Edge filter, got %v", texts)
	}
	if slices.Contains(texts, "🇯🇵 JP Tokyo 01") {
		t.Fatalf("JP Tokyo 01 should be filtered out under Edge group: %v", texts)
	}

	// Quick actions on the single visible card (SG Edge 02): Terminal and SFTP.
	if err := tt.Click("Terminal"); err != nil {
		t.Fatalf("Click(Terminal): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("ActiveRoute = %q, want RouteTerminal", app.ActiveRoute.Peek())
	}
	termReqs := app.ConsumeTerminalRequests()
	if len(termReqs) != 1 || termReqs[0].MachineID != m2.ID {
		t.Fatalf("TerminalRequests = %+v, want machine %s", termReqs, m2.ID)
	}

	if err := tt.Click("SFTP"); err != nil {
		t.Fatalf("Click(SFTP): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("ActiveRoute = %q, want RouteFiles", app.ActiveRoute.Peek())
	}
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != m2.ID {
		t.Fatalf("SFTPRequests = %+v, want machine %s", sftpReqs, m2.ID)
	}

	// Reset to All.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("Click(All): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "🇯🇵 JP Tokyo 01") {
		t.Fatal("expected JP Tokyo 01 back after clicking All")
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("desktop home untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("desktop home static effects: %v", static)
	}

	// Mobile 390x844 test: selecting a server replaces fleet grid with stacked Inspector + Back button.
	app.SelectMachine(nil)
	ttMob := ui.NewTester(func() { home.Page(app) }, 390, 844)
	defer ttMob.Close()
	ttMob.Frame()

	id1 := m1.ID
	app.SelectMachine(&id1)
	ttMob.Frame()
	mobTexts := ttMob.Texts()
	if !slices.Contains(mobTexts, "Back") || !slices.Contains(mobTexts, "Overview") {
		t.Fatalf("mobile stacked inspector missing Back/Overview in %v", mobTexts)
	}
	if err := ttMob.Click("Back"); err != nil {
		t.Fatalf("mobile Click(Back): %v", err)
	}
	ttMob.Frame()
	if app.SelectedMachineID.Peek() != nil {
		t.Fatal("expected SelectedMachineID cleared after clicking Back on mobile")
	}
	if untracked := ttMob.Untracked(); len(untracked) > 0 {
		t.Fatalf("mobile home untracked signal reads: %v", untracked)
	}
}

func TestHomeInspectorAllFourTabs(t *testing.T) {
	app := newTestAppState(t)

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "US GPU Node",
		RemoteAddress: "198.51.100.7",
		RemotePort:    "22",
		Group:         "AI",
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m.ID: {
			MachineID: m.ID.String(),
			Scope:     domain.MonitorScopeFull,
			CPUCount:  16,
			Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 64, SumUser: 50, SumSystem: 12, SumIOWait: 2}},
			Memory:    domain.MemoryInfo{MemTotal: 64 * 1024 * 1024, PhyUsed: 32 * 1024 * 1024, SwapTotal: 8 * 1024 * 1024, SwapUsed: 1 * 1024 * 1024},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "500G", Used: "210G", Percent: 42}},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{{Device: "ens3", RxBytesPerSec: 4096, TxBytesPerSec: 8192, RxBytesTotal: 1048576, TxBytesTotal: 2097152}},
			},
			DiskIO: domain.DiskIOInfo{
				Devices: []domain.DiskIODevice{{Name: "nvme0n1", ReadBytesPerSec: 1024 * 1024, WriteBytesPerSec: 2048 * 1024, ReadOpsPerSec: 120, WriteOpsPerSec: 240}},
			},
			TCP:       domain.TCPInfo{ActiveOpens: 500, PassiveOpens: 400, AttemptFails: 3, OutSegments: 1000, RetransmittedSegments: 10},
			Addresses: map[string]string{"ens3": "198.51.100.7"},
			System:    domain.SystemInfo{ReleaseName: "Debian GNU/Linux 12", Hostname: "gpu-us-01", UptimeSec: 5 * 86400, Load1: 1.25, Load5: 1.10, Load15: 0.95},
			Graphics: &domain.GraphicsInfo{
				CUDAVersion: "12.6",
				Units: []domain.GPUUnit{
					{UUID: "GPU-1", Name: "NVIDIA H100", FanSpeed: "35%", Memory: domain.GPUMemory{Total: 81920, Used: 40960}, Utilization: domain.GPUUtilization{GPUUtil: 88}},
				},
			},
		},
	})

	taskName := "Deploy vLLM"
	longTail := strings.Repeat("Z", 900)
	act := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC),
		Device:    "M4-MacBook",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{m.ID.String()},
		HostNames: []string{m.Name},
		Summary:   "Run container",
		Detail:    "docker compose up -d",
		Outcome:   "ok",
		Task:      &taskName,
		Results:   []domain.AgentActivityResult{{Host: m.Name, Tail: longTail}},
	}
	if err := app.Vault().RecordActivity(act); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}
	app.Activities.Set(app.Vault().Activity())

	idCopy := m.ID
	app.SelectMachine(&idCopy)

	tt := ui.NewTester(func() { home.Page(app) }, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Tab 1: Overview verifies OS, cores, IPv4, Disk I/O, and NVIDIA GPU.
	ovTexts := tt.Texts()
	for _, want := range []string{"Debian GNU/Linux 12", "gpu-us-01", "16", "ens3 (198.51.100.7)", "Disk nvme0n1", "NVIDIA GPU · CUDA 12.6", "NVIDIA H100"} {
		if !slices.Contains(ovTexts, want) {
			t.Fatalf("Overview tab missing %q in %v", want, ovTexts)
		}
	}

	// Tab 2: Processes.
	if err := tt.Click("Processes"); err != nil {
		t.Fatalf("Click(Processes): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Refresh Processes") {
		t.Fatalf("Processes tab missing Refresh Processes in %v", tt.Texts())
	}

	// Tab 3: Containers.
	if err := tt.Click("Containers"); err != nil {
		t.Fatalf("Click(Containers): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Refresh Containers") {
		t.Fatalf("Containers tab missing Refresh Containers in %v", tt.Texts())
	}

	// Tab 4: Activity (verifies task title and 600-rune tail trimming).
	if err := tt.Click("Activity"); err != nil {
		t.Fatalf("Click(Activity): %v", err)
	}
	tt.Frame()
	actTexts := tt.Texts()
	if !slices.Contains(actTexts, "Deploy vLLM") {
		t.Fatalf("Activity tab missing task title in %v", actTexts)
	}
	trimmedTail := strings.Repeat("Z", domain.ActivityTailLimit)
	if !slices.Contains(actTexts, trimmedTail) {
		t.Fatalf("Activity tab did not display 600-rune trimmed tail")
	}
	if slices.Contains(actTexts, longTail) {
		t.Fatal("Activity tab displayed untrimmed >600-rune tail")
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("inspector untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("inspector static effects: %v", static)
	}
}
