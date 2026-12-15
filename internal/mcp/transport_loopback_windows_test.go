//go:build windows

package mcp

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestH5WindowsLoopbackEndpointOwnerOnlyDACL(t *testing.T) {
	h := newTestHarness(t)
	epPath := filepath.Join(t.TempDir(), "agent.endpoint")

	tr, err := StartLoopbackTransport(h.server, epPath)
	if err != nil {
		t.Fatalf("StartLoopbackTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	sd, err := windows.GetNamedSecurityInfo(
		epPath,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION,
	)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}

	ctrl, _, err := sd.Control()
	if err != nil {
		t.Fatalf("sd.Control: %v", err)
	}
	if ctrl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("expected SE_DACL_PROTECTED on endpoint file DACL, control=0x%x", ctrl)
	}

	dacl, defaulted, err := sd.DACL()
	if err != nil {
		t.Fatalf("sd.DACL: %v", err)
	}
	if dacl == nil || defaulted {
		t.Fatalf("expected explicit non-nil DACL, dacl=%v defaulted=%v", dacl, defaulted)
	}

	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	wantSID := tokenUser.User.Sid

	if dacl.AceCount != 1 {
		t.Fatalf("expected exactly 1 ACE (current user owner-only), got %d", dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatalf("GetAce: %v", err)
	}
	aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !aceSID.Equals(wantSID) {
		t.Fatalf("endpoint DACL ACE SID %s does not match current user SID %s", aceSID.String(), wantSID.String())
	}
}
