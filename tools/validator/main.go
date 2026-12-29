// Command validator is a small hermetic build-time validator used by
// lazel_image(). It rejects obvious secrets in embedded agent defaults and
// descriptor metadata, and writes deterministic OCI labels on success.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

type labelFlags []string

func (l *labelFlags) String() string { return strings.Join(*l, ",") }

func (l *labelFlags) Set(value string) error {
	if value == "" {
		return fmt.Errorf("empty label")
	}
	*l = append(*l, value)
	return nil
}

// Finding describes a secret-like value without printing the value itself.
type Finding struct {
	File   string
	Line   int
	Reason string
}

func (f Finding) String() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", f.File, f.Line, f.Reason)
	}
	return fmt.Sprintf("%s: %s", f.File, f.Reason)
}

var (
	// Generic YAML/JSON-ish assignment; the key is checked separately so
	// metadata fields like secret_name or token_limit are not false positives.
	assignmentRe    = regexp.MustCompile(`["']?([A-Za-z0-9_.-]{1,128})["']?\s*[:=]\s*("[^"]*"|'[^']*'|[^,\s#{}]+)`)
	secretKeyTermRe = regexp.MustCompile(`(?i)(?:^|[_.-])(?:[a-z0-9]+[_.-])*(?:secret|secrets|token|password|passwd|pwd|api[_-]?key|apikey|access[_-]?key|private[_-]?key|credential|credentials|authorization|bearer)$`)
	urlCredentialRe = regexp.MustCompile(`(?i)://[^/\s:@]+:[^/\s@]+@`)
	highConfidenceRes  = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"private key block", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
		{"OpenAI-style secret key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`)},
		{"GitHub token", regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`)},
		{"AWS access key id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
		{"Slack token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
		{"bearer token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]{16,}=*`)},
		{"JWT", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	}
)

func isPlaceholder(value string) bool {
	v := strings.TrimSpace(value)
	v = strings.Trim(v, `"'`)
	v = strings.TrimSpace(v)
	if v == "" || v == "~" {
		return true
	}
	switch strings.ToLower(v) {
	case "null", "none", "false", "[]", "{}":
		return true
	}
	return false
}

func isSecretKey(key string) bool {
	return secretKeyTermRe.MatchString(key)
}

func checkLabel(raw string) []Finding {
	var findings []Finding
	idx := strings.IndexByte(raw, '=')
	if idx <= 0 {
		return []Finding{{File: "labels", Reason: "invalid label: want key=value"}}
	}
	key := raw[:idx]
	value := raw[idx+1:]
	if strings.ContainsAny(key, "\r\n") {
		findings = append(findings, Finding{File: "labels", Reason: "label key contains newline"})
	}
	if strings.TrimSpace(key) == "" {
		findings = append(findings, Finding{File: "labels", Reason: "label key is empty"})
	}
	if strings.ContainsAny(value, "\r\n") {
		findings = append(findings, Finding{File: "labels", Reason: fmt.Sprintf("label %q value contains newline", key)})
	}
	if isSecretKey(key) && !isPlaceholder(value) {
		findings = append(findings, Finding{File: "labels", Reason: fmt.Sprintf("label %q looks secret-like and must be empty", key)})
	}
	for _, p := range highConfidenceRes {
		if p.re.MatchString(value) {
			findings = append(findings, Finding{File: "labels", Reason: fmt.Sprintf("label %q contains %s", key, p.name)})
		}
	}
	if urlCredentialRe.MatchString(value) {
		findings = append(findings, Finding{File: "labels", Reason: fmt.Sprintf("label %q contains URL credentials", key)})
	}
	return findings
}

func checkLine(file string, lineNo int, line string) []Finding {
	var findings []Finding

	for _, match := range assignmentRe.FindAllStringSubmatch(line, -1) {
		key := match[1]
		value := match[2]
		if !isSecretKey(key) || isPlaceholder(value) {
			continue
		}
		findings = append(findings, Finding{
			File:   file,
			Line:   lineNo,
			Reason: fmt.Sprintf("non-empty secret-like field %q", key),
		})
	}

	for _, p := range highConfidenceRes {
		if p.re.MatchString(line) {
			findings = append(findings, Finding{
				File:   file,
				Line:   lineNo,
				Reason: "contains " + p.name,
			})
		}
	}

	if urlCredentialRe.MatchString(line) {
		findings = append(findings, Finding{
			File:   file,
			Line:   lineNo,
			Reason: "contains URL credentials",
		})
	}

	return findings
}

func validateFile(path string) ([]Finding, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var findings []Finding
	scanner := bufio.NewScanner(f)
	// Allow large generated descriptor/instruction lines.
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		findings = append(findings, checkLine(path, lineNo, scanner.Text())...)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return findings, nil
}

func renderLabels(labels []string) (string, error) {
	parsed := make(map[string]string, len(labels))
	for _, raw := range labels {
		idx := strings.IndexByte(raw, '=')
		if idx <= 0 {
			return "", fmt.Errorf("invalid label %q: want key=value", raw)
		}
		key := raw[:idx]
		value := raw[idx+1:]
		if _, exists := parsed[key]; exists {
			return "", fmt.Errorf("duplicate label %q", key)
		}
		parsed[key] = value
	}
	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(parsed[k])
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func run(args []string, stderr *os.File) int {
	fs := flag.NewFlagSet("validator", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "path to write OCI labels file")
	var labels labelFlags
	fs.Var(&labels, "label", "OCI label in key=value form (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var findings []Finding
	for _, raw := range labels {
		findings = append(findings, checkLabel(raw)...)
	}
	for _, path := range fs.Args() {
		fileFindings, err := validateFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "validator: %v\n", err)
			return 2
		}
		findings = append(findings, fileFindings...)
	}

	if len(findings) > 0 {
		for _, f := range findings {
			fmt.Fprintf(stderr, "secret validation failed: %s\n", f)
		}
		return 1
	}

	if *out != "" {
		content, err := renderLabels(labels)
		if err != nil {
			fmt.Fprintf(stderr, "validator: %v\n", err)
			return 2
		}
		if err := os.WriteFile(*out, []byte(content), 0o644); err != nil {
			fmt.Fprintf(stderr, "validator: write %s: %v\n", *out, err)
			return 2
		}
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}
