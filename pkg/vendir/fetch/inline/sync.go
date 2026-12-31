// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package inline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ctlconf "carvel.dev/vendir/pkg/vendir/config"
	ctlfetch "carvel.dev/vendir/pkg/vendir/fetch"
)

const defaultInlineFileMode = 0600

type Sync struct {
	opts       ctlconf.DirectoryContentsInline
	refFetcher ctlfetch.RefFetcher
}

func NewSync(opts ctlconf.DirectoryContentsInline, refFetcher ctlfetch.RefFetcher) *Sync {
	return &Sync{opts, refFetcher}
}

func (t *Sync) Sync(dstPath string) (ctlconf.LockDirectoryContentsInline, error) {
	lockConf := ctlconf.LockDirectoryContentsInline{}

	for path, content := range t.opts.Paths {
		err := t.writeFile(dstPath, path, content)
		if err != nil {
			return lockConf, err
		}
	}

	for _, source := range t.opts.PathsFrom {
		switch {
		case source.SecretRef != nil:
			err := t.writeFromSecret(dstPath, *source.SecretRef)
			if err != nil {
				return lockConf, err
			}

		case source.ConfigMapRef != nil:
			err := t.writeFromConfigMap(dstPath, *source.ConfigMapRef)
			if err != nil {
				return lockConf, err
			}

		default:
			return lockConf, fmt.Errorf("Expected either secretRef or configMapRef as a source")
		}
	}

	return lockConf, nil
}

func (t *Sync) writeFromSecret(dstPath string, secretRef ctlconf.DirectoryContentsInlineSourceRef) error {
	secret, err := t.refFetcher.GetSecret(secretRef.Name)
	if err != nil {
		return err
	}

	for name, val := range secret.Data {
		err := t.writeFile(dstPath, filepath.Join(secretRef.DirectoryPath, name), string(val))
		if err != nil {
			return err
		}
	}

	return nil
}

func (t *Sync) writeFromConfigMap(dstPath string, configMapRef ctlconf.DirectoryContentsInlineSourceRef) error {
	configMap, err := t.refFetcher.GetConfigMap(configMapRef.Name)
	if err != nil {
		return err
	}

	for name, val := range configMap.Data {
		err := t.writeFile(dstPath, filepath.Join(configMapRef.DirectoryPath, name), val)
		if err != nil {
			return err
		}
	}

	return nil
}

func (t *Sync) writeFile(dstPath, subPath string, content string) error {
	newPath, err := ctlfetch.ScopedPath(dstPath, subPath)
	if err != nil {
		return err
	}

	parentDir := filepath.Dir(newPath)

	err = ensureNoSymlinkEscape(dstPath, parentDir, newPath)
	if err != nil {
		return err
	}

	err = os.MkdirAll(parentDir, 0700)
	if err != nil {
		return fmt.Errorf("Making parent directory '%s': %s", parentDir, err)
	}

	mode := os.FileMode(defaultInlineFileMode)
	if t.opts.DefaultMode != nil {
		mode = os.FileMode(*t.opts.DefaultMode).Perm()
	}

	err = os.WriteFile(newPath, []byte(content), mode)
	if err != nil {
		return fmt.Errorf("Writing file '%s': %s", newPath, err)
	}

	// WriteFile applies the umask and keeps the mode of an existing file
	err = os.Chmod(newPath, mode)
	if err != nil {
		return fmt.Errorf("Setting mode of file '%s': %s", newPath, err)
	}

	return nil
}

// ensureNoSymlinkEscape makes sure writing newPath cannot leave dstPath
// through a symlink. ScopedPath only checks the path text, so a symlink
// already present in dstPath (for example from an earlier contents entry)
// could redirect the write.
func ensureNoSymlinkEscape(dstPath, parentDir, newPath string) error {
	err := ensureResolvedInside(dstPath, parentDir, newPath)
	if err != nil {
		return err
	}

	info, err := os.Lstat(newPath)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Refusing to write '%s': symbolic link", newPath)
	}
	return nil
}

func ensureResolvedInside(dstPath, parentDir, newPath string) error {
	_, err := os.Lstat(dstPath)
	if os.IsNotExist(err) {
		// Not created yet, so it cannot contain a symlink
		return nil
	}

	realDst, err := filepath.EvalSymlinks(dstPath)
	if err != nil {
		return fmt.Errorf("Resolving directory '%s': %s", dstPath, err)
	}
	realDst, err = filepath.Abs(realDst)
	if err != nil {
		return fmt.Errorf("Abs path: %s", err)
	}

	existing, err := deepestExisting(parentDir)
	if err != nil {
		return err
	}

	realExisting, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return fmt.Errorf("Resolving '%s': %s", existing, err)
	}

	inside := realExisting == realDst ||
		strings.HasPrefix(realExisting, realDst+string(filepath.Separator))
	if !inside {
		return fmt.Errorf("Invalid path: '%s' resolves outside of "+
			"the directory through a symbolic link", newPath)
	}
	return nil
}

// deepestExisting returns the closest ancestor of path (or path itself)
// that exists.
func deepestExisting(path string) (string, error) {
	for {
		_, err := os.Lstat(path)
		if err == nil {
			return path, nil
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("Checking '%s': %s", path, err)
		}
		next := filepath.Dir(path)
		if next == path {
			return path, nil
		}
		path = next
	}
}
