package test_utils

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAssertResponse_PassesOnMatchingStatusAndBody(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusCreated)
	_, _ = rec.WriteString(`{"ok":true}`)

	AssertResponse(t, rec, http.StatusCreated, `{"ok":true}`)
}
