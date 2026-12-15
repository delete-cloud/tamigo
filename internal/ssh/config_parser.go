package ssh

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

const (
	// AttachmentKeyOpenSSHAlias records the imported Host alias from ~/.ssh/config.
	AttachmentKeyOpenSSHAlias = "openssh.config.alias"
	// AttachmentKeyIdentityFile records the primary IdentityFile path from ~/.ssh/config.
	AttachmentKeyIdentityFile = "openssh.identity_file"
	// AttachmentKeyIdentityFiles records all IdentityFile paths (newline-separated) from ~/.ssh/config.
	AttachmentKeyIdentityFiles = "openssh.identity_files"
	// AttachmentKeyIdentityAgent records the IdentityAgent directive from ~/.ssh/config.
	AttachmentKeyIdentityAgent = "openssh.identity_agent"
)

type sshConfigBlock struct {
	patterns []string
	isMatch  bool
	entries  []sshConfigDirective
}

type sshConfigDirective struct {
	keyword   string
	rawValue  string
	arguments []string
	line      int
}

const maxSSHConfigIncludeDepth = 5

// ParseSSHConfigFile parses an OpenSSH client config file (such as ~/.ssh/config),
// safely expanding Include directives (relative to the config file's directory or ~/)
// with cycle detection and bounded recursion depth.
func ParseSSHConfigFile(configPath string) ([]domain.Machine, error) {
	resolved, err := expandHomePath(strings.TrimSpace(configPath))
	if err != nil {
		return nil, err
	}
	if resolved == "" {
		return nil, fmt.Errorf("ssh: config file path must not be empty")
	}
	absPath, err := filepath.Abs(resolved)
	if err != nil {
		return nil, fmt.Errorf("ssh: resolve config path %q: %w", configPath, err)
	}
	f, err := os.Open(absPath)
	if err != nil {
		return nil, fmt.Errorf("ssh: open config %q: %w", absPath, err)
	}
	defer f.Close()

	visited := map[string]bool{canonicalLocalPath(absPath): true}
	blocks, concreteOrder, err := scanSSHConfigWithIncludes(f, filepath.Dir(absPath), visited, 0)
	if err != nil {
		return nil, err
	}
	return buildMachinesFromBlocks(blocks, concreteOrder)
}

// ParseSSHConfig parses an OpenSSH client configuration stream (such as ~/.ssh/config)
// and returns concrete imported hosts as validated domain.Machine entries.
//
// Wildcard and negated Host patterns (e.g. "*", "*.example.com", "!bastion") are
// skipped as standalone machines, while their directives still apply to matching
// concrete hosts following OpenSSH's first-value-wins precedence rules.
func ParseSSHConfig(r io.Reader) ([]domain.Machine, error) {
	if r == nil {
		return nil, fmt.Errorf("ssh: config reader must not be nil")
	}

	blocks, concreteOrder, err := scanSSHConfigWithIncludes(r, "", nil, 0)
	if err != nil {
		return nil, err
	}
	return buildMachinesFromBlocks(blocks, concreteOrder)
}

func buildMachinesFromBlocks(blocks []sshConfigBlock, concreteOrder []string) ([]domain.Machine, error) {
	machines := make([]domain.Machine, 0, len(concreteOrder))
	for _, alias := range concreteOrder {
		var (
			hostName         string
			portStr          string
			user             string
			proxyCmd         string
			proxyCmdSet      bool
			identityAgent    string
			identityAgentSet bool
			identityFiles    []string
			seenFiles        = make(map[string]struct{})
		)

		for _, blk := range blocks {
			if blk.isMatch || !matchHostPatterns(blk.patterns, alias) {
				continue
			}
			for _, d := range blk.entries {
				switch d.keyword {
				case "hostname":
					if hostName == "" && len(d.arguments) > 0 {
						hostName = d.arguments[0]
					}
				case "port":
					if portStr == "" && len(d.arguments) > 0 {
						p, err := strconv.Atoi(d.arguments[0])
						if err != nil || p < 1 || p > 65535 {
							return nil, fmt.Errorf("ssh: config line %d: invalid Port %q for host %q", d.line, d.arguments[0], alias)
						}
						portStr = strconv.Itoa(p)
					}
				case "user":
					if user == "" && len(d.arguments) > 0 {
						user = d.arguments[0]
					}
				case "proxycommand":
					if !proxyCmdSet {
						v := strings.TrimSpace(d.rawValue)
						if v != "" {
							proxyCmdSet = true
							if !strings.EqualFold(v, "none") {
								proxyCmd = v
							}
						}
					}
				case "identityagent":
					if !identityAgentSet && len(d.arguments) > 0 {
						v := d.arguments[0]
						identityAgentSet = true
						if !strings.EqualFold(v, "none") {
							identityAgent = v
						}
					}
				case "identityfile":
					if len(d.arguments) > 0 {
						v := d.arguments[0]
						if !strings.EqualFold(v, "none") {
							if _, dup := seenFiles[v]; !dup {
								seenFiles[v] = struct{}{}
								identityFiles = append(identityFiles, v)
							}
						}
					}
				}
			}
		}

		if hostName == "" {
			hostName = alias
		}
		if portStr == "" {
			portStr = strconv.Itoa(domain.DefaultSSHPort)
		}

		m := domain.Machine{
			ID:            uuid.New(),
			Name:          alias,
			RemoteAddress: hostName,
			RemotePort:    portStr,
			Attachment: map[string]string{
				AttachmentKeyOpenSSHAlias: alias,
			},
		}
		if user != "" {
			m.SetUsername(user)
		}
		if proxyCmd != "" {
			m.SetProxyCommand(proxyCmd)
		}
		if len(identityFiles) > 0 {
			m.Attachment[AttachmentKeyIdentityFile] = identityFiles[0]
			m.Attachment[AttachmentKeyIdentityFiles] = strings.Join(identityFiles, "\n")
		}
		if identityAgent != "" {
			m.Attachment[AttachmentKeyIdentityAgent] = identityAgent
		}
		if err := m.Validate(); err != nil {
			return nil, fmt.Errorf("ssh: config host %q invalid: %w", alias, err)
		}
		machines = append(machines, m)
	}

	return machines, nil
}

func scanSSHConfigWithIncludes(r io.Reader, baseDir string, visited map[string]bool, depth int) ([]sshConfigBlock, []string, error) {
	scanner := bufio.NewScanner(r)
	// Allow lines up to 32 KiB matching OpenSSHConfigScanner.
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)

	// Directives before any Host/Match line apply to all hosts (OpenSSH default).
	blocks := []sshConfigBlock{{patterns: []string{"*"}}}
	current := 0
	var concreteOrder []string
	seenAliases := make(map[string]struct{})

	addAlias := func(alias string) {
		key := strings.ToLower(alias)
		if _, exists := seenAliases[key]; !exists {
			seenAliases[key] = struct{}{}
			concreteOrder = append(concreteOrder, alias)
		}
	}

	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if len(line) > 32768 {
			return nil, nil, fmt.Errorf("ssh: config line %d exceeds maximum length", lineNo)
		}
		for i := 0; i < len(line); i++ {
			if line[i] < 32 && line[i] != '\t' {
				return nil, nil, fmt.Errorf("ssh: config line %d contains invalid control character", lineNo)
			}
		}

		keyword, remainder, err := parseConfigDirective(line, lineNo)
		if err != nil {
			return nil, nil, err
		}
		if keyword == "" {
			continue
		}

		switch keyword {
		case "include":
			patterns, err := parseConfigArguments(remainder, lineNo)
			if err != nil {
				return nil, nil, err
			}
			if baseDir == "" || depth >= maxSSHConfigIncludeDepth || blocks[current].isMatch {
				continue
			}
			for _, pat := range patterns {
				expanded, err := expandHomePath(pat)
				if err != nil || expanded == "" {
					continue
				}
				if !filepath.IsAbs(expanded) {
					expanded = filepath.Join(baseDir, expanded)
				}
				matches, err := filepath.Glob(expanded)
				if err != nil || len(matches) == 0 {
					continue
				}
				sort.Strings(matches)
				for _, matchPath := range matches {
					info, statErr := os.Stat(matchPath)
					if statErr != nil || !info.Mode().IsRegular() {
						continue
					}
					canon := canonicalLocalPath(matchPath)
					if visited[canon] {
						continue
					}
					visited[canon] = true
					f, openErr := os.Open(matchPath)
					if openErr != nil {
						continue
					}
					incBlocks, incAliases, incErr := scanSSHConfigWithIncludes(f, filepath.Dir(matchPath), visited, depth+1)
					_ = f.Close()
					if incErr != nil {
						return nil, nil, incErr
					}
					blocks = append(blocks, incBlocks...)
					for _, a := range incAliases {
						addAlias(a)
					}
				}
			}
			// Resume outer Host scope for directives that follow Include.
			if len(blocks) > 0 && current < len(blocks)-1 {
				outerPatterns := blocks[current].patterns
				blocks = append(blocks, sshConfigBlock{patterns: outerPatterns})
				current = len(blocks) - 1
			}
		case "host":
			patterns, err := parseConfigArguments(remainder, lineNo)
			if err != nil {
				return nil, nil, err
			}
			if len(patterns) == 0 {
				return nil, nil, fmt.Errorf("ssh: config line %d: Host directive missing patterns", lineNo)
			}
			blocks = append(blocks, sshConfigBlock{patterns: patterns})
			current = len(blocks) - 1
			for _, p := range patterns {
				if isWildcardOrNegatedPattern(p) {
					continue
				}
				if !isValidHostAlias(p) {
					continue
				}
				addAlias(p)
			}
		case "match":
			tokens, err := parseConfigArguments(remainder, lineNo)
			if err != nil {
				return nil, nil, err
			}
			if len(tokens) == 0 {
				return nil, nil, fmt.Errorf("ssh: config line %d: Match directive missing criteria", lineNo)
			}
			blocks = append(blocks, sshConfigBlock{isMatch: true})
			current = len(blocks) - 1
		case "proxycommand":
			// ProxyCommand takes the entire remainder of the line (unquoted if wrapped in quotes).
			raw := unquoteOuter(stripInlineCommentPreserveQuoted(strings.TrimSpace(remainder)))
			blocks[current].entries = append(blocks[current].entries, sshConfigDirective{
				keyword:  keyword,
				rawValue: raw,
				line:     lineNo,
			})
		default:
			args, err := parseConfigArguments(remainder, lineNo)
			if err != nil {
				return nil, nil, err
			}
			blocks[current].entries = append(blocks[current].entries, sshConfigDirective{
				keyword:   keyword,
				rawValue:  strings.TrimSpace(remainder),
				arguments: args,
				line:      lineNo,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, fmt.Errorf("ssh: read config: %w", err)
	}
	return blocks, concreteOrder, nil
}

func expandHomePath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("ssh: resolve home directory: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

func canonicalLocalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

func unquoteOuter(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseConfigDirective(line string, lineNo int) (keyword, remainder string, err error) {
	rest := strings.TrimLeft(line, " \t")
	if rest == "" || rest[0] == '#' {
		return "", "", nil
	}
	end := 0
	for end < len(rest) && rest[end] != ' ' && rest[end] != '\t' && rest[end] != '=' {
		c := rest[end]
		isAlphaNum := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlphaNum {
			return "", "", fmt.Errorf("ssh: config line %d: invalid directive syntax", lineNo)
		}
		end++
	}
	if end == 0 {
		return "", "", fmt.Errorf("ssh: config line %d: missing directive keyword", lineNo)
	}
	keyword = strings.ToLower(rest[:end])
	rem := strings.TrimLeft(rest[end:], " \t")
	if strings.HasPrefix(rem, "=") {
		rem = strings.TrimLeft(rem[1:], " \t")
	}
	return keyword, rem, nil
}

func parseConfigArguments(text string, lineNo int) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	var quote byte
	started := false

	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch == '\\' {
			if i+1 < len(text) {
				next := text[i+1]
				if (quote == 0 && (next == '"' || next == '\'' || next == ' ')) || (quote != 0 && next == quote) {
					cur.WriteByte(next)
					i++
					started = true
					continue
				}
			}
			// Preserve literal backslashes (e.g., Windows paths like C:\Users\alice\.ssh\id_ed25519).
			cur.WriteByte(ch)
			started = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			started = true
			continue
		}
		if ch == ' ' || ch == '\t' {
			if started {
				tokens = append(tokens, cur.String())
				cur.Reset()
				started = false
			}
			continue
		}
		if ch == '#' && !started {
			break
		}
		cur.WriteByte(ch)
		started = true
	}
	if quote != 0 {
		return nil, fmt.Errorf("ssh: config line %d: unclosed quote", lineNo)
	}
	if started {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func stripInlineCommentPreserveQuoted(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}

func isWildcardOrNegatedPattern(pattern string) bool {
	return strings.HasPrefix(pattern, "!") ||
		strings.ContainsAny(pattern, "*?[],")
}

func isValidHostAlias(alias string) bool {
	if alias == "" || strings.HasPrefix(alias, "-") || len(alias) > 255 {
		return false
	}
	for _, r := range alias {
		ok := (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == ':'
		if !ok {
			return false
		}
	}
	return true
}

// matchHostPatterns evaluates OpenSSH Host patterns against alias:
// at least one positive pattern must match and no negated (!pattern) may match.
func matchHostPatterns(patterns []string, alias string) bool {
	matchedPositive := false
	lowerAlias := strings.ToLower(alias)
	for _, p := range patterns {
		negated := strings.HasPrefix(p, "!")
		pat := p
		if negated {
			pat = pat[1:]
		}
		ok := wildcardMatch(strings.ToLower(pat), lowerAlias)
		if negated {
			if ok {
				return false
			}
		} else if ok {
			matchedPositive = true
		}
	}
	return matchedPositive
}

func wildcardMatch(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	// path.Match handles '*', '?', and '[...]' cleanly without '/' special casing when absent.
	if !strings.ContainsRune(pattern, '/') && !strings.ContainsRune(value, '/') {
		ok, err := path.Match(pattern, value)
		return err == nil && ok
	}
	return pattern == value
}
