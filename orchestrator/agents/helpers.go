package agents

import "github.com/laundryos/orchestrator/domain"

// ok returns a successful AgentOutput.
func ok(result map[string]any) domain.AgentOutput {
	return domain.AgentOutput{Success: true, Result: result}
}

// fail returns a failed AgentOutput.
func fail(code, msg string) domain.AgentOutput {
	return domain.AgentOutput{Success: false, ErrorCode: code, ErrorMsg: msg}
}

// toMapSlice safely converts []any to []map[string]any.
func toMapSlice(raw []any) []map[string]any {
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// str safely extracts a string from a map.
func str(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

// f64 safely extracts a float64 from a map.
func f64(m map[string]any, key string) float64 {
	v, _ := m[key].(float64)
	return v
}
