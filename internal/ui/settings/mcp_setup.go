package settings

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/skills"
)

// ResolveTamigoMCPCommand finds the best runnable path for tamigo-mcp:
// sibling of the running app executable, ~/.local/bin/tamigo-mcp, PATH lookup,
// or bare "tamigo-mcp" fallback.
func ResolveTamigoMCPCommand() string {
	binName := "tamigo-mcp"
	if runtime.GOOS == "windows" {
		binName = "tamigo-mcp.exe"
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		cand := filepath.Join(filepath.Dir(exe), binName)
		if isRegularExecutable(cand) {
			return cand
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", binName)
		if isRegularExecutable(cand) {
			return cand
		}
	}
	if found, err := exec.LookPath(binName); err == nil && found != "" {
		return found
	}
	return binName
}

func isRegularExecutable(p string) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func mcpEnvVarName(goos string) string {
	if goos == "windows" {
		return "TAMIGO_MCP_ENDPOINT"
	}
	return "TAMIGO_MCP_SOCKET"
}

func quoteShellArg(arg, goos string) string {
	if arg == "" {
		return "''"
	}
	if !strings.ContainsAny(arg, " \t\n\r'\"\\$`!;|&()<>?*[]{}~#%") {
		return arg
	}
	if goos == "windows" {
		// PowerShell single-quoted strings are completely literal (neutralizing
		// $(), $VAR, backticks, and %VAR%), with embedded single quotes doubled.
		return "'" + strings.ReplaceAll(arg, "'", "''") + "'"
	}
	// POSIX single-quote escaping neutralizes $(), backticks, $VAR, !, and globs.
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// MCPClaudeCodeCommand builds a copy-ready `claude mcp add` CLI command.
func MCPClaudeCodeCommand(command, endpoint, goos string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		cmd = "tamigo-mcp"
	}
	parts := []string{"claude", "mcp", "add", "--transport", "stdio"}
	if ep := strings.TrimSpace(endpoint); ep != "" {
		parts = append(parts, "-e", quoteShellArg(mcpEnvVarName(goos)+"="+ep, goos))
	}
	parts = append(parts, "tamigo", "--", quoteShellArg(cmd, goos))
	return strings.Join(parts, " ")
}

// MCPCodexConfigTOML builds a copy-ready Codex `~/.codex/config.toml` block.
func MCPCodexConfigTOML(command, endpoint, goos string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		cmd = "tamigo-mcp"
	}
	var b strings.Builder
	b.WriteString("[mcp_servers.tamigo]\n")
	b.WriteString("command = ")
	b.WriteString(strconv.Quote(cmd))
	b.WriteByte('\n')
	if ep := strings.TrimSpace(endpoint); ep != "" {
		b.WriteString("\n[mcp_servers.tamigo.env]\n")
		b.WriteString(mcpEnvVarName(goos))
		b.WriteString(" = ")
		b.WriteString(strconv.Quote(ep))
		b.WriteByte('\n')
	}
	return b.String()
}

// InstallAgentSkill writes the embedded Tamigo SKILL.md into
// `<homeDir>/.agents/skills/tamigo/SKILL.md` atomically and returns the path.
func InstallAgentSkill(homeDir string) (string, error) {
	home := strings.TrimSpace(homeDir)
	if home == "" {
		return "", fmt.Errorf("settings: home directory is empty")
	}
	if len(skills.TamigoSkillMD) == 0 {
		return "", fmt.Errorf("settings: embedded tamigo SKILL.md is empty")
	}
	dir := filepath.Join(home, ".agents", "skills", "tamigo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("settings: create skill dir: %w", err)
	}
	dst := filepath.Join(dir, "SKILL.md")
	tmp, err := os.CreateTemp(dir, ".SKILL.md.tmp-*")
	if err != nil {
		return "", fmt.Errorf("settings: create temp skill file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(skills.TamigoSkillMD); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("settings: write skill file: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("settings: chmod skill file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("settings: close skill file: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", fmt.Errorf("settings: install skill file: %w", err)
	}
	cleanup = false
	return dst, nil
}
