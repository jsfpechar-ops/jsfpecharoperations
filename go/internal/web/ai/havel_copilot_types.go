package ai

import "sort"

// HavelField is one editable input rendered inside a Havel Copilot Action Plan Card.
type HavelField struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Type  string `json:"type"`
	Value string `json:"value"`
	Min   int    `json:"min,omitempty"`
	Max   int    `json:"max,omitempty"`
}

var havelGuideOrder = func() []string {
	m := havelGuideStrings("en")
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}()

func havelGuideText(lang, key string) string {
	return havelGuideStrings(lang)[key]
}
