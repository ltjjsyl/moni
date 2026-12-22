package sshconfig

import (
	"bufio"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ltjjsyl/moni/internal/model"
)

const maxIncludeDepth = 8

type hostBlock struct {
	patterns       []string
	sourceFile     string
	hostname       string
	port           int
	username       string
	identityFiles  []string
	proxyJump      string
	connectTimeout int
}

// Discover parses an OpenSSH client config file (handling Include globs, Host wildcard
// inheritance with first-match-wins semantics, and ~ expansion) and returns concrete
// candidate hosts suitable for H1 one-click import.
func Discover(configPath string, existingAliases map[string]bool) ([]model.SSHConfigCandidate, error) {
	resolvedPath := expandHome(configPath)
	if resolvedPath == "" {
		home, _ := os.UserHomeDir()
		resolvedPath = filepath.Join(home, ".ssh", "config")
	}
	if _, err := os.Stat(resolvedPath); err != nil {
		if os.IsNotExist(err) {
			return []model.SSHConfigCandidate{}, nil
		}
		return nil, err
	}

	visited := make(map[string]bool)
	blocks, err := parseFile(resolvedPath, 0, visited)
	if err != nil {
		return nil, err
	}

	// Collect concrete (non-wildcard, non-negated) host aliases in order of first appearance.
	seenAlias := make(map[string]bool)
	var concreteAliases []struct {
		alias      string
		sourceFile string
	}
	for _, b := range blocks {
		for _, p := range b.patterns {
			if p == "" || strings.HasPrefix(p, "!") || containsWildcard(p) {
				continue
			}
			if !seenAlias[p] {
				seenAlias[p] = true
				concreteAliases = append(concreteAliases, struct {
					alias      string
					sourceFile string
				}{alias: p, sourceFile: b.sourceFile})
			}
		}
	}

	defaultUser := currentUsername()
	candidates := make([]model.SSHConfigCandidate, 0, len(concreteAliases))
	for _, entry := range concreteAliases {
		cand := resolveAlias(entry.alias, entry.sourceFile, blocks, defaultUser)
		if existingAliases != nil && existingAliases[cand.Alias] {
			cand.AlreadyImported = true
		}
		candidates = append(candidates, cand)
	}
	return candidates, nil
}

func resolveAlias(alias, sourceFile string, blocks []hostBlock, defaultUser string) model.SSHConfigCandidate {
	cand := model.SSHConfigCandidate{
		Alias:      alias,
		SourceFile: sourceFile,
	}
	var idFiles []string
	seenID := make(map[string]bool)

	for _, b := range blocks {
		if !matchesHostPatterns(alias, b.patterns) {
			continue
		}
		// OpenSSH rule: first obtained value wins for scalar options; IdentityFile accumulates.
		if cand.Hostname == "" && b.hostname != "" {
			cand.Hostname = b.hostname
		}
		if cand.Port == 0 && b.port > 0 {
			cand.Port = b.port
		}
		if cand.Username == "" && b.username != "" {
			cand.Username = b.username
		}
		if cand.ProxyJump == "" && b.proxyJump != "" {
			cand.ProxyJump = b.proxyJump
		}
		if cand.ConnectTimeout == 0 && b.connectTimeout > 0 {
			cand.ConnectTimeout = b.connectTimeout
		}
		for _, f := range b.identityFiles {
			exp := expandHome(f)
			if exp != "" && !seenID[exp] {
				seenID[exp] = true
				idFiles = append(idFiles, exp)
			}
		}
	}

	if cand.Hostname == "" {
		cand.Hostname = alias
	} else {
		cand.Hostname = strings.ReplaceAll(cand.Hostname, "%h", alias)
		cand.Hostname = strings.ReplaceAll(cand.Hostname, "%n", alias)
	}
	if cand.Port == 0 {
		cand.Port = 22
	}
	if cand.Username == "" {
		cand.Username = defaultUser
	}
	if len(idFiles) > 0 {
		cand.IdentityFile = idFiles[0]
		cand.IdentityFiles = idFiles
	}
	return cand
}

func parseFile(path string, depth int, visited map[string]bool) ([]hostBlock, error) {
	if depth > maxIncludeDepth {
		return nil, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	if visited[absPath] {
		return nil, nil
	}
	visited[absPath] = true
	defer delete(visited, absPath)

	f, err := os.Open(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	baseDir := filepath.Dir(absPath)
	var blocks []hostBlock
	var current *hostBlock
	inMatchBlock := false

	flushCurrent := func() {
		if current != nil {
			blocks = append(blocks, *current)
			current = nil
		}
	}

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := stripComment(strings.TrimSpace(scanner.Text()))
		if line == "" {
			continue
		}
		key, val := splitDirective(line)
		if key == "" {
			continue
		}
		lk := strings.ToLower(key)

		if lk == "include" {
			flushCurrent()
			inMatchBlock = false
			for _, pat := range splitFields(val) {
				matches := expandIncludePattern(pat, baseDir)
				sort.Strings(matches)
				for _, m := range matches {
					sub, err := parseFile(m, depth+1, visited)
					if err == nil && len(sub) > 0 {
						blocks = append(blocks, sub...)
					}
				}
			}
			continue
		}

		if lk == "host" {
			flushCurrent()
			inMatchBlock = false
			pats := splitFields(val)
			if len(pats) > 0 {
				current = &hostBlock{
					patterns:   pats,
					sourceFile: absPath,
				}
			}
			continue
		}

		if lk == "match" {
			flushCurrent()
			inMatchBlock = true
			continue
		}

		if inMatchBlock {
			continue
		}
		if current == nil {
			// Directives before first Host apply to all hosts ("*").
			current = &hostBlock{
				patterns:   []string{"*"},
				sourceFile: absPath,
			}
		}

		v := unquote(val)
		switch lk {
		case "hostname":
			if current.hostname == "" {
				current.hostname = v
			}
		case "port":
			if current.port == 0 {
				if p, err := strconv.Atoi(v); err == nil && p >= 1 && p <= 65535 {
					current.port = p
				}
			}
		case "user":
			if current.username == "" {
				current.username = v
			}
		case "identityfile":
			if v != "" {
				current.identityFiles = append(current.identityFiles, v)
			}
		case "proxyjump":
			if current.proxyJump == "" && strings.ToLower(v) != "none" {
				current.proxyJump = v
			}
		case "connecttimeout":
			if current.connectTimeout == 0 {
				if sec, err := strconv.Atoi(v); err == nil && sec > 0 {
					current.connectTimeout = sec
				}
			}
		}
	}
	flushCurrent()
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return blocks, nil
}

func expandIncludePattern(pattern, baseDir string) []string {
	p := expandHome(unquote(pattern))
	if !filepath.IsAbs(p) {
		// Try relative to current config file's directory first (matches ~/.ssh/config.d/*),
		// then fallback to ~/.ssh/.
		candidate := filepath.Join(baseDir, p)
		matches, _ := filepath.Glob(candidate)
		if len(matches) > 0 {
			return matches
		}
		if home, err := os.UserHomeDir(); err == nil {
			matches, _ = filepath.Glob(filepath.Join(home, ".ssh", p))
			return matches
		}
		return nil
	}
	matches, _ := filepath.Glob(p)
	return matches
}

func matchesHostPatterns(alias string, patterns []string) bool {
	matched := false
	for _, pat := range patterns {
		if strings.HasPrefix(pat, "!") {
			neg := strings.TrimPrefix(pat, "!")
			if wildcardMatch(neg, alias) {
				return false
			}
			continue
		}
		if wildcardMatch(pat, alias) {
			matched = true
		}
	}
	return matched
}

func containsWildcard(s string) bool {
	return strings.ContainsAny(s, "*?")
}

// wildcardMatch matches OpenSSH '*' and '?' patterns against s.
func wildcardMatch(pattern, s string) bool {
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0
	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func stripComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '"' {
			inQuote = !inQuote
		} else if c == '#' && !inQuote {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func splitDirective(line string) (string, string) {
	// OpenSSH allows either whitespace or '=' between keyword and argument.
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' || line[i] == '\t' || line[i] == '=' {
			key := strings.TrimSpace(line[:i])
			rest := strings.TrimSpace(line[i+1:])
			rest = strings.TrimLeft(rest, "= \t")
			return key, strings.TrimSpace(rest)
		}
	}
	return line, ""
}

func splitFields(val string) []string {
	var fields []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if (c == ' ' || c == '\t') && !inQuote {
			if cur.Len() > 0 {
				fields = append(fields, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		fields = append(fields, cur.String())
	}
	return fields
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

func expandHome(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func currentUsername() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	if env := os.Getenv("USER"); env != "" {
		return env
	}
	return "root"
}
