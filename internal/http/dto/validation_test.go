package dto

import (
	"encoding/json"
	"testing"

	"github.com/gin-gonic/gin"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
)

func TestValidationErrorResponse_Marshal_MatchesGinH(t *testing.T) {
	one := sharederrors.NewValidationErrors()
	one.Add("siteName", "site name is required")

	two := sharederrors.NewValidationErrors()
	two.Add("siteName", "site name is required")
	two.Add("logo", "logo is required")

	none := sharederrors.NewValidationErrors()

	tests := []struct {
		name string
		ve   *sharederrors.ValidationErrors
		want string
	}{
		{"one field", one, `{"error":"validation_error","fields":[{"field":"siteName","message":"site name is required"}]}`},
		{"two fields", two, `{"error":"validation_error","fields":[{"field":"siteName","message":"site name is required"},{"field":"logo","message":"logo is required"}]}`},
		{"no fields", none, `{"error":"validation_error","fields":[]}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(NewValidationErrorResponse(tt.ve))
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}

			ginBytes, err := json.Marshal(gin.H{"error": ValidationErrorCode, "fields": tt.ve.Errors})
			if err != nil {
				t.Fatalf("Marshal gin.H: %v", err)
			}

			if string(got) != string(ginBytes) {
				t.Fatalf("bytes = %s, want gin.H bytes %s", got, ginBytes)
			}
			if string(got) != tt.want {
				t.Fatalf("bytes = %s, want %s", got, tt.want)
			}
		})
	}
}
