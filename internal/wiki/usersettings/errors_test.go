package usersettings

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	coreusersettings "github.com/perber/wiki/internal/usersettings"
)

// TestRespondWithUserSettingsError_Error_MapsToStatusAndBody pins the status
// and the exact body for each kind of error: a localized error by its code,
// validation errors in their own shape, anything else as a generic 500.
func TestRespondWithUserSettingsError_Error_MapsToStatusAndBody(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	validation := sharederrors.NewValidationErrors()
	validation.Add("language", "Language must be one of: en")

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{
			name:       "invalid payload",
			err:        sharederrors.NewLocalizedError(ErrCodeUserSettingsInvalidPayload, "Invalid payload", "invalid payload", nil),
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"usersettings_invalid_payload","message":"Invalid payload","template":"invalid payload"}}`,
		},
		{
			name:       "validation errors",
			err:        validation,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":"validation_error","fields":[{"field":"language","message":"Language must be one of: en"}]}`,
		},
		// The regression case for a real bug found in review: a
		// store-unavailable error (surfaced while a live restore has
		// usersettings.db suspended) used to fall through to the generic 500
		// default, unlike apikeys' equivalent case for its own store, which
		// already maps to 503 — a client can't tell "retry shortly" apart
		// from "something is broken" without this.
		{
			name: "store unavailable",
			err: sharederrors.NewLocalizedError(
				coreusersettings.ErrCodeUserSettingsStoreUnavailable,
				"The server is restoring from a backup — please try again in a moment",
				"user settings store is suspended for an in-progress restore",
				nil,
			),
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"error":{"code":"usersettings_store_unavailable","message":"The server is restoring from a backup — please try again in a moment","template":"user settings store is suspended for an in-progress restore"}}`,
		},
		{
			name:       "unknown error",
			err:        errors.New("sql: database is closed"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"usersettings_internal_error","message":"User settings request failed","template":"user settings request failed"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)

			respondWithUserSettingsError(c, tt.err)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := rec.Body.String(); got != tt.wantBody {
				t.Fatalf("body = %s, want %s", got, tt.wantBody)
			}
		})
	}
}
