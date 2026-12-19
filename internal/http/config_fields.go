package http

// ConfigFieldsProvider contributes fields to GET /api/config. The handler
// merges the fields of every provider in RouterOptions.ConfigFields flat into
// its response, after the built-in fields, on every request, so a provider
// backed by a runtime setting reports its current value. A feature exposes its
// configuration to the frontend by registering a provider in the composition
// root instead of adding a field here.
//
// Field names are camelCase and must not repeat a built-in name or another
// provider's name; TestConfigFields_NamesAreUniqueAcrossBuiltInsAndProviders
// (internal/wiki/auth) pins this for the registered providers; a clash that
// slips through keeps the existing value and is logged once.
type ConfigFieldsProvider interface {
	// ConfigFields returns the fields to merge, keyed by their JSON name.
	ConfigFields() map[string]any
}
