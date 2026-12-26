package visualqa_test

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/servers"
	"github.com/delete-cloud/tamigo/internal/ui/settings"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/ui/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func allPages() app.Pages {
	return app.Pages{
		Home:        home.Page,
		Servers:     servers.Page,
		Identities:  vault.IdentitiesPage,
		Snippets:    vault.SnippetsPage,
		PortForward: vault.ForwardsPage,
		Terminal:    terminal.Page,
		Files:       files.Page,
		Monitor:     home.MonitorPage,
		Vault:       vault.Page,
		Settings:    settings.Page,
		EditorHost:  servers.EditorHost,
	}
}

func newRichDemoState(t *testing.T) (*state.AppState, uuid.UUID, uuid.UUID) {
	t.Helper()
	// The Files pane starts in the host's home directory on desktop. Keep
	// screenshots and UI text assertions independent of the developer's files.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{"Documents", "Downloads", "Projects"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })

	st, err := state.NewAppState(state.Options{
		Vault:         vs,
		Catalog:       i18n.Default(),
		ServerVersion: "0.1.0",
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() {
		terminal.CloseShared(st)
		files.CloseShared(st)
		_ = st.Close()
	})

	// Identities (secrets stored in vault, never rendered in UI)
	identKey := domain.Identity{
		ID:         uuid.New(),
		Username:   "deploy",
		PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nDEMO_SECRET_KEY_NEVER_LEAK\n-----END OPENSSH PRIVATE KEY-----\n",
		PublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoTamigoVisualQAPublicKeyMaterial deploy@tamigo",
		Comment:    "Prod Ed25519 Deploy Key",
	}
	identPass := domain.Identity{
		ID:       uuid.New(),
		Username: "root",
		Password: "DEMO_SECRET_PASSWORD_NEVER_LEAK",
		Comment:  "Root Fallback",
	}
	if err := st.SaveIdentity(identKey); err != nil {
		t.Fatalf("SaveIdentity key: %v", err)
	}
	if err := st.SaveIdentity(identPass); err != nil {
		t.Fatalf("SaveIdentity pass: %v", err)
	}
	keyIDStr := identKey.ID.String()

	// Machines across Production / AI / Edge
	mJP := domain.Machine{
		ID:                 uuid.New(),
		Name:               "JP Tokyo-01",
		RemoteAddress:      "203.0.113.10",
		RemotePort:         "22",
		Group:              "Production",
		Comment:            "Primary API ingress & PostgreSQL",
		AssociatedIdentity: &keyIDStr,
		Attachment:         map[string]string{"tags": "prod,ingress"},
	}
	mUS := domain.Machine{
		ID:                 uuid.New(),
		Name:               "US GPU-01",
		RemoteAddress:      "198.51.100.42",
		RemotePort:         "22",
		Group:              "AI",
		Comment:            "NVIDIA H100 inference worker",
		AssociatedIdentity: &keyIDStr,
		Attachment:         map[string]string{"tags": "gpu,vllm"},
	}
	mDE := domain.Machine{
		ID:                 uuid.New(),
		Name:               "DE Frankfurt-02",
		RemoteAddress:      "192.0.2.88",
		RemotePort:         "2222",
		Group:              "Production",
		Comment:            "EU storage & MinIO gateway",
		AssociatedIdentity: &keyIDStr,
		Attachment:         map[string]string{"tags": "eu,storage"},
	}
	mSG := domain.Machine{
		ID:            uuid.New(),
		Name:          "SG Edge-03",
		RemoteAddress: "198.51.100.99",
		RemotePort:    "22",
		Group:         "Edge",
		Comment:       "APAC edge cache",
		Attachment:    map[string]string{"auth": "none", "tags": "edge"},
	}
	for _, m := range []domain.Machine{mJP, mUS, mDE, mSG} {
		if err := st.SaveMachine(m); err != nil {
			t.Fatalf("SaveMachine %s: %v", m.Name, err)
		}
	}

	now := time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)
	st.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mJP.ID: {
			// This is the monitor target. A fixed date would expire and start
			// a background poll against a demo host during offscreen rendering.
			MachineID:   mJP.ID.String(),
			Scope:       domain.MonitorScopeFull,
			CollectedAt: time.Time{},
			CPUCount:    8,
			Processor: domain.ProcessorInfo{
				Summary: domain.CorePercentInfo{SumUsed: 42, SumUser: 31, SumSystem: 9, SumIOWait: 1.5, SumNice: 0.5},
				Cores: []domain.CorePercentInfo{
					{Name: "cpu0", SumUsed: 48}, {Name: "cpu1", SumUsed: 39},
					{Name: "cpu2", SumUsed: 44}, {Name: "cpu3", SumUsed: 37},
					{Name: "cpu4", SumUsed: 52}, {Name: "cpu5", SumUsed: 35},
					{Name: "cpu6", SumUsed: 41}, {Name: "cpu7", SumUsed: 40},
				},
			},
			Memory: domain.MemoryInfo{
				MemTotal: 32 * 1024 * 1024, PhyUsed: 19.5 * 1024 * 1024, MemFree: 7.5 * 1024 * 1024, MemCached: 5 * 1024 * 1024,
				SwapTotal: 4 * 1024 * 1024, SwapUsed: 0.4 * 1024 * 1024,
			},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{
					{MountPoint: "/", Size: "200G", Used: "96G", Free: "104G", Percent: 48},
					{MountPoint: "/data", Size: "1.0T", Used: "620G", Free: "380G", Percent: 62},
				},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{
					{Device: "eth0", RxBytesPerSec: 1_850_000, TxBytesPerSec: 640_000, RxBytesTotal: 148_000_000_000, TxBytesTotal: 89_000_000_000},
					{Device: "docker0", RxBytesPerSec: 12_000, TxBytesPerSec: 8_000},
				},
			},
			DiskIO: domain.DiskIOInfo{
				Devices: []domain.DiskIODevice{
					{Name: "nvme0n1", ReadBytesPerSec: 14 * 1024 * 1024, WriteBytesPerSec: 28 * 1024 * 1024, ReadOpsPerSec: 340, WriteOpsPerSec: 610, ReadWaitMs: 0.4, WriteWaitMs: 0.8},
				},
			},
			TCP:       domain.TCPInfo{ActiveOpens: 18400, PassiveOpens: 42100, AttemptFails: 12, OutSegments: 920000, RetransmittedSegments: 310},
			Addresses: map[string]string{"eth0": "203.0.113.10"},
			System:    domain.SystemInfo{ReleaseName: "Ubuntu 24.04.1 LTS", Hostname: "tokyo-api-01", UptimeSec: 41*86400 + 5*3600, Load1: 1.42, Load5: 1.28, Load15: 1.15},
			Processes: []domain.ProcessInfo{
				{PID: 1024, User: "postgres", CPU: 18.4, Memory: 24.1, RSSKiB: 7_850_000, Command: "postgres: writer process"},
				{PID: 2048, User: "deploy", CPU: 12.1, Memory: 9.8, RSSKiB: 3_120_000, Command: "/usr/local/bin/api-gateway --port 8080"},
				{PID: 812, User: "www-data", CPU: 4.6, Memory: 2.2, RSSKiB: 710_000, Command: "nginx: worker process"},
			},
			Containers: []domain.ContainerInfo{
				{ID: "c1a2b3c4", Name: "api-gateway", Image: "ghcr.io/acme/api:2.4", State: "running", Status: "Up 18 days", CPU: "12.1%", Memory: "3.1 GiB / 8 GiB", NetIO: "42 GB / 18 GB"},
				{ID: "d5e6f7g8", Name: "redis-cache", Image: "redis:7-alpine", State: "running", Status: "Up 41 days", CPU: "2.3%", Memory: "1.4 GiB / 4 GiB", NetIO: "9.2 GB / 8.8 GB"},
			},
		},
		mUS.ID: {
			MachineID:   mUS.ID.String(),
			Scope:       domain.MonitorScopeFull,
			CollectedAt: now,
			CPUCount:    16,
			Processor: domain.ProcessorInfo{
				Summary: domain.CorePercentInfo{SumUsed: 79, SumUser: 65, SumSystem: 12, SumIOWait: 2},
			},
			Memory: domain.MemoryInfo{
				MemTotal: 128 * 1024 * 1024, PhyUsed: 106 * 1024 * 1024, MemFree: 14 * 1024 * 1024, MemCached: 8 * 1024 * 1024,
				SwapTotal: 16 * 1024 * 1024, SwapUsed: 1 * 1024 * 1024,
			},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "2.0T", Used: "1.4T", Free: "600G", Percent: 72}},
			},
			Network: domain.NetworkInfo{
				Interfaces: []domain.NetworkInterface{{Device: "ens3", RxBytesPerSec: 12_400_000, TxBytesPerSec: 4_800_000}},
			},
			System: domain.SystemInfo{ReleaseName: "Debian GNU/Linux 12", Hostname: "gpu-us-01", UptimeSec: 12*86400 + 8*3600, Load1: 9.8, Load5: 8.4, Load15: 7.9},
			Graphics: &domain.GraphicsInfo{
				CUDAVersion: "12.6",
				Units: []domain.GPUUnit{
					{UUID: "GPU-1", Name: "NVIDIA H100 80GB", FanSpeed: "42%", Memory: domain.GPUMemory{Total: 81920, Used: 69632}, Utilization: domain.GPUUtilization{GPUUtil: 91}},
				},
			},
		},
		mDE.ID: {
			MachineID:   mDE.ID.String(),
			Scope:       domain.MonitorScopeSummary,
			CollectedAt: now,
			CPUCount:    4,
			Processor:   domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 19, SumUser: 14, SumSystem: 5}},
			Memory:      domain.MemoryInfo{MemTotal: 16 * 1024 * 1024, PhyUsed: 5.4 * 1024 * 1024, MemFree: 8 * 1024 * 1024, MemCached: 2.6 * 1024 * 1024},
			FileSystem:  domain.FileSystemInfo{Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "500G", Used: "462G", Free: "38G", Percent: 92}}},
			Network:     domain.NetworkInfo{Interfaces: []domain.NetworkInterface{{Device: "eth0", RxBytesPerSec: 420_000, TxBytesPerSec: 1_900_000}}},
			System:      domain.SystemInfo{ReleaseName: "Alpine Linux 3.20", Hostname: "fra-minio-02", UptimeSec: 112 * 86400, Load1: 0.42, Load5: 0.38, Load15: 0.35},
		},
		mSG.ID: {
			MachineID:   mSG.ID.String(),
			Scope:       domain.MonitorScopeSummary,
			CollectedAt: now,
			CPUCount:    4,
			Processor:   domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 11, SumUser: 8, SumSystem: 3}},
			Memory:      domain.MemoryInfo{MemTotal: 8 * 1024 * 1024, PhyUsed: 2.4 * 1024 * 1024, MemFree: 4.5 * 1024 * 1024, MemCached: 1.1 * 1024 * 1024},
			FileSystem:  domain.FileSystemInfo{Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "100G", Used: "28G", Free: "72G", Percent: 28}}},
			Network:     domain.NetworkInfo{Interfaces: []domain.NetworkInterface{{Device: "eth0", RxBytesPerSec: 980_000, TxBytesPerSec: 3_200_000}}},
			System:      domain.SystemInfo{ReleaseName: "Arch Linux", Hostname: "sg-edge-03", UptimeSec: 27 * 86400, Load1: 0.25, Load5: 0.21, Load15: 0.19},
		},
	})

	// Snippets
	for _, sn := range []domain.Snippet{
		{ID: uuid.New(), Name: "Docker Status", Group: "Containers", Code: "docker ps --format 'table {{.Names}}\\t{{.Status}}\\t{{.Ports}}'", Comment: "List running containers"},
		{ID: uuid.New(), Name: "Check Disk Usage", Group: "Ops", Code: "df -hT --exclude-type=tmpfs --exclude-type=devtmpfs", Comment: "Inspect mounted storage"},
		{ID: uuid.New(), Name: "Tail Nginx Errors", Group: "Ops", Code: "sudo tail -n 100 -f /var/log/nginx/error.log", Comment: "Stream reverse-proxy errors"},
		{ID: uuid.New(), Name: "Systemd Failed", Group: "System", Code: "systemctl --failed --no-pager", Comment: "Show failed units"},
	} {
		if err := st.SaveSnippet(sn); err != nil {
			t.Fatalf("SaveSnippet: %v", err)
		}
	}

	// Port Forwards
	jpID := mJP.ID
	deID := mDE.ID
	for _, pf := range []domain.PortForward{
		{ID: uuid.New(), ForwardOrientation: domain.ForwardLocal, BindPort: 5432, TargetHost: "127.0.0.1", TargetPort: 5432, UsingMachine: &jpID},
		{ID: uuid.New(), ForwardOrientation: domain.ForwardRemote, BindPort: 8443, TargetHost: "127.0.0.1", TargetPort: 3000, UsingMachine: &deID},
	} {
		if err := st.SavePortForward(pf); err != nil {
			t.Fatalf("SavePortForward: %v", err)
		}
	}

	// OpenDAL Backup Profiles (S3 + WebDAV)
	pR2 := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "Cloudflare R2 Vault",
		Scheme:      "s3",
		Bucket:      "tamigo-backups",
		Region:      "auto",
		Endpoint:    "https://demo.r2.cloudflarestorage.com",
		Root:        "/prod",
		AccessKeyID: "AKIA_DEMO_R2",
		AutoSync:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	pWebDAV := domain.BackupProfile{
		ID:        uuid.New(),
		Name:      "Nextcloud WebDAV",
		Scheme:    "webdav",
		Endpoint:  "https://cloud.example.com/remote.php/dav/files/alice",
		Root:      "/Tamigo",
		Username:  "alice",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := st.SaveBackupProfile(pR2, domain.BackupSecret{ProfileID: pR2.ID, SecretAccessKey: "DEMO_R2_SECRET_NEVER_LEAK"}); err != nil {
		t.Fatalf("SaveBackupProfile R2: %v", err)
	}
	if err := st.SetActiveBackupProfile(pR2.ID); err != nil {
		t.Fatalf("SetActiveBackupProfile: %v", err)
	}
	if err := st.SaveBackupProfile(pWebDAV, domain.BackupSecret{ProfileID: pWebDAV.ID, Password: "DEMO_WEBDAV_PASS_NEVER_LEAK"}); err != nil {
		t.Fatalf("SaveBackupProfile WebDAV: %v", err)
	}

	// Agent Activity
	taskName := "Deploy API v2.4"
	act := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      now.Add(-12 * time.Minute),
		Device:    "MacBook-Pro",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{mJP.ID.String()},
		HostNames: []string{mJP.Name},
		Summary:   "Reloaded api-gateway container and verified /healthz",
		Detail:    "docker compose pull && docker compose up -d api-gateway",
		Outcome:   "ok",
		Task:      &taskName,
		Results:   []domain.AgentActivityResult{{Host: mJP.Name, Tail: "Container api-gateway Started\nHTTP/1.1 200 OK"}},
	}
	if err := st.Vault().RecordActivity(act); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}
	st.Activities.Set(st.Vault().Activity())

	// Open a live Monitor session on JP Tokyo-01 so Sidebar Sessions section renders
	st.OpenMonitorForMachine(mJP.ID)
	st.Navigate(state.RouteHome)

	return st, mJP.ID, mUS.ID
}

func savePNG(t *testing.T, tt *ui.Tester, outDir, name string) {
	t.Helper()
	if outDir == "" {
		return
	}
	img := tt.Image()
	if img == nil {
		t.Fatalf("nil image for %s", name)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	p := filepath.Join(outDir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create %s: %v", p, err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", p, err)
	}
}

func assertBrandingAndSecurity(t *testing.T, screen string, texts []string) {
	t.Helper()
	for _, txt := range texts {
		for _, secret := range []string{"DEMO_SECRET_KEY_NEVER_LEAK", "DEMO_SECRET_PASSWORD_NEVER_LEAK", "DEMO_R2_SECRET_NEVER_LEAK", "DEMO_WEBDAV_PASS_NEVER_LEAK"} {
			if strings.Contains(txt, secret) {
				t.Fatalf("[%s] SECRET LEAKED into UI text: %q", screen, txt)
			}
		}
		if strings.Contains(strings.ToLower(txt), "tamio") {
			// Allowed legacy Tamio v2 import labels, Tamio attribution, and libtamio_opendal runtime status
			allowed := strings.Contains(txt, "Tamio v2") ||
				strings.Contains(txt, "Tamio v0.2") ||
				strings.Contains(txt, "Based on Tamio") ||
				strings.Contains(txt, "基于 Tamio") ||
				strings.Contains(txt, "Inspired by Tamio") ||
				strings.Contains(txt, "受 Tamio") ||
				strings.Contains(txt, "Tamio / Rayon") ||
				strings.Contains(txt, "libtamio_opendal")
			if !allowed {
				t.Fatalf("[%s] unexpected leftover Tamio branding in UI text: %q", screen, txt)
			}
		}
	}
}

func assertReactiveClean(t *testing.T, screen string, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("[%s] untracked signal reads: %v", screen, u)
	}
	if sf := tt.StaticEffects(); len(sf) > 0 {
		t.Fatalf("[%s] static effects: %v", screen, sf)
	}
}

func TestVisualQAIntegratedDesktopAndMobile(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("TAMIGO_VISUALQA_DIR"))
	pages := allPages()

	runDesktop := func(modeName string, dark bool) {
		st, jpID, _ := newRichDemoState(t)
		th := theme.Light()
		if dark {
			th = theme.Dark()
		}

		tt := ui.NewTesterWith(func() {
			ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				app.Shell(st, pages)
			})
		}, 1280, 820, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})

		// 1. Home + Server Inspector open on JP Tokyo-01
		jpCopy := jpID
		st.SelectMachine(&jpCopy)
		tt.Frame()
		tt.Advance(350 * time.Millisecond)
		tt.Frame()
		assertBrandingAndSecurity(t, "desktop-home-"+modeName, tt.Texts())
		assertReactiveClean(t, "desktop-home-"+modeName, tt)
		savePNG(t, tt, outDir, "desktop-home-inspector-"+modeName+".png")

		// 2. Servers
		st.Navigate(state.RouteServers)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		assertBrandingAndSecurity(t, "desktop-servers-"+modeName, tt.Texts())
		savePNG(t, tt, outDir, "desktop-servers-"+modeName+".png")

		// 2b. Servers + Server Editor Dialog (Light only to keep suite lean)
		if !dark {
			servers.OpenEditor(st, &jpCopy)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-server-editor-"+modeName, tt.Texts())
			savePNG(t, tt, outDir, "desktop-server-editor-"+modeName+".png")
			st.CloseServerEditor()
			tt.Frame()
		}

		// 3. Identities, Snippets, Port Forwards
		if !dark {
			st.Navigate(state.RouteIdentities)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-identities", tt.Texts())
			savePNG(t, tt, outDir, "desktop-identities-light.png")

			st.Navigate(state.RouteSnippets)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-snippets", tt.Texts())
			savePNG(t, tt, outDir, "desktop-snippets-light.png")

			st.Navigate(state.RoutePortForward)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-forwards", tt.Texts())
			savePNG(t, tt, outDir, "desktop-forwards-light.png")
		}

		// 4. Monitor session page (Dark) + Files session page (Light)
		if dark {
			st.OpenMonitorForMachine(jpID)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-monitor-dark", tt.Texts())
			savePNG(t, tt, outDir, "desktop-monitor-dark.png")
		} else {
			st.Navigate(state.RouteFiles)
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-files-light", tt.Texts())
			savePNG(t, tt, outDir, "desktop-files-light.png")
		}

		// 5. Settings (OpenDAL Backup hero + About Tamigo)
		st.Navigate(state.RouteSettings)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		assertBrandingAndSecurity(t, "desktop-settings-backup-"+modeName, tt.Texts())
		savePNG(t, tt, outDir, "desktop-settings-backup-"+modeName+".png")

		if !dark {
			_ = tt.Click("About")
			tt.Frame()
			assertBrandingAndSecurity(t, "desktop-settings-about-light", tt.Texts())
			savePNG(t, tt, outDir, "desktop-settings-about-light.png")
		}
		assertReactiveClean(t, "desktop-end-"+modeName, tt)
	}

	runMobile := func(modeName string, dark bool) {
		st, _, _ := newRichDemoState(t)
		th := theme.Light()
		if dark {
			th = theme.Dark()
		}
		tt := ui.NewTesterWith(func() {
			ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				app.Shell(st, pages)
			})
		}, 390, 844, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.SetScale(2)
		tt.Frame()
		assertBrandingAndSecurity(t, "mobile-home-"+modeName, tt.Texts())
		savePNG(t, tt, outDir, "mobile-home-"+modeName+".png")

		if !dark {
			st.Navigate(state.RouteServers)
			tt.Frame()
			assertBrandingAndSecurity(t, "mobile-servers-light", tt.Texts())
			savePNG(t, tt, outDir, "mobile-servers-light.png")

			_ = tt.Click("More")
			tt.Frame()
			assertBrandingAndSecurity(t, "mobile-more-light", tt.Texts())
			savePNG(t, tt, outDir, "mobile-more-light.png")
		} else {
			st.Navigate(state.RouteSettings)
			tt.Frame()
			assertBrandingAndSecurity(t, "mobile-settings-dark", tt.Texts())
			savePNG(t, tt, outDir, "mobile-settings-dark.png")
		}
		assertReactiveClean(t, "mobile-end-"+modeName, tt)
	}

	runZHCN := func() {
		st, jpID, _ := newRichDemoState(t)
		if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
			t.Fatalf("SetLocale(zh-CN): %v", err)
		}
		ttDesktop := ui.NewTesterWith(func() {
			ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				app.Shell(st, pages)
			})
		}, 1280, 820, ui.TesterOptions{Dark: true})
		defer ttDesktop.Close()
		ttDesktop.SetScale(2)
		ttDesktop.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})

		jpCopy := jpID
		st.SelectMachine(&jpCopy)
		ttDesktop.Frame()
		ttDesktop.Advance(350 * time.Millisecond)
		ttDesktop.Frame()
		assertBrandingAndSecurity(t, "desktop-home-zhcn", ttDesktop.Texts())
		assertReactiveClean(t, "desktop-home-zhcn", ttDesktop)
		savePNG(t, ttDesktop, outDir, "desktop-home-zhcn.png")

		ttMobile := ui.NewTesterWith(func() {
			ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				app.Shell(st, pages)
			})
		}, 390, 844, ui.TesterOptions{Dark: false})
		defer ttMobile.Close()
		ttMobile.SetScale(2)
		ttMobile.Frame()
		assertBrandingAndSecurity(t, "mobile-home-zhcn", ttMobile.Texts())
		assertReactiveClean(t, "mobile-home-zhcn", ttMobile)
		savePNG(t, ttMobile, outDir, "mobile-home-zhcn.png")
	}

	runDesktop("light", false)
	runDesktop("dark", true)
	runMobile("light", false)
	runMobile("dark", true)
	runZHCN()
}
