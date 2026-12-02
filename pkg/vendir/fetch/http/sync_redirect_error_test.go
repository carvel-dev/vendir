// Copyright 2026 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package http_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	ctlconf "carvel.dev/vendir/pkg/vendir/config"
	vendirhttp "carvel.dev/vendir/pkg/vendir/fetch/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncErrorOmitsRedirectQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			target := "http://user:password-canary@127.0.0.1:1/blob" +
				"?signature=query-canary#fragment-canary"
			http.Redirect(w, r, target, http.StatusFound)
		}))
	defer server.Close()

	dir := t.TempDir()
	opts := ctlconf.DirectoryContentsHTTP{URL: server.URL}
	_, err := vendirhttp.NewSync(opts, fakeRefFetcher{}).
		Sync(filepath.Join(dir, "out"), fakeTempArea{dir})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "127.0.0.1:1/blob")
	assert.NotContains(t, err.Error(), "canary")
}
