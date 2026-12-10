package worklog

import (
	"strings"
	"time"
)

// session is what every adapter turns a tool's own records into.
type session struct {
	tool      string // claude, codex, agy, kiro, opencode
	id        string
	cwd       string // the folder the session ran in
	title     string
	branch    string
	prompts   []string    // the user's own requests, in order
	files     []string    // edited, created or deleted
	commands  []string    // shell commands run
	events    []time.Time // moments of activity
	lastReply string      // the agent's last message in range
	parent    string      // set for a subagent or workflow thread
	agent     string      // its role or name
	subtasks  []string    // names of the child threads folded in
	subagents int
}

func has(list []string, item string) bool {
	for _, i := range list {
		if i == item {
			return true
		}
	}
	return false
}

func (s *session) addFile(path string) {
	if path != "" && !has(s.files, path) {
		s.files = append(s.files, path)
	}
}

func (s *session) addPrompt(text string) {
	if text != "" && (len(s.prompts) == 0 || s.prompts[len(s.prompts)-1] != text) {
		s.prompts = append(s.prompts, text)
	}
}

func (s *session) addSubtask(name string) {
	if name != "" && !has(s.subtasks, name) {
		s.subtasks = append(s.subtasks, name)
	}
}

func (s *session) addCommand(cmd string) {
	if cmd = strings.Join(strings.Fields(cmd), " "); cmd != "" && !has(s.commands, cmd) {
		s.commands = append(s.commands, cmd)
	}
}

// dropEvent takes back the last event: the call of this skill itself is not work.
func (s *session) dropEvent() { s.events = s.events[:len(s.events)-1] }

func (s *session) start() time.Time {
	first := s.events[0]
	for _, e := range s.events {
		if e.Before(first) {
			first = e
		}
	}
	return first
}

func (s *session) end() time.Time {
	last := s.events[0]
	for _, e := range s.events {
		if e.After(last) {
			last = e
		}
	}
	return last
}

func (s *session) hasWork() bool { return len(s.prompts) > 0 || len(s.files) > 0 }
