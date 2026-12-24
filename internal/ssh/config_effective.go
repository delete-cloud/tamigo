package ssh

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
)

// Evaluate only criteria that can be resolved offline. In particular, never
// run "ssh -G" on untrusted config: even that would execute Match exec.
type matchCriterion struct {
	name     string
	negate   bool
	patterns []string
}

func parseMatchCriteria(args []string) ([]matchCriterion, error) {
	if len(args) == 1 && strings.EqualFold(args[0], "all") {
		return []matchCriterion{{name: "all"}}, nil
	}
	var out []matchCriterion
	var unsupported error
	for len(args) > 0 {
		name, negate := strings.CutPrefix(strings.ToLower(args[0]), "!")
		switch name {
		case "host", "originalhost", "user", "localuser":
		case "final", "canonical", "all":
			unsupported = errors.New("unsupported Match condition; dynamic rules were not applied")
			args = args[1:]
			continue
		case "exec", "localnetwork", "tagged", "command":
			unsupported = errors.New("unsupported Match condition; dynamic rules were not applied")
			if len(args) < 2 {
				return out, unsupported
			}
			args = args[2:]
			continue
		default:
			return out, errors.New("unsupported Match condition (only host, originalhost, user, localuser and all are supported)")
		}
		if len(args) < 2 {
			return out, errors.New("Match condition missing pattern")
		}
		patterns := strings.Split(args[1], ",")
		for _, p := range patterns {
			if p == "" || p == "!" {
				return out, errors.New("invalid Match pattern")
			}
		}
		out = append(out, matchCriterion{name, negate, patterns})
		args = args[2:]
	}
	return out, unsupported
}

func (b sshConfigBlock) unconditional() bool {
	return b.unsupportedMatch == nil && (len(b.patterns) == 1 && b.patterns[0] == "*" || len(b.match) == 1 && b.match[0].name == "all")
}

func (b sshConfigBlock) applies(alias, host, user string) bool {
	if len(b.match) == 0 && b.unsupportedMatch == nil {
		return matchHostPatterns(b.patterns, alias)
	}
	if host == "" {
		host = alias
	}
	for _, test := range b.match {
		value, fold := alias, true
		switch test.name {
		case "all":
			return true
		case "host":
			value = host
		case "user", "localuser":
			value, fold = user, false
			if value == "" || test.name == "localuser" {
				value = configLocalUser()
			}
		}
		if matchPatterns(test.patterns, value, fold) == test.negate {
			return false
		}
	}
	return true
}

// Translate ProxyJump into Tamigo's existing ProxyCommand transport. Every
// interpolated token must be safe as both a shell word and an ssh argument.
func jumpProxyCommand(args []string) (string, error) {
	invalid := errors.New("invalid ProxyJump (expected [user@]host[:port], up to 32 hops)")
	if len(args) != 1 {
		return "", invalid
	}
	if strings.EqualFold(args[0], "none") {
		return "", nil
	}
	jumps := strings.Split(args[0], ",")
	if len(jumps) > 32 {
		return "", invalid
	}
	var host, user, port string
	for _, jump := range jumps {
		host, user, port = jump, "", ""
		if u, h, ok := strings.Cut(jump, "@"); ok {
			if !isValidHostAlias(u) || strings.Contains(u, ":") {
				return "", invalid
			}
			host, user = h, u
		}
		if strings.HasPrefix(host, "[") {
			addr, rest, ok := strings.Cut(host[1:], "]")
			if !ok || !strings.Contains(addr, ":") || net.ParseIP(addr) == nil {
				return "", invalid
			}
			host = addr
			if rest != "" {
				if !strings.HasPrefix(rest, ":") || len(rest) == 1 {
					return "", invalid
				}
				port = rest[1:]
			}
		} else {
			var hasPort bool
			host, port, hasPort = strings.Cut(host, ":")
			if !isValidHostAlias(host) || (hasPort && port == "") {
				return "", invalid
			}
		}
		if port != "" {
			n, err := strconv.ParseUint(port, 10, 16)
			if err != nil || n == 0 {
				return "", invalid
			}
		}
	}
	cmd := "ssh -W \"[%h]:%p\""
	if len(jumps) > 1 {
		cmd += " -J \"" + strings.Join(jumps[:len(jumps)-1], ",") + "\""
	}
	if user != "" {
		cmd += " -l " + user
	}
	if port != "" {
		cmd += " -p " + port
	}
	return cmd + " -- " + host, nil
}

func configLocalUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return os.Getenv("USERNAME")
}

// Expand tokens once: a '%' in an already-substituted value is literal.
func expandIdentityFile(file, alias, host, user, port string) (string, error) {
	var expanded strings.Builder
	invalid := errors.New("unsupported or unresolved IdentityFile token")
	for i := 0; i < len(file); i++ {
		if file[i] != '%' {
			expanded.WriteByte(file[i])
			continue
		}
		i++
		if i >= len(file) {
			return "", invalid
		}
		var value string
		switch file[i] {
		case '%':
			value = "%"
		case 'h':
			value = host
		case 'n':
			value = alias
		case 'p':
			value = port
		case 'r':
			value = user
		case 'u':
			value = configLocalUser()
		case 'd':
			value, _ = os.UserHomeDir()
		default:
			return "", invalid
		}
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return "", invalid
		}
		expanded.WriteString(value)
	}
	return expanded.String(), nil
}
