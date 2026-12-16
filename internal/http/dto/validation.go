package dto

import sharederrors "github.com/perber/wiki/internal/core/shared/errors"

// ValidationErrorCode is the value of the "error" key in a validation failure body.
const ValidationErrorCode = "validation_error"

// FieldError is one invalid field of a validation failure.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ValidationErrorResponse is the 400 body for a request that failed field
// validation. The branding routes send it today; pages, auth, apikeys and
// usersettings still write the same shape from gin.H and move here in their
// own changes.
type ValidationErrorResponse struct {
	Error  string       `json:"error"`
	Fields []FieldError `json:"fields"`
}

// NewValidationErrorResponse converts the validation errors of a request into
// the wire shape. Fields is never nil, so a request without errors encodes as
// an empty array.
func NewValidationErrorResponse(ve *sharederrors.ValidationErrors) ValidationErrorResponse {
	fields := make([]FieldError, 0, len(ve.Errors))
	for _, e := range ve.Errors {
		fields = append(fields, FieldError{Field: e.Field, Message: e.Message})
	}
	return ValidationErrorResponse{Error: ValidationErrorCode, Fields: fields}
}
