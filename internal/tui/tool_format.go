package tui

import (
	"encoding/json"
	"strings"
	"unicode"

	"omniharness/internal/event"
)

// toolCallLabel is how a tool call reads in the transcript: the familiar
// short name with its argument, e.g. "Bash(npm test)" or "Read(README.md)".
func toolCallLabel(d event.ToolRequestedData) string {
	arg := strings.TrimSpace(d.Command)
	if arg == "" {
		arg = strings.TrimSpace(d.Path)
	}
	if arg == "" && strings.TrimSpace(d.Input) != "" {
		var params map[string]any
		if err := json.Unmarshal([]byte(d.Input), &params); err == nil {
			for _, k := range []string{"command", "cmd", "file_path", "path", "pattern", "query", "url", "prompt"} {
				if v, ok := params[k]; ok {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						arg = s
						break
					}
				}
			}
		} else {
			arg = d.Input
		}
	}
	arg = strings.Join(strings.Fields(arg), " ")
	name := toolDisplayName(d.Tool)
	if arg == "" {
		return name + "()"
	}
	return name + "(" + arg + ")"
}

// toolDisplayName maps a raw tool name to the short capitalised name the
// transcript shows.
func toolDisplayName(tool string) string {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "shell", "bash", "run_command":
		return "Bash"
	case "read_file", "read":
		return "Read"
	case "write_file", "write":
		return "Write"
	case "edit_file", "edit":
		return "Edit"
	case "list_dir", "list":
		return "List"
	case "find_files", "glob":
		return "Glob"
	case "search", "grep":
		return "Grep"
	case "git":
		return "Git"
	case "process_list":
		return "PS"
	case "process_kill", "kill":
		return "Kill"
	}
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return "Tool"
	}
	runes := []rune(tool)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// toolOutputLines counts the result lines of a finished tool call after
// normalising line endings and trailing blank lines.
func toolOutputLines(t *toolRow) int {
	if t == nil {
		return 0
	}
	res := t.Output
	if t.Status == "failed" && t.Err != "" {
		res = t.Err
	}
	res = strings.ReplaceAll(res, "\r\n", "\n")
	res = strings.ReplaceAll(res, "\r", "")
	res = strings.TrimRight(res, "\n")
	if res == "" {
		return 0
	}
	return len(strings.Split(res, "\n"))
}
