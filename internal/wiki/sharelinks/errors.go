package sharelinks

import (
	"net/http"

	"github.com/gin-gonic/gin"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/http/dto"
	"github.com/perber/wiki/internal/sharing"
)

// The slice shares the share_link_ domain with internal/sharing, which owns
// the codes of the link itself; only request-level codes live here.
const (
	ErrCodeShareLinkInvalidRequest             = "share_link_invalid_request"
	ErrCodeShareLinkMissingSubtreeConfirmation = "share_link_missing_subtree_confirmation"
)

func errInvalidRequest() error {
	return sharederrors.NewLocalizedError(ErrCodeShareLinkInvalidRequest,
		"Invalid request", "invalid request", nil)
}

func errInvalidExpiryFormat() error {
	return sharederrors.NewLocalizedError(sharing.ErrCodeShareLinkInvalidExpiry,
		"The expiry date must be an RFC 3339 timestamp", "the expiry date must be an rfc 3339 timestamp", nil)
}

func errShareLinkEnvManaged() error {
	return sharederrors.NewLocalizedError(sharing.ErrCodeShareLinkEnvManaged,
		"Share links are set by --enable-share-links and cannot be changed here",
		"share links are set by environment configuration", nil)
}

func errMissingSubtreeConfirmation() error {
	return sharederrors.NewLocalizedError(ErrCodeShareLinkMissingSubtreeConfirmation,
		"Sharing the subpages must be confirmed", "sharing the subpages must be confirmed", nil)
}

// shareLinkErrorStatus maps the codes these routes answer with their own
// localized body; any other code is an internal error.
func shareLinkErrorStatus(code string) (int, bool) {
	switch code {
	case sharing.ErrCodeShareLinkNotFound:
		return http.StatusNotFound, true
	case sharing.ErrCodeShareLinkDisabled:
		return http.StatusForbidden, true
	case sharing.ErrCodeShareLinkInvalidPage, sharing.ErrCodeShareLinkInvalidExpiry,
		ErrCodeShareLinkInvalidRequest, ErrCodeShareLinkMissingSubtreeConfirmation:
		return http.StatusBadRequest, true
	case sharing.ErrCodeShareLinkEnvManaged:
		return http.StatusConflict, true
	case sharing.ErrCodeShareLinkStoreUnavailable:
		return http.StatusServiceUnavailable, true
	default:
		return 0, false
	}
}

// respondWithError answers a failed management request. Unknown failures are
// logged here, where they stop propagating (ADR-0008), and answered with a
// generic body, so no cause (file paths, SQL) reaches the response.
func (r *Routes) respondWithError(c *gin.Context, err error) {
	if loc, ok := sharederrors.AsLocalizedError(err); ok {
		if status, known := shareLinkErrorStatus(loc.Code); known {
			c.JSON(status, dto.ErrorResponse{Error: dto.ErrorDetail{
				Code: loc.Code, Message: loc.Message, Template: loc.Template, Args: loc.Args,
			}})
			return
		}
	}
	r.log.Error("share link request failed", "method", c.Request.Method, "route", c.FullPath(), "error", err)
	c.JSON(http.StatusInternalServerError, dto.ErrorResponse{Error: dto.ErrorDetail{
		Code: sharing.ErrCodeShareLinkInternal, Message: "Share link request failed", Template: "share link request failed",
	}})
}
