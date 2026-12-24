package terminal

import (
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// The leading space opts out of history where ignorespace is enabled. The
// shell-specific syntax is parsed only by its own shell. All eval arguments
// are constants: no directory names or commands are interpolated. Skip control
// bytes rather than allowing a directory name to inject terminal escapes.
const shellDirectoryHook = ` test -n "$FISH_VERSION" && eval 'function __tamigo_cwd --on-event fish_prompt; ` +
	`if not string match -qr "[[:cntrl:]]" -- "$PWD"; printf "\e]7;file://%s\a" (string replace -a "%" "%25" -- "$PWD"); end; end' ` +
	`|| eval 'if [ -n "${ZSH_VERSION:-}${BASH_VERSION:-}" ]; then ` +
	`__tamigo_cwd() { case "$PWD" in *[[:cntrl:]]*) return;; esac; printf "\033]7;file://%s\007" "${PWD//\%/%25}"; }; ` +
	`if [ -n "${ZSH_VERSION:-}" ]; then eval "precmd_functions+=(__tamigo_cwd)"; ` +
	`else PROMPT_COMMAND="__tamigo_cwd${PROMPT_COMMAND:+;$PROMPT_COMMAND}"; fi; fi'`

func shellInput(commands ...string) string {
	var input strings.Builder
	for _, cmd := range commands {
		if cmd == "" {
			continue
		}
		cmd = strings.ReplaceAll(cmd, "\r\n", "\n")
		cmd = strings.ReplaceAll(cmd, "\r", "\n")
		input.WriteString(cmd)
		if !strings.HasSuffix(cmd, "\n") {
			input.WriteByte('\n')
		}
	}
	return input.String()
}

// DirectoryReport belongs to one terminal connection, even when two tabs
// report the same path. The serial also detects /a -> /b -> /a while hidden.
type DirectoryReport struct {
	Path    string
	Serial  uint64
	source  string
	dialSeq uint64
}

// IsCurrentDirectory checks the report both when Files starts a listing and
// when the listing returns. Neither a tab ID nor a machine UUID on its own
// identifies the SSH connection that reported the path.
func (c *Controller) IsCurrentDirectory(mid uuid.UUID, report DirectoryReport) bool {
	if report.Serial == 0 || c.DirectoryReports.Peek()[mid] != report {
		return false
	}
	if report.source == "" {
		return c.app == nil
	}
	tab := c.FindTab(report.source)
	if tab == nil || tab.MachineID != mid || !c.matchesTarget(tab) {
		return false
	}
	tab.mu.Lock()
	defer tab.mu.Unlock()
	return !tab.closed && tab.dialSeq == report.dialSeq
}

func (c *Controller) forgetTabDirectory(tab *Tab) {
	report := c.DirectoryReports.Peek()[tab.MachineID]
	if report.source == "" || report.source == tab.ID {
		c.forgetDirectory(tab.MachineID)
	}
}

func (c *Controller) reportDirectory(tab *Tab, dir string) {
	tab.mu.Lock()
	seq := tab.dialSeq
	tab.mu.Unlock()
	c.reportSessionDirectory(tab, seq, dir)
}

func (c *Controller) reportSessionDirectory(tab *Tab, seq uint64, dir string) {
	if len(dir) > 4096 || !strings.HasPrefix(dir, "/") || !utf8.ValidString(dir) ||
		strings.TrimSpace(dir) != dir || strings.IndexFunc(dir, unicode.IsControl) >= 0 {
		return
	}
	tab.mu.Lock()
	current := !tab.closed && tab.dialSeq == seq
	tab.mu.Unlock()
	if !current {
		return
	}
	if !c.matchesTarget(tab) {
		c.forgetTabDirectory(tab)
		return
	}
	tab.CurrentDir.Set(dir)
	mid := tab.MachineID
	if tab.IsLocal || mid == uuid.Nil {
		return
	}
	reports := c.DirectoryReports.Peek()
	if last := reports[mid]; last.Path == dir && last.source == tab.ID && last.dialSeq == seq {
		return
	}
	next := maps.Clone(reports)
	next[mid] = DirectoryReport{Path: dir, Serial: c.seq.Add(1), source: tab.ID, dialSeq: seq}
	c.DirectoryReports.Set(next)
}

func (c *Controller) forgetDirectory(mid uuid.UUID) {
	if reports := c.DirectoryReports.Peek(); reports[mid].Serial != 0 {
		next := maps.Clone(reports)
		delete(next, mid)
		c.DirectoryReports.Set(next)
	}
}
