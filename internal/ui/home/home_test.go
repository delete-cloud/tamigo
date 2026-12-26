package home_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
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

func assertRetinaPNG(t *testing.T, tt *ui.Tester, wantW, wantH int) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("tt.Image() returned nil")
	}
	if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
		t.Fatalf("rendered bounds = %dx%d, want %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), wantW, wantH)
	}
	assertImageNotUniform(t, img)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if buf.Len() < 1024 {
		t.Fatalf("encoded PNG suspiciously tiny (%d bytes)", buf.Len())
	}
}

func assertImageNotUniform(t *testing.T, img image.Image) {
	t.Helper()
	b := img.Bounds()
	first := img.At(b.Min.X, b.Min.Y)
	stepX := max(1, b.Dx()/64)
	stepY := max(1, b.Dy()/64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if img.At(x, y) != first {
				return
			}
		}
	}
	t.Fatal("rendered image is a single uniform color (blank frame)")
}

func assertNoReactiveBugs(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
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
	if got := home.FormatCompactCount(1_250_000); got != "1.2M" {
		t.Fatalf("FormatCompactCount(1.25M) = %q", got)
	}
	if got := home.FormatCompactCount(2500); got != "2.5K" {
		t.Fatalf("FormatCompactCount(2500) = %q", got)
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
	phys, virt := home.SplitInterfaces(netInfo)
	if len(phys) != 1 || phys[0].Device != "eth0" || len(virt) != 1 || virt[0].Device != "lo" {
		t.Fatalf("SplitInterfaces = phys:%v virt:%v", phys, virt)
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
			Memory:    domain.MemoryInfo{MemTotal: 16 * 1024 * 1024, PhyUsed: 8 * 1024 * 1024, MemCached: 2 * 1024 * 1024},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "100G", Used: "45G", Free: "55G", Percent: 45}},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{{Device: "eth0", RxBytesPerSec: 2048, TxBytesPerSec: 1024}},
			},
			System: domain.SystemInfo{ReleaseName: "Ubuntu 24.04 LTS", UptimeSec: 10 * 86400},
		},
	})

	// Desktop 1280x800 test with Tamio Light theme at 2x Retina.
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.Page(app)
		})
	}, 1280, 800)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()

	// Verify 52pt toolbar is a draggable window region and Home has NO giant "Fleet Overview" page title.
	if !tt.DragRegionAt(ui.Point{X: 400, Y: 26}) {
		t.Fatal("expected draggable 52pt toolbar region on Home")
	}

	texts := tt.Texts()
	if slices.Contains(texts, "Fleet Overview") {
		t.Fatalf("Tamio Home must not render a giant 'Fleet Overview' page title: %v", texts)
	}
	for _, want := range []string{"All", "Edge", "Production", "New", "New Server", "🇯🇵", "JP TOKYO 01", "🇸🇬", "SG EDGE 02", "Ubuntu 24.04 · up 10d 0h", "37%", "50%", "45%", "CPU", "MEM", "DISK", app.T(i18n.KeyHomeNoCredsHint)} {
		if !slices.Contains(texts, want) {
			t.Fatalf("desktop home missing %q in %v", want, texts)
		}
	}
	if !tt.HasExactText("New") {
		t.Fatal("desktop toolbar must have Tamio compact 'New' primary button")
	}

	// Retina 2x PNG sanity check on Light desktop Home.
	assertRetinaPNG(t, tt, 2560, 1600)

	// Clicking "+ New" capsule opens global server editor modal.
	if err := tt.Click("New Server"); err != nil {
		t.Fatalf("Click(New Server): %v", err)
	}
	tt.Frame()
	if app.EditorTarget.Peek() == nil {
		t.Fatal("expected EditorTarget to open after clicking New Server")
	}
	app.CloseServerEditor()
	tt.Frame()

	// Filter to "Edge" group -> hides JP TOKYO 01, keeps SG EDGE 02.
	if err := tt.Click("Edge"); err != nil {
		t.Fatalf("Click(Edge): %v", err)
	}
	tt.Frame()
	texts = tt.Texts()
	if !slices.Contains(texts, "SG EDGE 02") {
		t.Fatalf("expected SG EDGE 02 under Edge filter, got %v", texts)
	}
	if slices.Contains(texts, "JP TOKYO 01") {
		t.Fatalf("JP TOKYO 01 should be filtered out under Edge group: %v", texts)
	}

	// Quick actions on the single visible card (SG EDGE 02): Terminal button, SFTP in context menu, Inspect via card click.
	if err := tt.Click(app.T(i18n.KeyHomeOpenTerminal)); err != nil {
		t.Fatalf("Click(Open Terminal): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("ActiveRoute = %q, want RouteTerminal", app.ActiveRoute.Peek())
	}
	termReqs := app.ConsumeTerminalRequests()
	if len(termReqs) != 1 || termReqs[0].MachineID != m2.ID {
		t.Fatalf("TerminalRequests = %+v, want machine %s", termReqs, m2.ID)
	}

	tt.SetSystemMenus(true)
	if err := tt.RightClick("SG EDGE 02"); err != nil {
		t.Fatalf("RightClick(SG EDGE 02): %v", err)
	}
	if err := tt.ChooseMenuItem(app.T(i18n.KeyHomeOpenFiles)); err != nil {
		t.Fatalf("ChooseMenuItem(Open Files): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("ActiveRoute = %q, want RouteFiles", app.ActiveRoute.Peek())
	}
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != m2.ID {
		t.Fatalf("SFTPRequests = %+v, want machine %s", sftpReqs, m2.ID)
	}

	app.SelectMachine(nil)
	tt.Frame()
	if err := tt.Click("SG EDGE 02"); err != nil {
		t.Fatalf("Click(SG EDGE 02 card): %v", err)
	}
	tt.Frame()
	if sel := app.SelectedMachineID.Peek(); sel == nil || *sel != m2.ID {
		t.Fatalf("SelectedMachineID = %v, want %s after clicking card", sel, m2.ID)
	}
	app.SelectMachine(nil)
	tt.Frame()

	// Reset to All.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("Click(All): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "JP TOKYO 01") {
		t.Fatal("expected JP TOKYO 01 back after clicking All")
	}

	assertNoReactiveBugs(t, tt)

	// Mobile 390x844 test: selecting a server replaces fleet grid with stacked Inspector + Back button.
	app.SelectMachine(nil)
	ttMob := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.Page(app)
		})
	}, 390, 844)
	defer ttMob.Close()
	ttMob.SetScale(2)
	ttMob.Frame()
	assertRetinaPNG(t, ttMob, 780, 1688)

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
	assertNoReactiveBugs(t, ttMob)
}

func TestHomeInspectorAllFourTabsAndDarkRetinaPNG(t *testing.T) {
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
			Processor: domain.ProcessorInfo{
				Summary: domain.CorePercentInfo{SumUsed: 64, SumUser: 50, SumSystem: 12, SumIOWait: 2},
			},
			Memory: domain.MemoryInfo{
				MemTotal: 64 * 1024 * 1024, PhyUsed: 32 * 1024 * 1024, MemFree: 24 * 1024 * 1024, MemCached: 8 * 1024 * 1024,
				SwapTotal: 8 * 1024 * 1024, SwapUsed: 1 * 1024 * 1024,
			},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "500G", Used: "210G", Free: "290G", Percent: 42}},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{
					{Device: "ens3", RxBytesPerSec: 4096, TxBytesPerSec: 8192, RxBytesTotal: 1048576, TxBytesTotal: 2097152},
					{Device: "docker0", RxBytesPerSec: 512, TxBytesPerSec: 256},
				},
			},
			DiskIO: domain.DiskIOInfo{
				Devices: []domain.DiskIODevice{{Name: "nvme0n1", ReadBytesPerSec: 1024 * 1024, WriteBytesPerSec: 2048 * 1024, ReadOpsPerSec: 120, WriteOpsPerSec: 240, ReadWaitMs: 0.4, WriteWaitMs: 0.9}},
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

	tt := ui.NewTesterWith(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.Page(app)
		})
	}, 1280, 800, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)

	// Tab 1: Overview verifies Tamio boxes (CPU facts + LoadRings, Memory, Network + IPv4 + Virtual disclosure, Mount + Disk I/O, GPU).
	ovTexts := tt.Texts()
	for _, want := range []string{
		"Debian GNU/Linux 12", "gpu-us-01", "16",
		"SYS", "USER", "IO WAIT", "NICE", "LOAD",
		"ens3", "198.51.100.7", "VIRTUAL INTERFACES",
		"nvme0n1", "SPEED", "TOTAL", "IOPS", "WAIT",
		"NVIDIA GPU · CUDA 12.6", "H100",
	} {
		if !slices.Contains(ovTexts, want) {
			t.Fatalf("Overview tab missing %q in %v", want, ovTexts)
		}
	}

	// Expand Virtual Interfaces disclosure and verify docker0 appears.
	if err := tt.Click("VIRTUAL INTERFACES"); err != nil {
		t.Fatalf("Click(VIRTUAL INTERFACES): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "docker0") {
		t.Fatalf("expected virtual interface docker0 after expanding disclosure, got %v", tt.Texts())
	}

	// Dark 2x Retina PNG sanity check with Inspector open.
	assertRetinaPNG(t, tt, 2560, 1600)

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

	assertNoReactiveBugs(t, tt)
}

func TestMonitorPageDashboardAndToolSwitcher(t *testing.T) {
	app := newTestAppState(t)

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "DE Frankfurt 01",
		RemoteAddress: "203.0.113.55",
		RemotePort:    "22",
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m.ID: {
			MachineID: m.ID.String(),
			Scope:     domain.MonitorScopeFull,
			CPUCount:  4,
			Processor: domain.ProcessorInfo{
				Summary: domain.CorePercentInfo{SumUsed: 52.5, SumUser: 38, SumSystem: 12, SumIOWait: 2.5},
				Cores: []domain.CorePercentInfo{
					{Name: "cpu0", SumUsed: 40},
					{Name: "cpu1", SumUsed: 65},
					{Name: "cpu2", SumUsed: 50},
					{Name: "cpu3", SumUsed: 55},
				},
			},
			Memory: domain.MemoryInfo{
				MemTotal: 32 * 1024 * 1024, PhyUsed: 18 * 1024 * 1024, MemFree: 10 * 1024 * 1024, MemCached: 4 * 1024 * 1024,
				SwapTotal: 4 * 1024 * 1024, SwapUsed: 512 * 1024,
			},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "200G", Used: "90G", Free: "110G", Percent: 45}},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{{Device: "eth0", RxBytesPerSec: 125000, TxBytesPerSec: 64000}},
			},
			Addresses: map[string]string{"eth0": "203.0.113.55"},
			System:    domain.SystemInfo{ReleaseName: "Ubuntu 24.04 LTS", Hostname: "fra-01", UptimeSec: 12 * 86400, Load1: 1.42, Load5: 1.18, Load15: 0.94, RunningProcs: 3, TotalProcs: 182},
		},
	})

	tt := ui.NewTesterWith(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.MonitorPage(app, m.ID)
		})
	}, 1280, 800, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"Terminal", "Files", "Monitor", "LOAD", "1.42", "PROCESSOR", "52.5", "MEMORY", "RECEIVE", "TRANSMIT", "DISKS", "NETWORK", "fra-01"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("MonitorPage missing %q in %v", want, texts)
		}
	}

	// Switch Processor Summary -> Cores and Memory RAM -> Swap.
	if err := tt.Click("Cores"); err != nil {
		t.Fatalf("Click(Cores): %v", err)
	}
	if err := tt.Click("Swap"); err != nil {
		t.Fatalf("Click(Swap): %v", err)
	}
	tt.Frame()

	assertRetinaPNG(t, tt, 2560, 1600)

	// Clicking "Terminal" in the 52pt centered tool switcher calls SwitchServerTool -> RouteTerminal.
	if err := tt.Click("Terminal"); err != nil {
		t.Fatalf("Click(Terminal): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("ActiveRoute = %q, want RouteTerminal after tool switcher click", app.ActiveRoute.Peek())
	}

	// Clicking "Files" switches to RouteFiles.
	if err := tt.Click("Files"); err != nil {
		t.Fatalf("Click(Files): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("ActiveRoute = %q, want RouteFiles after tool switcher click", app.ActiveRoute.Peek())
	}

	assertNoReactiveBugs(t, tt)
}

func startUnknownHostSSHServerForHome(t *testing.T) (string, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(conn, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(ssh.Prohibited, "test")
				}
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	return h, p
}

func TestC4MonitorPageMountRefreshUsesRestrictedBackgroundDialer(t *testing.T) {
	host, port := startUnknownHostSSHServerForHome(t)

	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })

	var dialAttempted atomic.Bool
	dialDone := make(chan struct{}, 2)
	app, err := state.NewAppState(state.Options{
		Vault: vs,
		Dial: func(ctx context.Context, opts tssh.DialOptions) (*tssh.Client, error) {
			dialAttempted.Store(true)
			defer func() {
				select {
				case dialDone <- struct{}{}:
				default:
				}
			}()
			return tssh.Dial(ctx, opts)
		},
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if err := app.UpdatePreferences(func(p *domain.Preferences) {
		p.LiveMonitorEnabled = true
	}); err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}

	mUnknown := domain.Machine{
		ID:            uuid.New(),
		Name:          "mount-unknown-host",
		RemoteAddress: host,
		RemotePort:    port,
	}
	mUnknown.SetSignsInWithoutCredentials(true)
	if err := app.SaveMachine(mUnknown); err != nil {
		t.Fatalf("SaveMachine unknown: %v", err)
	}

	markerFile := filepath.Join(t.TempDir(), "mount-proxy-executed.marker")
	mProxy := domain.Machine{
		ID:            uuid.New(),
		Name:          "mount-proxy-host",
		RemoteAddress: "127.0.0.1",
		RemotePort:    "22",
	}
	mProxy.SetSignsInWithoutCredentials(true)
	mProxy.SetProxyCommand("touch " + markerFile)
	if err := app.SaveMachine(mProxy); err != nil {
		t.Fatalf("SaveMachine proxy: %v", err)
	}

	// 1. Mounting MonitorPage for unknown-host machine must NOT auto-trust its host key!
	ttUnknown := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.MonitorPage(app, mUnknown.ID)
		})
	}, 1280, 800)
	ttUnknown.Frame()
	select {
	case <-dialDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for MonitorPage mount refresh dial on mUnknown")
	}
	ttUnknown.Frame()
	ttUnknown.Close()

	if !dialAttempted.Load() {
		t.Fatal("expected MonitorPage mount refresh to attempt dial")
	}
	if khs := vs.KnownHosts(); len(khs) != 0 {
		t.Fatalf("MonitorPage mount refresh auto-trusted unknown host key! knownHosts=%+v", khs)
	}

	// 2. Mounting MonitorPage for ProxyCommand machine must refuse BEFORE invoking ProxyCommand!
	ttProxy := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			home.MonitorPage(app, mProxy.ID)
		})
	}, 1280, 800)
	ttProxy.Frame()
	// Drain UI posts until the background mount refresh finishes.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ttProxy.Frame()
		if !app.MonitorPolling.Peek()[mProxy.ID] {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	ttProxy.Frame()
	ttProxy.Close()

	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("MonitorPage mount refresh executed untrusted ProxyCommand (marker file %s exists!)", markerFile)
	}
}
