package state

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/mcp"
)

const gbkChinese = "\xd6\xd0\xce\xc4" // 中文 in code page 936

// startWindows answers as a Chinese Windows does: chcp.com in code page 936.
func startWindows(t *testing.T, r execReply) *execServer {
	return startExecServer(t, "SSH-2.0-OpenSSH_for_Windows_9.5", func(command string) execReply {
		if command == "chcp.com" {
			return execReply{stdout: "\xbb\xee\xb6\xaf\xb4\xfa\xc2\xeb\xd2\xb3: 936\r\n"}
		}
		return r
	})
}

func TestMCPRunCommandOnWindows(t *testing.T) {
	marker := "\n" + mcp.ExitMarker + "7\r\n"
	zero, one, three, seven := 0, 1, 3, 7
	for _, tc := range []struct {
		name, shell string
		reply       execReply
		output      string
		code        *int
		failed      bool
		asksPage    bool
	}{
		{"login shell", "", execReply{stdout: "a\r\n", stderr: "b\r\n", status: 7}, "a\nb\n", &seven, false, false},
		{"login shell prints a marker", "", execReply{stdout: mcp.ExitMarker + "7\r\n"}, mcp.ExitMarker + "7\n", &zero, false, false},
		{"GBK output", "", execReply{stdout: gbkChinese + "\r\n", stderr: "err " + gbkChinese, status: 1}, "中文\nerr 中文", &one, false, true},
		{"UTF-8 output", "", execReply{stdout: "中文\r\n"}, "中文\n", &zero, false, false},
		{"GBK output before a timeout", "", execReply{stdout: gbkChinese + "\r\n", hang: true}, "中文\n", nil, true, true},
		{"PowerShell", mcp.ShellPowerShell, execReply{stdout: "中文\r\n" + marker, stderr: "warning\r\n"}, "中文\nwarning\n", &seven, false, false},
		{"PowerShell fails after printing a marker", mcp.ShellPwsh, execReply{stdout: mcp.ExitMarker + "0\r\n", status: 3}, mcp.ExitMarker + "0\n", &three, false, false},
		{"PowerShell times out after printing a marker", mcp.ShellPwsh, execReply{stdout: mcp.ExitMarker + "0\r\n", hang: true}, mcp.ExitMarker + "0\n", nil, true, false},
		{"PowerShell throws", mcp.ShellPwsh, execReply{stdout: "a\r\n", stderr: "boom\r\n", status: 1}, "a\nboom\n", &one, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestAppState(t, nil)
			server := startWindows(t, tc.reply)
			timeout := 20 * time.Second
			if tc.reply.hang {
				timeout = 2 * time.Second
			}
			req := mcp.RunCommandRequest{Command: `dir "%TEMP%"`, Shell: tc.shell, Timeout: timeout}
			req.Machines = append(req.Machines, saveExecMachine(t, st, server))
			got := runMCPRequest(t, st, req)[0]
			if got.Output != tc.output || !reflect.DeepEqual(got.ExitCode, tc.code) || (got.Error != nil) != tc.failed {
				t.Fatalf("result = %+v, want output %q, code %v, failed %v", got, tc.output, tc.code, tc.failed)
			}
			want := req.Command
			if tc.shell != "" {
				var err error
				if want, err = mcp.WrapPowerShell(tc.shell, req.Command); err != nil {
					t.Fatal(err)
				}
			}
			sent := []string{want}
			if tc.asksPage {
				sent = append(sent, "chcp.com")
			}
			if got := server.received(); !reflect.DeepEqual(got, sent) {
				t.Fatalf("sent %q, want %q", got, sent)
			}
		})
	}
}

func TestMCPRunCommandRefusesBeforeSending(t *testing.T) {
	st := newTestAppState(t, nil)
	windows, linux, router := startWindows(t, execReply{}), startPOSIX(t), startRouterOS(t)
	w, l, r := saveExecMachine(t, st, windows), saveExecMachine(t, st, linux), saveExecMachine(t, st, router)

	sudo := runMCP(t, st, "dir", true, w)[0]
	if sudo.ExitCode != nil || sudo.Error == nil || *sudo.Error != errWindowsSudo.Error() {
		t.Fatalf("sudo on Windows = %+v", sudo)
	}
	req := mcp.RunCommandRequest{Command: "Get-Date", Shell: mcp.ShellPowerShell, Timeout: 20 * time.Second}
	req.Machines = append(req.Machines, l, r)
	for _, got := range runMCPRequest(t, st, req) {
		if got.ExitCode != nil || got.Error == nil || *got.Error != errShellWindows.Error() {
			t.Fatalf("shell outside Windows = %+v", got)
		}
	}
	long := mcp.RunCommandRequest{Command: strings.Repeat("a", 6000), Shell: mcp.ShellPowerShell, Timeout: 20 * time.Second}
	long.Machines = append(long.Machines, w)
	if got := runMCPRequest(t, st, long)[0]; got.ExitCode != nil || got.Error == nil || !strings.Contains(*got.Error, "too long") {
		t.Fatalf("long script = %+v", got)
	}
	if sent := append(append(windows.received(), linux.received()...), router.received()...); len(sent) != 0 {
		t.Fatalf("sent %q after refusing", sent)
	}
}

func TestMCPRunCommandCanceledOnWindowsAsksNothingMore(t *testing.T) {
	st := newTestAppState(t, nil)
	server := startWindows(t, execReply{stdout: gbkChinese, hang: true})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	req := mcp.RunCommandRequest{Command: "dir", Timeout: 20 * time.Second}
	req.Machines = append(req.Machines, saveExecMachine(t, st, server))
	results, err := (&mcpAdapter{state: st}).RunCommand(ctx, req)
	if err != nil || len(results) != 1 || results[0].Error == nil {
		t.Fatalf("results = %+v, %v", results, err)
	}
	if got := server.received(); !reflect.DeepEqual(got, []string{"dir"}) {
		t.Fatalf("sent %q after the caller canceled", got)
	}
}

func TestMCPRunCommandIgnoresAFailedCodePageQuery(t *testing.T) {
	st := newTestAppState(t, nil)
	server := startExecServer(t, "SSH-2.0-OpenSSH_for_Windows_9.5", func(command string) execReply {
		if command == "chcp.com" {
			return execReply{stdout: "error 936\r\n", status: 1}
		}
		return execReply{stdout: gbkChinese}
	})
	if got := runMCP(t, st, "dir", false, saveExecMachine(t, st, server))[0]; got.Output != gbkChinese || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("result = %+v", got)
	}
}
