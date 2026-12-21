package test_utils

import (
	"reflect"
	"slices"
	"testing"
)

// The API models have few embedded or skipped fields, so the walk's handling
// of them is pinned on a sample type.
func TestJSONFields_FollowsEncodingJSON(t *testing.T) {
	type inner struct {
		A string `json:"a"`
		B string `json:"b,omitempty"`
	}
	type named struct {
		C string `json:"c"`
	}
	type sample struct {
		*inner
		named    `json:"named"`
		Plain    string
		Skipped  string  `json:"-"`
		Optional string  `json:"optional,omitempty"`
		Maybe    *string `json:"maybe"`
		hidden   string
	}
	_ = sample{}.hidden

	want := []JSONField{
		{Name: "a"},
		{Name: "b", OmitEmpty: true},
		{Name: "named"},
		{Name: "Plain"},
		{Name: "optional", OmitEmpty: true},
		{Name: "maybe", Pointer: true},
	}
	if got := JSONFields(reflect.TypeFor[sample]()); !slices.Equal(got, want) {
		t.Errorf("JSONFields = %+v, want %+v", got, want)
	}
}
