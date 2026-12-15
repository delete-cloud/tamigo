//go:build windows

package mcp

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// restrictEndpointFile applies a protected, owner-only NTFS DACL to path
// (matching Unix 0600 semantics so no other local user can read the bearer token).
func restrictEndpointFile(path string) error {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("query current process user SID: %w", err)
	}
	if tokenUser == nil || tokenUser.User.Sid == nil {
		return fmt.Errorf("query current process user SID: empty user SID")
	}

	entries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(tokenUser.User.Sid),
			},
		},
	}

	dacl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("build owner-only DACL for %s: %w", path, err)
	}

	// PROTECTED_DACL_SECURITY_INFORMATION blocks inherited ACEs from parent directories
	// so ONLY the current user SID has access to the endpoint bearer token file.
	secInfo := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, secInfo, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("apply owner-only DACL to %s: %w", path, err)
	}
	return nil
}
