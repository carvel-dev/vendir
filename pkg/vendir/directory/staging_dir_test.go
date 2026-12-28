// Copyright 2026 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package directory_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"carvel.dev/vendir/pkg/vendir/directory"
	"github.com/stretchr/testify/require"
)

func TestCopyExistingFiles(t *testing.T) {
	const (
		keptFile     = "keep/file"
		keptScript   = "keep/sub/script"
		fileMode     = os.FileMode(0600)
		scriptMode   = os.FileMode(0755)
		dirMode      = os.FileMode(0700)
		relStagedDir = "app"
	)
	allFiles := map[string]os.FileMode{
		keptFile:   fileMode,
		keptScript: scriptMode,
	}

	tests := []struct {
		ignorePath string
		expected   map[string]os.FileMode
	}{
		{"keep", allFiles},
		{"keep/*", allFiles},
		{"keep/**", allFiles},
		{"keep/**/*", allFiles},
		{"keep/sub", map[string]os.FileMode{keptScript: scriptMode}},
		{keptFile, map[string]os.FileMode{keptFile: fileMode}},
		{"other", map[string]os.FileMode{}},
	}

	for _, test := range tests {
		t.Run(test.ignorePath, func(t *testing.T) {
			t.Chdir(t.TempDir())

			for path, mode := range map[string]os.FileMode{
				keptFile:           fileMode,
				keptScript:         scriptMode,
				"keep-other/file":  fileMode,
				"not-ignored/file": fileMode,
			} {
				path = filepath.Join("vendor", relStagedDir, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), dirMode))
				require.NoError(t, os.WriteFile(path, []byte(path), mode))
			}

			stagingDir, err := directory.NewStagingDir()
			require.NoError(t, err)
			require.NoError(t, stagingDir.Prepare())
			stagingPath, err := stagingDir.NewChild(relStagedDir)
			require.NoError(t, err)

			err = stagingDir.CopyExistingFiles("vendor", stagingPath, []string{test.ignorePath})
			require.NoError(t, err)

			copied := map[string]os.FileMode{}
			err = filepath.WalkDir(filepath.Dir(stagingPath), func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				relPath, err := filepath.Rel(stagingPath, path)
				copied[filepath.ToSlash(relPath)] = info.Mode()
				return err
			})
			require.NoError(t, err)
			require.Equal(t, test.expected, copied)
		})
	}
}
