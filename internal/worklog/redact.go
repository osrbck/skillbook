package worklog

import (
	"regexp"
	"strings"
)

// Secret masking and text cleanup, applied to everything that leaves the collector.

var (
	secrets = []*regexp.Regexp{
		regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\b(sk|rk|pk)-[A-Za-z0-9_\-]{16,}`), // OpenAI, Anthropic, Stripe style
		regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{16,}`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`), // GitHub
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{16,}`),                                        // GitLab
		regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9\-]{10,}`),                                   // Slack
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),                                               // AWS access key id
		regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}`),                                          // Google API key
		regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`), // JWT
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-]{16,}`),
	}
	urlLogin = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)[^\s:/@]+:[^\s@/]+@`)
	// NAME=value where the name says it is a secret; the value may be quoted
	assigned = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:PASSWORD|PASSWD|SECRET|TOKEN|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|CLIENT_?SECRET)[A-Z0-9_]*)` +
		`(\s*[:=]\s*)(?:'[^\s'"]{4,}'|"[^\s'"]{4,}"|[^\s'"]{4,})`)
	openTag = regexp.MustCompile(`<([a-z_\-]+)>`)
	// blocks a tool puts into a "user" message; they are context, not a request
	injected = map[string]bool{"system-reminder": true, "environment_context": true, "session_context": true,
		"user_instructions": true, "local-command-stdout": true, "local-command-stderr": true}
)

func redact(text string) string {
	for _, p := range secrets {
		text = p.ReplaceAllString(text, "[REDACTED]")
	}
	text = urlLogin.ReplaceAllString(text, "${1}[REDACTED]@")
	return assigned.ReplaceAllString(text, "${1}${2}[REDACTED]")
}

// dropBlocks replaces every <tag>…</tag> block whose tag `which` accepts.
func dropBlocks(text, with string, which func(tag string) bool) string {
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		m := openTag.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		open, afterOpen, tag := pos+m[0], pos+m[1], text[pos+m[2]:pos+m[3]]
		closing := "</" + tag + ">"
		end := strings.Index(text[afterOpen:], closing)
		if end < 0 || !which(tag) {
			out.WriteString(text[pos : open+1])
			pos = open + 1
			continue
		}
		out.WriteString(text[pos:open])
		out.WriteString(with)
		pos = afterOpen + end + len(closing)
	}
	out.WriteString(text[pos:])
	return out.String()
}

// cleanPrompt strips injected context blocks, collapses whitespace, masks secrets and cuts the
// text to limit characters.
func cleanPrompt(text string, limit int) string {
	text = dropBlocks(text, " ", func(tag string) bool { return injected[tag] })
	text = redact(strings.Join(strings.Fields(text), " "))
	if r := []rune(text); len(r) > limit {
		text = strings.TrimRight(string(r[:limit-1]), " \t\r\n") + "…"
	}
	return text
}

// looksInjected: a "user" message that holds nothing but machine-written context.
func looksInjected(text string) bool {
	return strings.TrimSpace(dropBlocks(text, "", func(string) bool { return true })) == ""
}
