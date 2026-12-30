package recipe

import (
	"bytes"
	"encoding/json"
	"strings"
)

// RawMessage can already contain HTML escapes from the editor. Consume
// escaped backslashes in pairs so literal text like \\u003c survives.
var recipeOperators = strings.NewReplacer(`\\`, `\\`, `\u003c`, "<", `\u003e`, ">", `\u0026`, "&")

// Marshal keeps recipe source and resolved values free of HTML expansion.
func Marshal(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return data, err
	}
	return unescapeOperators(data), nil
}

func unescapeOperators(data []byte) []byte {
	if !bytes.Contains(data, []byte(`\u00`)) {
		return data
	}
	return []byte(recipeOperators.Replace(string(data)))
}

// Format includes the final newline in the size of both drafts and saved files.
func Format(v any) (string, error) {
	data, err := Marshal(v)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return "", err
	}
	out.WriteByte('\n')
	return out.String(), nil
}
