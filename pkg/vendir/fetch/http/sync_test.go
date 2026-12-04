// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package http_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ctlconf "carvel.dev/vendir/pkg/vendir/config"
	vendirhttp "carvel.dev/vendir/pkg/vendir/fetch/http"
	"github.com/stretchr/testify/require"
)

type fakeRefFetcher struct {
	secrets    map[string]ctlconf.Secret
	configMaps map[string]ctlconf.ConfigMap
}

func (f fakeRefFetcher) GetSecret(name string) (ctlconf.Secret, error) {
	s, ok := f.secrets[name]
	if !ok {
		return ctlconf.Secret{}, fmt.Errorf("secret %q not found", name)
	}
	return s, nil
}

func (f fakeRefFetcher) GetConfigMap(name string) (ctlconf.ConfigMap, error) {
	if f.configMaps == nil {
		return ctlconf.ConfigMap{}, fmt.Errorf("configmap %q not found", name)
	}

	cm, ok := f.configMaps[name]
	if !ok {
		return ctlconf.ConfigMap{}, fmt.Errorf("configmap %q not found", name)
	}
	return cm, nil
}

type fakeTempArea struct {
	baseDir string
}

func (f fakeTempArea) NewTempDir(prefix string) (string, error) {
	return os.MkdirTemp(f.baseDir, prefix)
}

func (f fakeTempArea) NewTempFile(prefix string) (*os.File, error) {
	return os.CreateTemp(f.baseDir, prefix)
}

func secretRef(name string) *ctlconf.DirectoryContentsLocalRef {
	return &ctlconf.DirectoryContentsLocalRef{Name: name}
}

type syncTest struct {
	name          string
	secret        ctlconf.Secret
	expectedBody  string
	expectedError string
	validateReq   func(t *testing.T, r *http.Request)
}

//nolint:revive
func TestSync_HTTPAuth(t *testing.T) {
	metadata := ctlconf.GenericMetadata{Name: "http-auth"}
	allTests := []syncTest{
		{
			name: "when basic auth username and password are provided, it succeeds",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1BasicAuthUsernameKey: []byte("admin"),
					ctlconf.SecretK8sCorev1BasicAuthPasswordKey: []byte("password"),
				},
			},
			expectedBody: "ok with user and password",
			validateReq: func(t *testing.T, r *http.Request) {
				user, pass, ok := r.BasicAuth()
				require.True(t, ok)
				require.Equal(t, "admin", user)
				require.Equal(t, "password", pass)
			},
		},
		{
			name: "when bearer token is provided, it succeeds",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1HTTPBearerTokenKey: []byte("abc123"),
				},
			},
			expectedBody: "ok with bearer token key",
			validateReq: func(t *testing.T, r *http.Request) {
				require.Equal(t, "Bearer abc123", r.Header.Get("Authorization"))
			},
		},
		{
			name: "when username is provided without password, it uses empty password and succeeds",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1BasicAuthUsernameKey: []byte("admin-no-password"),
				},
			},
			expectedBody: "ok with only username",
			validateReq: func(t *testing.T, r *http.Request) {
				user, pass, ok := r.BasicAuth()
				require.True(t, ok)
				require.Equal(t, "admin-no-password", user)
				require.Equal(t, "", pass)
			},
		},
		{
			name: "when basic auth and bearer token are mixed, it fails",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1BasicAuthUsernameKey: []byte("admin-with-token"),
					ctlconf.SecretK8sCorev1BasicAuthPasswordKey: []byte("password1"),
					ctlconf.SecretK8sCorev1HTTPBearerTokenKey:   []byte("abc123"),
				},
			},
			expectedError: "must not contain both basic auth",
		},
		{
			name: "when bearer token is empty, it fails",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1HTTPBearerTokenKey: []byte(""),
				},
			},
			expectedError: "contains empty 'token'",
		},
		{
			name: "when password is provided without username, it fails",
			secret: ctlconf.Secret{
				Metadata: metadata,
				Data: map[string][]byte{
					ctlconf.SecretK8sCorev1BasicAuthPasswordKey: []byte("password2"),
				},
			},
			expectedError: "is missing 'username'",
		},
	}

	for _, test := range allTests {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.expectedError != "" {
					t.Fatal("server should not be reached when auth setup fails")
				}

				test.validateReq(t, r)

				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte(test.expectedBody))
				require.NoError(t, err)
			}))
			defer srv.Close()

			ref := fakeRefFetcher{
				secrets: map[string]ctlconf.Secret{
					"http-auth": test.secret,
				},
			}

			subject := vendirhttp.NewSync(ctlconf.DirectoryContentsHTTP{
				URL:           srv.URL,
				SecretRef:     secretRef("http-auth"),
				DisableUnpack: true,
			}, ref)

			tempRoot, err := os.MkdirTemp("", "vendir-http-test")
			require.NoError(t, err)
			defer os.RemoveAll(tempRoot)

			dstPath := filepath.Join(tempRoot, "dst")
			_, err = subject.Sync(dstPath, fakeTempArea{baseDir: tempRoot})

			if test.expectedError != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), test.expectedError)
				return
			}

			require.NoError(t, err)

			bs, err := os.ReadFile(filepath.Join(dstPath, filepath.Base(srv.URL)))
			require.NoError(t, err)
			require.Equal(t, test.expectedBody, string(bs))
		})
	}
}

func TestSync_DisableUnpackStripsQueryAndFragmentFromFileName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte("plain content"))
		require.NoError(t, err)
	}))
	defer srv.Close()

	subject := vendirhttp.NewSync(ctlconf.DirectoryContentsHTTP{
		URL:           srv.URL + "/manifest.yml?version=1.2.3#fragment",
		DisableUnpack: true,
	}, fakeRefFetcher{})

	tempRoot, err := os.MkdirTemp("", "vendir-http-test")
	require.NoError(t, err)
	defer os.RemoveAll(tempRoot)

	dstPath := filepath.Join(tempRoot, "dst")
	_, err = subject.Sync(dstPath, fakeTempArea{baseDir: tempRoot})
	require.NoError(t, err)

	bs, err := os.ReadFile(filepath.Join(dstPath, "manifest.yml"))
	require.NoError(t, err)
	require.Equal(t, "plain content", string(bs))
}

func TestSync_UnpacksArchiveWithLongQueryString(t *testing.T) {
	var archive bytes.Buffer
	gzipWriter := gzip.NewWriter(&archive)
	tarWriter := tar.NewWriter(gzipWriter)
	content := []byte("archived content")
	require.NoError(t, tarWriter.WriteHeader(&tar.Header{
		Name: "manifest.yml",
		Mode: 0600,
		Size: int64(len(content)),
	}))
	_, err := tarWriter.Write(content)
	require.NoError(t, err)
	require.NoError(t, tarWriter.Close())
	require.NoError(t, gzipWriter.Close())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := w.Write(archive.Bytes())
		require.NoError(t, err)
	}))
	defer srv.Close()

	const signatureLength = 300
	longQuery := "X-Amz-Signature=" + strings.Repeat("a", signatureLength)
	subject := vendirhttp.NewSync(ctlconf.DirectoryContentsHTTP{
		URL: srv.URL + "/release.tgz?" + longQuery,
	}, fakeRefFetcher{})

	tempRoot, err := os.MkdirTemp("", "vendir-http-test")
	require.NoError(t, err)
	defer os.RemoveAll(tempRoot)

	dstPath := filepath.Join(tempRoot, "dst")
	_, err = subject.Sync(dstPath, fakeTempArea{baseDir: tempRoot})
	require.NoError(t, err)

	bs, err := os.ReadFile(filepath.Join(dstPath, "manifest.yml"))
	require.NoError(t, err)
	require.Equal(t, "archived content", string(bs))
}

const (
	redirectTestDst    = "dst"
	redirectTestSecret = "auth"
)

func TestSync_AuthNotSentAfterRedirectToOtherOrigin(t *testing.T) {
	var gotOther, gotSame string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOther = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("content"))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-other":
			http.Redirect(w, r, other.URL+"/file", http.StatusFound)
		case "/to-same":
			http.Redirect(w, r, "/file", http.StatusFound)
		default:
			gotSame = r.Header.Get("Authorization")
			_, _ = w.Write([]byte("content"))
		}
	}))
	defer origin.Close()

	secret := ctlconf.Secret{
		Metadata: ctlconf.GenericMetadata{Name: redirectTestSecret},
		Data:     map[string][]byte{ctlconf.SecretK8sCorev1HTTPBearerTokenKey: []byte("tok")},
	}
	sync := func(path string) {
		subject := vendirhttp.NewSync(ctlconf.DirectoryContentsHTTP{
			URL:           origin.URL + path,
			DisableUnpack: true,
			SecretRef:     &ctlconf.DirectoryContentsLocalRef{Name: redirectTestSecret},
		}, fakeRefFetcher{secrets: map[string]ctlconf.Secret{redirectTestSecret: secret}})
		tempRoot := t.TempDir()
		_, err := subject.Sync(filepath.Join(tempRoot, redirectTestDst), fakeTempArea{baseDir: tempRoot})
		require.NoError(t, err)
	}

	sync("/to-other")
	require.Empty(t, gotOther, "credentials must not follow a redirect to another origin")

	sync("/to-same")
	require.Equal(t, "Bearer tok", gotSame, "credentials are kept on the same origin")
}
