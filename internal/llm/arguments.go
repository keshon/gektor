package llm

import "encoding/json"

// NormalizeArguments unwraps the JSON-string form some backends use for tool
// arguments. Object-form and invalid bytes pass through for the tool's own
// validation to report.
func NormalizeArguments(raw json.RawMessage) json.RawMessage {
	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return json.RawMessage(asString)
	}
	return raw
}
