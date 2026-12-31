// Copyright 2026 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"errors"
	"net/url"
)

// RequestError removes credentials, query and fragment from the URL that
// net/http includes in its errors. After a redirect that URL is chosen by the
// server and may carry a signed access token.
func RequestError(err error) error {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return err
	}

	safe := *urlErr
	parsed, parseErr := url.Parse(urlErr.URL)
	if parseErr != nil {
		safe.URL = "[unparseable URL]"
		return &safe
	}
	parsed.User = nil
	parsed.Opaque = ""
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	safe.URL = parsed.String()
	return &safe
}
