package pages

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/favorites"
)

// TestRespondWithPageError_FavoritesStoreUnavailable_Returns503 is the
// regression test for a real bug found in review: favorites use cases
// propagate favorites.ErrCodeFavoritesStoreUnavailable (surfaced while a
// live restore has favorites.db suspended) unwrapped, but pageErrorStatus
// had no case for it and fell through to the generic 500 default — unlike
// apikeys' equivalent case for its own store, which already maps to 503. A
// client can't tell "retry shortly" apart from "something is broken"
// without this.
func TestRespondWithPageError_FavoritesStoreUnavailable_Returns503(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	respondWithPageError(c, sharederrors.NewLocalizedError(
		favorites.ErrCodeFavoritesStoreUnavailable,
		"The server is restoring from a backup — please try again in a moment",
		"favorites store is suspended for an in-progress restore",
		nil,
	))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// A reserved slug is a client error with its own code, not the generic 500 the
// fallback would give. A structural name is reserved at every level, so it
// does not get the top-level code and template.
func TestRespondWithPageError_SlugReserved_Returns400(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		err          error
		wantCode     string
		wantTemplate string
	}{
		{name: "reserved at the top level", err: fmt.Errorf("slug 'static' is reserved at the top level: %w", tree.ErrSlugReserved), wantCode: ErrCodePageSlugReserved, wantTemplate: slugReservedTemplate},
		{name: "structural name", err: tree.NewSlugService(nil).IsValidSlug("assets"), wantCode: ErrCodePageSlugStructural, wantTemplate: slugStructuralTemplate},
	}
	gin.SetMode(gin.TestMode)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)

			respondWithPageError(c, tc.err)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			var resp PageErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body %s: %v", rec.Body.String(), err)
			}
			if resp.Error.Code != tc.wantCode || resp.Error.Template != tc.wantTemplate {
				t.Fatalf("error = %+v, want code %s and template %q", resp.Error, tc.wantCode, tc.wantTemplate)
			}
		})
	}
}
