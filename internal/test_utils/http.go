package test_utils

import (
	"net/http/httptest"
	"testing"
)

// AssertResponse fails unless rec has the status code and exactly the body.
func AssertResponse(t *testing.T, rec *httptest.ResponseRecorder, wantCode int, wantBody string) {
	t.Helper()
	if rec.Code != wantCode {
		t.Errorf("status code = %d, want %d; body=%s", rec.Code, wantCode, rec.Body.String())
	}
	if got := rec.Body.String(); got != wantBody {
		t.Errorf("body = %s, want %s", got, wantBody)
	}
}
