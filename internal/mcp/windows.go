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

// WrapPowerShell runs command in shell (ShellPowerShell or ShellPwsh),
// whichever shell the login uses. The script travels as Base64, so neither
// cmd.exe nor an outer PowerShell reinterprets its quotes, % or $.
// -EncodedCommand would do the same, but turns errors into CLIXML.
//
// PowerShell 7 colors even redirected output, so PSStyle is set to plain text;
// Windows PowerShell 5 has no PSStyle. This part is read by the login shell, so
// it must not contain a $, which an outer PowerShell would expand.
//
// The script ends with the exit marker rather than `exit`, which would drop a
// table PowerShell has not printed yet.
func WrapPowerShell(shell, command string) (string, error) {
	script := "$ProgressPreference = 'SilentlyContinue'; $LASTEXITCODE = 0\n" + command + "\n" +
		"$__ok = $?; $__code = if ($__ok) { 0 } elseif ($LASTEXITCODE) { $LASTEXITCODE } else { 1 }\n" +
		"\"`n" + ExitMarker + "$__code\""
	wrapped := shell + ` -NoLogo -NoProfile -NonInteractive -Command "` +
		`try { [Console]::OutputEncoding = New-Object Text.UTF8Encoding } catch {}; ` +
		`try { (Get-Variable PSStyle -ValueOnly -ErrorAction Stop).OutputRendering = 'PlainText' } catch {}; ` +
		`Invoke-Expression ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` +
		base64.StdEncoding.EncodeToString([]byte(script)) + `')))"`
	if len(wrapped) > maxWindowsCommandLine {
		return "", fmt.Errorf("the PowerShell command is too long for Windows (%d bytes, about 5500 fit); it was not run. Split it, or copy a script file to the server and run that", len(command))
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

// DecodeCodePage converts console output to UTF-8. Text that already is
// UTF-8, or whose code page is unknown, comes back unchanged.
func DecodeCodePage(text string, codePage int) string {
	enc := codePages[codePage]
	if enc == nil || utf8.ValidString(text) {
		return text
	}
	decoded, err := enc.NewDecoder().String(text)
	if err != nil {
		return text
	}
	return strings.ToValidUTF8(decoded, "\uFFFD")
}
