package sandboxrunner

import (
	"encoding/json"
	"slices"
)

// MatchLabels treats self-declared labels as case-sensitive routing hints.
func MatchLabels(runner OnlineRunner, want []string) bool {
	for _, label := range want {
		if !slices.Contains(runner.Labels, label) {
			return false
		}
	}
	return true
}

// SelectRunner returns the lowest matching ID without reordering the directory.
func SelectRunner(online []OnlineRunner, name string, labels []string) string {
	var id string
	for _, r := range online {
		if r.ID == "" || (id != "" && r.ID >= id) {
			continue
		}
		if MatchLabels(r, labels) && (name == "" || r.Name == name) {
			id = r.ID
		}
	}
	return id
}

// WithLabelLimits adds the item bounds omitted by SchemaFor after "dive".
// Both the tool and the script node validate their JSON against this schema.
func WithLabelLimits(schema json.RawMessage) json.RawMessage {
	var root map[string]any
	if err := json.Unmarshal(schema, &root); err != nil {
		panic(err)
	}
	labels := root["properties"].(map[string]any)["labels"].(map[string]any)
	items := labels["items"].(map[string]any)
	items["minLength"], items["maxLength"] = 1, 64
	raw, _ := json.Marshal(root)
	return raw
}
