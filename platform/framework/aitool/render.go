package aitool

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// RenderResultJSON projects a persisted tool result for the model. It never
// changes the JSON used by conversation history, confirmations, or audit.
func RenderResultJSON(raw json.RawMessage) (string, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return renderValue(value), nil
	}
	status, _ := object["status"].(string)
	if status == "" { // Older tool results may have no Result envelope.
		return renderValue(value), nil
	}
	return renderResultObject(object), nil
}

// RenderResult renders a direct Action result through the same projection.
func RenderResult(result *Result) (string, error) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return RenderResultJSON(encoded)
}

// RenderValue renders a direct meta-tool response without a Result envelope.
func RenderValue(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return RenderResultJSON(encoded)
}

// RenderModelSearchJSON projects discovery results for the model. Candidates
// carry their input schema so the model can construct arguments without the
// tools being projected natively; handles never leave the server.
func RenderModelSearchJSON(raw json.RawMessage) (string, error) {
	var source struct {
		Status               string      `json:"status"`
		Items                []Candidate `json:"items"`
		NewlyLoadedToolIDs   []string    `json:"newly_loaded_tool_ids"`
		AlreadyLoadedToolIDs []string    `json:"already_loaded_tool_ids"`
		ActivationFailures   []struct {
			ToolID string `json:"tool_id"`
			Reason string `json:"reason"`
		} `json:"activation_failures"`
		Hint          string `json:"hint"`
		Degraded      bool   `json:"degraded"`
		DegradeReason string `json:"degrade_reason"`
	}
	if err := json.Unmarshal(raw, &source); err != nil {
		return RenderResultJSON(raw)
	}
	if source.Status != "" {
		return RenderResultJSON(raw)
	}
	lines := []string{}
	if len(source.Items) > 0 {
		lines = append(lines, "candidates:")
		for _, item := range source.Items {
			line := cell(ModelToolName(item.ID)) + " (" + cell(item.ID) + ") | " + cell(item.Summary) + " | risk=" + cell(item.Risk) + " | side_effect=" + cell(item.SideEffect)
			if len(item.InputSchema) > 0 {
				line += " | input_schema=" + cell(string(item.InputSchema))
			} else if len(item.InputHints) > 0 {
				line += " | input_hints=" + cell(item.InputHints)
			}
			if len(item.Prerequisites) > 0 {
				line += " | prerequisites=" + cell(item.Prerequisites)
			}
			lines = append(lines, line)
		}
	}
	if len(source.NewlyLoadedToolIDs) > 0 {
		lines = append(lines, "newly_loaded_tool_ids: "+strings.Join(source.NewlyLoadedToolIDs, ", "))
	}
	if len(source.Items) > 0 {
		lines = append(lines, "Call any candidate directly by its model tool name; construct arguments from its input_schema.")
	}
	if len(source.AlreadyLoadedToolIDs) > 0 {
		lines = append(lines, "already_loaded_tool_ids: "+strings.Join(source.AlreadyLoadedToolIDs, ", "))
	}
	for _, failure := range source.ActivationFailures {
		lines = append(lines, "activation_failed: "+cell(failure.ToolID)+" "+cell(failure.Reason))
	}
	if source.Degraded {
		lines = append(lines, "search_degraded: "+cell(source.DegradeReason))
	}
	if source.Hint != "" {
		lines = append(lines, "hint: "+cell(source.Hint))
	}
	if len(lines) == 0 {
		return "No matching tools were found or activated.", nil
	}
	return strings.Join(lines, "\n"), nil
}

func RenderModelSearchValue(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return RenderModelSearchJSON(raw)
}

func renderResultObject(result map[string]any) string {
	var lines []string
	status, _ := result["status"].(string)
	if status == ResultStatusCompleted {
		if data, exists := result["data"]; exists && data != nil {
			lines = append(lines, renderValue(data))
		} else if summary, _ := result["summary"].(string); summary != "" {
			lines = append(lines, "summary: "+cell(summary))
		}
	} else if status == ResultStatusFailed {
		category, _ := result["error_category"].(string)
		summary, _ := result["summary"].(string)
		lines = append(lines, strings.TrimSpace("error: "+category+" "+cell(summary)))
		if details, ok := result["error_details"].(map[string]any); ok {
			lines = append(lines, renderObject("", details)...)
		}
	} else {
		lines = append(lines, "status: "+cell(status))
		if data, exists := result["data"]; exists && data != nil {
			lines = append(lines, renderValue(data))
		} else if summary, _ := result["summary"].(string); summary != "" {
			lines = append(lines, "summary: "+cell(summary))
		}
	}
	if refs, ok := result["resource_refs"].([]any); ok && len(refs) > 0 {
		lines = append(lines, "refs: "+renderValue(refs))
	}
	if result["truncated"] == true {
		added := false
		if meta, ok := result["truncation"].(map[string]any); ok {
			if entries, ok := meta["entries"].([]any); ok {
				for _, entry := range entries {
					fact, ok := entry.(map[string]any)
					if !ok {
						continue
					}
					path, _ := fact["path"].(string)
					lines = append(lines, fmt.Sprintf("（结果已截断：%s 省略 %v 项，可缩小查询范围或翻页）", cell(path), fact["omitted_count"]))
					added = true
				}
			}
		}
		if !added {
			lines = append(lines, "（结果已截断，可缩小查询范围或翻页）")
		}
	}
	return strings.Join(lines, "\n")
}

func renderValue(value any) string {
	switch v := value.(type) {
	case map[string]any:
		return strings.Join(renderObject("", v), "\n")
	case []any:
		if len(v) == 0 {
			return "[]"
		}
		if table, ok := renderTable(v); ok {
			return table
		}
		lines := make([]string, len(v))
		for i, item := range v {
			lines[i] = cell(item)
		}
		return strings.Join(lines, ", ")
	default:
		return cell(value)
	}
}

func renderObject(prefix string, value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var lines []string
	for _, key := range keys {
		path := prefix + key
		switch nested := value[key].(type) {
		case map[string]any:
			lines = append(lines, renderObject(path+".", nested)...)
		case []any:
			if table, ok := renderTable(nested); ok {
				lines = append(lines, path+":", table)
			} else {
				lines = append(lines, path+": "+renderValue(nested))
			}
		default:
			lines = append(lines, path+": "+cell(nested))
		}
	}
	return lines
}

func renderTable(items []any) (string, bool) {
	if len(items) == 0 {
		return "", false
	}
	columns := map[string]bool{}
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			return "", false
		}
		for key := range row {
			columns[key] = true
		}
	}
	keys := make([]string, 0, len(columns))
	for key := range columns {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := []string{strings.Join(keys, "\t")}
	for _, item := range items {
		row := item.(map[string]any)
		cells := make([]string, len(keys))
		for i, key := range keys {
			cells[i] = cell(row[key])
		}
		lines = append(lines, strings.Join(cells, "\t"))
	}
	return strings.Join(lines, "\n"), true
}

func cell(value any) string {
	if value == nil {
		return ""
	}
	var raw string
	switch v := value.(type) {
	case string:
		raw = v
	case json.Number:
		raw = string(v)
	default:
		encoded, _ := json.Marshal(v)
		raw = string(encoded)
	}
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(raw)
}
