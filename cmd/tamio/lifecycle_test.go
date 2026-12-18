package main

import (
	"bytes"
	"context"
	"image/png"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/mcp"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/files"
	"github.com/delete-cloud/tamio-mygo/internal/ui/terminal"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestHandleMainWindowClose(t *testing.T) {
	tests := []struct {
		name        string
		quitting    bool
		keepAlive   bool
		wantHidden  bool
		wantPrevent bool
	}{
		{
			name:        "non-quitting desktop close hides window",
			quitting:    false,
			keepAlive:   true,
			wantHidden:  true,
			wantPrevent: true,
		},
		{
			name:        "Cmd+Q quitting allows window close",
			quitting:    true,
			keepAlive:   true,
			wantHidden:  false,
			wantPrevent: false,
		},
		{
			name:        "non-keepalive platform allows window close",
			quitting:    false,
			keepAlive:   false,
			wantHidden:  false,
			wantPrevent: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prevented := false
			hidden := false
			got := handleMainWindowClose(
				tc.quitting,
				tc.keepAlive,
				func() { prevented = true },
				func() { hidden = true },
			)
			if got != tc.wantHidden {
				t.Fatalf("handleMainWindowClose() = %v, want %v", got, tc.wantHidden)
			}
			if prevented != tc.wantPrevent {
				t.Fatalf("preventDefault called = %v, want %v", prevented, tc.wantPrevent)
			}
			if hidden != tc.wantHidden {
				t.Fatalf("hide called = %v, want %v", hidden, tc.wantHidden)
			}
		})
	}
}

func TestShouldKeepAliveOnClose(t *testing.T) {
	if !shouldKeepAliveOnClose("darwin", false) {
		t.Fatal("macOS must keep alive on close even without tray")
	}
	if !shouldKeepAliveOnClose("darwin", true) {
		t.Fatal("macOS must keep alive on close with tray")
	}
	if shouldKeepAliveOnClose("ios", true) || shouldKeepAliveOnClose("android", true) {
		t.Fatal("mobile platforms must never keep alive on close")
	}
	if !shouldKeepAliveOnClose("linux", true) || !shouldKeepAliveOnClose("windows", true) {
		t.Fatal("desktop platforms with active tray should keep alive on close")
	}
	if shouldKeepAliveOnClose("linux", false) || shouldKeepAliveOnClose("windows", false) {
		t.Fatal("non-macOS desktop without active tray must not hide window permanently")
	}
}

func TestTrayIconPNG(t *testing.T) {
	raw := trayIconPNG()
	if len(raw) == 0 {
		t.Fatal("trayIconPNG() returned empty slice")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("png.Decode(trayIconPNG): %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("tray icon size = %dx%d, want 32x32", b.Dx(), b.Dy())
	}
	var transparent, opaqueBlack int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a == 0 {
				transparent++
				continue
			}
			if r != 0 || g != 0 || bl != 0 {
				t.Fatalf("template icon pixel (%d,%d) has non-black RGB (%d,%d,%d,a=%d)", x, y, r, g, bl, a)
			}
			opaqueBlack++
		}
	}
	if transparent == 0 || opaqueBlack == 0 {
		t.Fatalf("expected both transparent (%d) and opaque black (%d) pixels", transparent, opaqueBlack)
	}
}

func TestBuildTrayMenuItems(t *testing.T) {
	var showed, openedSettings int
	itemsEN := buildTrayMenuItems(
		i18n.LocaleEN,
		true,
		func() { showed++ },
		func() { openedSettings++ },
	)
	if len(itemsEN) != 6 {
		t.Fatalf("len(itemsEN) = %d, want 6", len(itemsEN))
	}
	if itemsEN[0].Label != "Show Tamigo" {
		t.Fatalf("itemsEN[0].Label = %q, want %q", itemsEN[0].Label, "Show Tamigo")
	}
	if itemsEN[2].Label != "MCP Server: Running" || !itemsEN[2].Disabled {
		t.Fatalf("itemsEN[2] = {Label:%q, Disabled:%v}, want Running + Disabled", itemsEN[2].Label, itemsEN[2].Disabled)
	}
	if itemsEN[3].Label != "Settings…" {
		t.Fatalf("itemsEN[3].Label = %q, want %q", itemsEN[3].Label, "Settings…")
	}
	if itemsEN[5].Role != mygo.RoleQuit {
		t.Fatalf("itemsEN[5].Role = %q, want %q", itemsEN[5].Role, mygo.RoleQuit)
	}
	itemsEN[0].Click(itemsEN[0], nil)
	itemsEN[3].Click(itemsEN[3], nil)
	if showed != 1 || openedSettings != 1 {
		t.Fatalf("callbacks: showed=%d openedSettings=%d, want 1, 1", showed, openedSettings)
	}

	itemsZH := buildTrayMenuItems(i18n.LocaleZHCN, false, func() {}, func() {})
	if itemsZH[0].Label != "显示 Tamigo" {
		t.Fatalf("itemsZH[0].Label = %q, want %q", itemsZH[0].Label, "显示 Tamigo")
	}
	if itemsZH[2].Label != "MCP 服务：已停止" || !itemsZH[2].Disabled {
		t.Fatalf("itemsZH[2] = {Label:%q, Disabled:%v}, want 已停止 + Disabled", itemsZH[2].Label, itemsZH[2].Disabled)
	}
}

func TestBackgroundApprovalWakeAndTrayRefreshHooks(t *testing.T) {
	st, err := bootstrapAppState(t.TempDir(), store.NewMemoryKeyStore(), false)
	if err != nil {
		t.Fatalf("bootstrapAppState: %v", err)
	}
	defer func() {
		terminal.CloseShared(st)
		files.CloseShared(st)
		_ = st.Close()
	}()

	var wakeCalls int
	var trayUpdates []struct {
		loc i18n.Locale
		mcp bool
	}
	hooks := rootViewHooks{
		onApprovalWake: func() { wakeCalls++ },
		onTraySync: func(loc i18n.Locale, mcpRunning bool) {
			trayUpdates = append(trayUpdates, struct {
				loc i18n.Locale
				mcp bool
			}{loc: loc, mcp: mcpRunning})
		},
	}

	tt := ui.NewTester(buildRootViewWithHooks(st, false, nil, hooks), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if wakeCalls != 0 {
		t.Fatalf("initial wakeCalls = %d, want 0", wakeCalls)
	}
	if len(trayUpdates) == 0 {
		t.Fatal("expected initial tray sync on mount")
	}

	// Simulate an MCP guarded tool requesting user approval while hidden.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sess := mcp.NewSession()
	_, _ = st.MCPServer().HandleLine(ctx, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code"}}}`, sess)
	doneCh := make(chan string, 1)
	go func() {
		out, _ := st.MCPServer().HandleLine(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_host","arguments":{"name":"wake-box","address":"10.20.0.2","port":22,"username":"ubuntu"}}}`, sess)
		doneCh <- out
	}()

	// Wait until PendingApproval is enqueued, then pump UI frames.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if st.PendingApproval.Peek() != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st.PendingApproval.Peek() == nil {
		t.Fatal("PendingApproval was not populated")
	}
	tt.Frame()
	if wakeCalls != 1 {
		t.Fatalf("wakeCalls after approval request = %d, want 1", wakeCalls)
	}

	// Resolve approval (decline) and ensure clearing PendingApproval does not trigger wake again.
	reqID := st.PendingApproval.Peek().ID
	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: reqID,
		Approved:  false,
	}); err != nil {
		t.Fatalf("ResolveMCPApproval: %v", err)
	}
	tt.Frame()
	if out := <-doneCh; out == "" {
		t.Fatal("expected JSON-RPC response after declining approval")
	}
	if wakeCalls != 1 {
		t.Fatalf("wakeCalls after approval cleared = %d, want 1", wakeCalls)
	}

	// Changing locale or MCPRunning should notify onTraySync.
	prevCount := len(trayUpdates)
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale: %v", err)
	}
	tt.Frame()
	if len(trayUpdates) <= prevCount || trayUpdates[len(trayUpdates)-1].loc != i18n.LocaleZHCN {
		t.Fatalf("expected tray sync after locale switch, got %+v", trayUpdates)
	}
}
