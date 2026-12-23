package core

import (
	"encoding/json"
	"strings"
)

// Kinds of LogItem.
const (
	LogText        = "text"         // what Claude said
	LogTool        = "tool"         // a tool it used
	LogToolError   = "tool_error"   // a tool that failed
	LogResult      = "result"       // the answer of a turn
	LogResultError = "result_error" // why a turn failed
)

// LogItem is one thing worth showing from a turn's event log. The text comes
// from another machine as it was written.
type LogItem struct {
	Kind string
	Name string // of the tool
	Text string
}

// ReadEvent picks out of a stream-json line what is worth showing to a person.
func ReadEvent(line []byte) []LogItem {
	var e struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	if json.Unmarshal(line, &e) != nil {
		return nil
	}
	if e.Type == "result" {
		kind := LogResult
		if e.IsError {
			kind = LogResultError
		}
		return []LogItem{{Kind: kind, Text: e.Result}}
	}
	if e.Type != "assistant" && e.Type != "user" {
		return nil
	}
	var blocks []struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Name    string          `json:"name"`
		Input   map[string]any  `json:"input"`
		Content json.RawMessage `json:"content"`
		IsError bool            `json:"is_error"`
	}
	if json.Unmarshal(e.Message.Content, &blocks) != nil {
		return nil // the prompt itself, already shown
	}
	var out []LogItem
	for _, b := range blocks {
		switch {
		case b.Type == "text" && e.Type == "assistant":
			out = append(out, LogItem{Kind: LogText, Text: b.Text})
		case b.Type == "tool_use":
			out = append(out, LogItem{Kind: LogTool, Name: b.Name, Text: toolSubject(b.Input)})
		case b.Type == "tool_result" && b.IsError:
			out = append(out, LogItem{Kind: LogToolError, Text: strings.Trim(string(b.Content), `"`)})
		}
	}
	return out
}

func toolSubject(input map[string]any) string {
	for _, k := range []string{"command", "file_path", "path", "url", "pattern", "description"} {
		if v, ok := input[k].(string); ok {
			return v
		}
	}
	return ""
}
