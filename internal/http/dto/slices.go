package dto

// NonNil returns s, or an empty slice when s is nil, so a response sends []
// instead of null for an empty list (ADR-0014: mappers normalize nil slices).
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
