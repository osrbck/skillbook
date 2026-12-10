package worklog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// Version is the version of the worklog skill.
const Version = "0.3.0"

// config is ~/.config/worklog/config.json; every key is optional.
type config struct {
	Sources         []string          `json:"sources"`           // adapters to run
	Paths           map[string]string `json:"paths"`             // data locations, {"codex": "/mnt/d/.codex"}
	ExcludeProjects []string          `json:"exclude_projects"`  // globs on a project's path or name
	IdleMinutes     int               `json:"idle_minutes"`      // a longer gap is idle time
	MinBurstMinutes int               `json:"min_burst_minutes"` // credited to an isolated burst of activity
	IssuePattern    string            `json:"issue_pattern"`
	IssueDenylist   []string          `json:"issue_denylist"`
	GitAuthors      []string          `json:"git_authors"` // emails that count as "you"; empty: the repo's user.email
	MaxPrompts      int               `json:"max_prompts"`
	MaxFiles        int               `json:"max_files"`
	MaxCommands     int               `json:"max_commands"`
	PromptChars     int               `json:"prompt_chars"`

	issues *regexp.Regexp
	fault  string
}

const defaultIssuePattern = `\b[A-Z][A-Z0-9]{1,9}-\d{1,6}\b`

// notable are the commands worth reporting; everything else is exploration noise.
var notable = regexp.MustCompile(`\bgit\s+(commit|push|merge|rebase|tag|cherry-pick|revert)\b|` +
	`\b(npm|pnpm|yarn|bun)\s+(run\s+)?(test|build|lint|e2e|deploy|migrate)|` +
	`\b(go\s+(test|build)|cargo\s+(test|build)|pytest|vitest|jest|playwright\s+test|` +
	`make\s+\w+|docker\s+(build|compose)|kubectl\s+apply|terraform\s+apply|` +
	`prisma\s+migrate|goose\s+up|alembic\s+upgrade|ng\s+(build|test)|next\s+build)\b`)

func defaults() config {
	return config{
		Sources:         []string{"claude", "codex", "agy", "kiro", "opencode"},
		Paths:           map[string]string{},
		IdleMinutes:     30,
		MinBurstMinutes: 5,
		IssuePattern:    defaultIssuePattern,
		IssueDenylist: []string{"UTF", "SHA", "ISO", "RFC", "HTTP", "TLS", "SSL", "AES", "RSA", "UUID", "ES",
			"PEP", "CVE", "GPT", "WIN", "X86", "ARM", "LTS", "COVID"},
		MaxPrompts:  8,
		MaxFiles:    30,
		MaxCommands: 8,
		PromptChars: 280,
	}
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

func configPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(homeDir(), ".config")
	}
	return filepath.Join(base, "worklog", "config.json")
}

func loadConfig() config {
	cfg := defaults()
	path := configPath()
	if data, err := os.ReadFile(path); err == nil {
		user := defaults()
		if err := json.Unmarshal(data, &user); err != nil {
			cfg.fault = path + ": " + err.Error()
		} else {
			cfg = user
		}
	}
	issues, err := regexp.Compile(cfg.IssuePattern)
	if err != nil {
		cfg.fault = path + ": issue_pattern: " + err.Error()
		issues = regexp.MustCompile(defaultIssuePattern)
	}
	cfg.issues = issues
	return cfg
}
