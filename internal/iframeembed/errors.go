package iframeembed

import (
	"fmt"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
)

// ErrCodeInvalidHost is the LocalizedError code of an allowlist entry that
// is not a plain host name, or of a list longer than MaxHosts.
const ErrCodeInvalidHost = "iframe_embed_invalid_host"

func errInvalidHost(host string) error {
	return sharederrors.NewLocalizedError(
		ErrCodeInvalidHost,
		"Invalid iframe embed host "+host+": use a plain host name such as www.youtube-nocookie.com, without scheme, port, path or wildcard",
		"invalid iframe embed host %s",
		nil,
		host,
	)
}

func errTooManyHosts(count int) error {
	return sharederrors.NewLocalizedError(
		ErrCodeInvalidHost,
		fmt.Sprintf("Too many iframe embed hosts: %d, at most %d", count, MaxHosts),
		"too many iframe embed hosts",
		nil,
	)
}
