package mcp

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// Values of the run tools' shell argument: Windows PowerShell 5 and
// PowerShell 7. Without one, a Windows server's login shell runs the command.
const (
	ShellPowerShell = "powershell"
	ShellPwsh       = "pwsh"
)

// cmd.exe takes at most 8191 characters; leave room for how sshd starts it.
const maxWindowsCommandLine = 8000

// powerShellRunner runs the Base64 script in $__s and prints its exit code after
// ExitMarker. The script is compiled on its own, so it may start with param or
// using. It ends with the marker rather than `exit`, which would drop a table
// PowerShell has not printed yet; a script that throws or exits prints none.
//
// PowerShell 7 colors even redirected output unless PSStyle says otherwise.
// Windows PowerShell 5 reports failure for a native command that succeeded but
// wrote to a redirected stderr (2>&1); its exit code tells.
const powerShellRunner = `if (!$__s) { throw 'The login shell changed the command, so the script was not run. If that shell is PowerShell, leave out the shell argument.' }
$__s = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($__s))
try { [Console]::OutputEncoding = New-Object Text.UTF8Encoding } catch { $Error.Clear() }
if ($PSStyle) { $PSStyle.OutputRendering = 'PlainText' }
$ProgressPreference = 'SilentlyContinue'; $LASTEXITCODE = 0; $__ok = $null
. ([scriptblock]::Create($__s + "` + "`n`n`$__ok = `$?" + `"))
$__r = $?; if ($null -eq $__ok) { $__ok = $__r }
if (!$__ok -and !$LASTEXITCODE -and $Error.Count -and $Error[0].FullyQualifiedErrorId -like 'NativeCommandError*') { $__ok = $true }
$__code = if ($__ok) { 0 } elseif ($LASTEXITCODE) { $LASTEXITCODE } else { 1 }
"` + "`n" + ExitMarker + `$__code"`

// WrapPowerShell runs command in shell (ShellPowerShell or ShellPwsh),
// whichever shell the login uses. The script travels as Base64, so neither
// cmd.exe nor an outer PowerShell reinterprets its quotes, % or $.
// -EncodedCommand would do the same, but turns errors into CLIXML.
//
// OpenSSH for Windows 7.7 drops the double quotes when the login shell is
// PowerShell, which then runs what follows the semicolon itself. So the script
// stays Base64 until the runner, which finds no $__s there and refuses.
func WrapPowerShell(shell, command string) (string, error) {
	encode := func(text string) string { return "'" + base64.StdEncoding.EncodeToString([]byte(text)) + "'" }
	wrapped := shell + ` -NoLogo -NoProfile -NonInteractive -Command "Set-Variable __s ` + encode(command) +
		`; Invoke-Expression ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String(` + encode(powerShellRunner) + `)))"`
	if len(wrapped) > maxWindowsCommandLine {
		return "", fmt.Errorf("the PowerShell command is too long for Windows (%d bytes, about 5000 fit); it was not run. Split it, or copy a script file to the server and run that", len(command))
	}
	return wrapped, nil
}

var digits = regexp.MustCompile(`\d+`)

// ParseCodePage reads the number from chcp's localized reply, such as
// "Active code page: 437"; 0 when there is none.
func ParseCodePage(reply string) int {
	all := digits.FindAllString(reply, -1)
	if len(all) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(all[len(all)-1])
	return n
}

var codePages = map[int]encoding.Encoding{
	437: charmap.CodePage437, 850: charmap.CodePage850, 852: charmap.CodePage852,
	855: charmap.CodePage855, 858: charmap.CodePage858, 860: charmap.CodePage860,
	862: charmap.CodePage862, 863: charmap.CodePage863, 865: charmap.CodePage865,
	866: charmap.CodePage866, 874: charmap.Windows874,
	932: japanese.ShiftJIS, 936: simplifiedchinese.GBK, 949: korean.EUCKR, 950: traditionalchinese.Big5,
	1250: charmap.Windows1250, 1251: charmap.Windows1251, 1252: charmap.Windows1252,
	1253: charmap.Windows1253, 1254: charmap.Windows1254, 1255: charmap.Windows1255,
	1256: charmap.Windows1256, 1257: charmap.Windows1257, 1258: charmap.Windows1258,
	54936: simplifiedchinese.GB18030,
}

// IsUTF8 reports whether console output is UTF-8. A timeout or the output limit
// may have cut its last character short.
func IsUTF8(text string) bool {
	if utf8.ValidString(text) {
		return true
	}
	for n := 1; n < utf8.UTFMax && n < len(text); n++ {
		head, tail := text[:len(text)-n], text[len(text)-n:]
		if utf8.RuneStart(tail[0]) {
			// With nothing but ASCII before it, this may as well be one GBK character.
			return !utf8.FullRuneInString(tail) && utf8.ValidString(head) && utf8.RuneCountInString(head) < len(head)
		}
	}
	return false
}

// DecodeCodePage converts console output to UTF-8. Text that already is
// UTF-8, or whose code page is unknown, comes back unchanged.
func DecodeCodePage(text string, codePage int) string {
	enc := codePages[codePage]
	if enc == nil || IsUTF8(text) {
		return text
	}
	decoded, err := enc.NewDecoder().String(text)
	if err != nil {
		return text
	}
	return strings.ToValidUTF8(decoded, "\uFFFD")
}
