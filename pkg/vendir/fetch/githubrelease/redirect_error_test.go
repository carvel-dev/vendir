// Copyright 2026 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package githubrelease

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestErrorsOmitRedirectQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			target := "http://127.0.0.1:1/blob?signature=query-canary"
			http.Redirect(w, r, target, http.StatusFound)
		}))
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "asset")
	assetErr := Sync{}.downloadFile(server.URL, dst, "")
	_, apiErr := Sync{}.downloadAPIResponse(server.URL, "")

	for _, err := range []error{assetErr, apiErr} {
		require.Error(t, err)
		assert.Contains(t, err.Error(), "127.0.0.1:1/blob")
		assert.NotContains(t, err.Error(), "canary")
	}
}
