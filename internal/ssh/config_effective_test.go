package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSSHConfigEffectiveMatchAndProxyJump(t *testing.T) {
	t.Setenv("USER", "owner")
	hosts, err := ParseSSHConfig(strings.NewReader(`
Host web db
 HostName %h.example
 User Alice
Match originalhost web,db host *.example,!db.example user Alice localuser owner
 ProxyJump front:2022,deploy@[2001:db8::1]:2200
 IdentityFile ~/.ssh/%u-%r-%h-%n-%p-%%
Match user alice
 Port 9999
Match originalhost db
 ProxyCommand none
Match all
 Port 2222
 ProxyCommand ignored
Host direct
 ProxyJump none
`))
	if err != nil || len(hosts) != 3 {
		t.Fatalf("parse: %v", err)
	}
	web, db := hosts[0], hosts[1]
	if web.RemoteAddress != "web.example" || web.RemotePort != "2222" || web.Attachment[AttachmentKeyIdentityFile] != "~/.ssh/owner-Alice-web.example-web-2222-%" {
		t.Fatal("effective Match or token expansion incorrect")
	}
	if web.ProxyCommand() != `ssh -W "[%h]:%p" -J "front:2022" -l deploy -p 2200 -- 2001:db8::1` || db.ProxyCommand() != "" || hosts[2].ProxyCommand() != "ignored" {
		t.Fatal("unexpected ProxyJump conversion or first-value precedence")
	}
	direct, err := ParseSSHConfig(strings.NewReader("Host test\n ProxyJump none\n ProxyCommand ignored\n"))
	if err != nil || direct[0].ProxyCommand() != "" {
		t.Fatal("ProxyJump none should override ProxyCommand")
	}
}

func TestParseSSHConfigRejectsUnsafeOrUnsupportedDirectives(t *testing.T) {
	for _, directive := range []string{
		"ProxyJump a,,b", "ProxyJump -oOther", "ProxyJump a:0", "ProxyJump user@b:65536", "ProxyJump x@-bad", "ProxyJump user@other@host", "ProxyJump a:22;echo", "ProxyJump x,$(echo)", "ProxyJump [::1]extra", "ProxyJump [::bad!]", "ProxyJump bad host", "ProxyJump " + strings.Repeat("a,", 32) + "a",
		"ProxyCommand ssh -W %r bad", "ProxyCommand", "Match exec \"private-marker\"", "Match final", "Match host", "Match canonical all", "IdentityFile /tmp/%Z", "Include /not/loaded",
	} {
		hosts, err := ParseSSHConfig(strings.NewReader("Host test\n " + directive + "\n Port 1234"))
		if err == nil || len(hosts) != 0 || strings.Contains(err.Error(), "private-marker") {
			t.Errorf("expected safe diagnostic for %q", directive)
		}
	}
}

func TestParseSSHConfigConditionalInclude(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config")
	if err := os.WriteFile(filepath.Join(dir, "fragment"), []byte("ProxyJump gateway\nPort 2200"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("Host web other\n Match originalhost web\n Include fragment\n Match all\n User common"), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := ParseSSHConfigFile(file)
	if err != nil || len(hosts) != 2 {
		t.Fatalf("parse: %v", err)
	}
	if hosts[0].ProxyCommand() == "" || hosts[0].RemotePort != "2200" || hosts[1].RemotePort != "22" || hosts[1].ProxyCommand() != "" || hosts[0].Username() != "common" || hosts[0].Attachment[AttachmentKeyOpenSSHSource] != canonicalLocalPath(file) {
		t.Fatal("conditional Include leaked or lost scope")
	}
}

func TestParseSSHConfigMixedUnsupportedHosts(t *testing.T) {
	cfg := `Host good
 HostName good.example
Host via
 ProxyCommand ssh -W %h:%p %r@jump
Host unknown-key
 IdentityFile ~/.ssh/%C
Host depends
 Include unavailable
Host invalid
 Port 99999
Host dynamic
Match originalhost dynamic exec "never-run-private-marker"
 ProxyJump risky
Host also-valid
 Port 2300
`
	hosts, err := ParseSSHConfig(strings.NewReader(cfg))
	diag, ok := err.(*SSHConfigDiagnostics)
	if !ok || diag.UnexpandedInclude || len(hosts) != 2 || hosts[0].RemoteAddress != "good.example" || hosts[1].Name != "also-valid" || hosts[1].RemotePort != "2300" {
		t.Fatalf("expected two unaffected hosts: %v, %v", hosts, err)
	}
	for _, part := range []string{"via", "unknown-key", "depends", "invalid", "dynamic", "Include", "Match"} {
		if !strings.Contains(diag.Error(), part) {
			t.Errorf("missing %q in %v", part, err)
		}
	}
	if strings.Contains(diag.Error(), "private-marker") {
		t.Fatal("Match exec content exposed")
	}
}

func TestParseSSHConfigUnresolvedMatchHonorsFirstValueAndStaticCriteria(t *testing.T) {
	for _, match := range []string{"exec \"never\" originalhost affected,complete", "originalhost affected,complete exec \"never\""} {
		cfg := "Host unaffected\nHost complete\n ProxyJump none\nHost affected\nMatch " + match + "\n ProxyCommand secret-command"
		hosts, err := ParseSSHConfig(strings.NewReader(cfg))
		if err == nil || len(hosts) != 2 || hosts[0].Name != "unaffected" || hosts[1].Name != "complete" || hosts[1].ProxyCommand() != "" || strings.Contains(err.Error(), "secret-command") {
			t.Fatalf("unexpected hosts or warning: %v, %v", hosts, err)
		}
	}
}
