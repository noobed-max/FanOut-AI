package handler

// dedup removes duplicate IDs while preserving insertion order.
// Called on the merged result of personal + celebrity + global feeds.
func dedup(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// TestDedup exposes dedup for testing from the external test package.
var TestDedup = dedup
