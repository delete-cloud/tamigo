package ssh

import (
	"bufio"
	"fmt"
	"io"
	"path"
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

	blocks, concreteOrder, err := scanSSHConfig(r)
	if err != nil {
		return nil, err
	}

	machines := make([]domain.Machine, 0, len(concreteOrder))
	for _, alias := range concreteOrder {
		var (
			hostName      string
			portStr       string
			user          string
			proxyCmd      string
			identityAgent string
			identityFiles []string
			seenFiles     = make(map[string]struct{})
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
					if proxyCmd == "" {
						v := strings.TrimSpace(d.rawValue)
						if v != "" && !strings.EqualFold(v, "none") {
							proxyCmd = v
						}
					}
				case "identityagent":
					if identityAgent == "" && len(d.arguments) > 0 {
						v := d.arguments[0]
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

func scanSSHConfig(r io.Reader) ([]sshConfigBlock, []string, error) {
	scanner := bufio.NewScanner(r)
	// Allow lines up to 32 KiB matching OpenSSHConfigScanner.
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)

	// Directives before any Host/Match line apply to all hosts (OpenSSH default).
	blocks := []sshConfigBlock{{patterns: []string{"*"}}}
	current := 0
	var concreteOrder []string
	seenAliases := make(map[string]struct{})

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
				key := strings.ToLower(p)
				if _, exists := seenAliases[key]; !exists {
					seenAliases[key] = struct{}{}
					concreteOrder = append(concreteOrder, p)
				}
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
			raw := stripInlineCommentPreserveQuoted(strings.TrimSpace(remainder))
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
			if i+1 >= len(text) {
				return nil, fmt.Errorf("ssh: config line %d: trailing backslash", lineNo)
			}
			next := text[i+1]
			if next != '\\' && next != '"' && next != '\'' && !(quote == 0 && next == ' ') {
				return nil, fmt.Errorf("ssh: config line %d: unsupported escape \\%c", lineNo, next)
			}
			cur.WriteByte(next)
			i++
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
