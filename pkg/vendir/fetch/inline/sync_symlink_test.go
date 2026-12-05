// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package inline_test

import (
	"os"
	"path/filepath"
	"testing"

	ctlconf "carvel.dev/vendir/pkg/vendir/config"
	"carvel.dev/vendir/pkg/vendir/fetch/inline"
	"github.com/stretchr/testify/require"
)

const (
	dirMode    = 0700
	fileMode   = 0600
	targetName = "target"
	okContent  = "ok"
)

func TestSyncDoesNotWriteThroughSymlinks(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "dst")
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(dst, dirMode))
	require.NoError(t, os.MkdirAll(outside, dirMode))
	require.NoError(t, os.Symlink(outside, filepath.Join(dst, "linkdir")))
	require.NoError(t, os.WriteFile(filepath.Join(outside, targetName), []byte("orig"), fileMode))
	require.NoError(t, os.Symlink(filepath.Join(outside, targetName), filepath.Join(dst, "linkfile")))

	for _, path := range []string{"linkdir/new/file", "linkdir/file", "linkfile"} {
		s := inline.NewSync(ctlconf.DirectoryContentsInline{Paths: map[string]string{path: "x"}}, nil)
		_, err := s.Sync(dst)
		require.Error(t, err, path)
	}

	_, err := os.Stat(filepath.Join(outside, "new"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(outside, "file"))
	require.True(t, os.IsNotExist(err))
	bs, err := os.ReadFile(filepath.Join(outside, targetName))
	require.NoError(t, err)
	require.Equal(t, "orig", string(bs))
}

func TestSyncWritesNestedPaths(t *testing.T) {
	dst := t.TempDir()
	s := inline.NewSync(ctlconf.DirectoryContentsInline{Paths: map[string]string{"a/b/c.txt": okContent}}, nil)
	_, err := s.Sync(dst)
	require.NoError(t, err)
	bs, err := os.ReadFile(filepath.Join(dst, "a/b/c.txt"))
	require.NoError(t, err)
	require.Equal(t, okContent, string(bs))
}

func TestSyncCreatesMissingDestination(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "not", "yet", "there")
	s := inline.NewSync(ctlconf.DirectoryContentsInline{Paths: map[string]string{"f.txt": okContent}}, nil)
	_, err := s.Sync(dst)
	require.NoError(t, err)
	bs, err := os.ReadFile(filepath.Join(dst, "f.txt"))
	require.NoError(t, err)
	require.Equal(t, okContent, string(bs))
}
