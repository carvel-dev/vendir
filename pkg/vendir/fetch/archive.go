// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	gourl "net/url"
	"os"
	"path/filepath"
	"strings"
)

const defaultDirPermissions = 0700

type Archive struct {
	path               string
	fallbackOnPlain    bool
	fallbackOnPlainURL string
}

func NewArchive(path string, fallbackOnPlain bool, fallbackOnPlainURL string) Archive {
	return Archive{path, fallbackOnPlain, fallbackOnPlainURL}
}

func (t Archive) Unpack(dstPath string) (bool, error) {
	if err := os.MkdirAll(dstPath, defaultDirPermissions); err != nil {
		return true, fmt.Errorf("Making destination dir: %s", err)
	}

	contentExtractorFuncs := []func(string, string) (bool, error){
		t.tryZip,
		t.tryTgz,
		t.tryTar,
	}

	for _, f := range contentExtractorFuncs {
		final, err := f(t.path, dstPath)
		if final {
			return true, err
		}
	}

	if t.fallbackOnPlain {
		return true, t.tryPlain(t.path, dstPath)
	}

	return false, nil
}

func (t Archive) writeIntoFile(srcFile io.Reader, dstPath, additionalPath string) error {
	dstFilePath, err := ScopedPath(dstPath, additionalPath)
	if err != nil {
		return fmt.Errorf("Scoping archive entry path: %s", err)
	}

	if err := validatePathWithin(dstPath, dstFilePath); err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(dstFilePath), defaultDirPermissions)
	if err != nil {
		return fmt.Errorf("Making intermediate dir: %s", err)
	}

	dstFile, err := os.Create(dstFilePath)
	if err != nil {
		return fmt.Errorf("Creating dst file: %s", err)
	}

	defer dstFile.Close()

	_, err = io.Copy(dstFile, srcFile)
	if err != nil {
		return fmt.Errorf("Copying into dst file: %s", err)
	}

	return nil
}

func (t Archive) writeIntoFileAndClose(srcFile io.ReadCloser, dstPath, additionalPath string) error {
	defer srcFile.Close()
	return t.writeIntoFile(srcFile, dstPath, additionalPath)
}

func (t Archive) tryZip(path, dstPath string) (bool, error) {
	zipArchive, err := zip.OpenReader(path)
	if err != nil {
		return false, fmt.Errorf("Opening zip archive: %s", err)
	}

	defer zipArchive.Close()

	for _, f := range zipArchive.File {
		if strings.HasSuffix(f.Name, "/") {
			// TODO should we make empty directories?
			continue
		}

		srcZipFile, err := f.Open()
		if err != nil {
			return true, fmt.Errorf("Opening zip file: %s", err)
		}

		err = t.writeIntoFileAndClose(srcZipFile, dstPath, f.Name)
		if err != nil {
			return true, err
		}
	}

	return true, nil
}

func (t Archive) tryTgz(path, dstPath string) (bool, error) {
	return t.tryTarWithGzip(path, dstPath, true)
}

func (t Archive) tryTar(path, dstPath string) (bool, error) {
	return t.tryTarWithGzip(path, dstPath, false)
}

func (t Archive) tryTarWithGzip(path, dstPath string, gzipped bool) (bool, error) {
	plainFile, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("Opening archive: %s", err)
	}

	defer plainFile.Close()

	var fileReader io.Reader

	if gzipped {
		gzipFile, err := gzip.NewReader(plainFile)
		if err != nil {
			return false, fmt.Errorf("Opening gzip archive: %s", err)
		}
		fileReader = gzipFile
	} else {
		fileReader = plainFile
	}

	tarReader := tar.NewReader(fileReader)
	readEntries := false

	for {
		header, err := tarReader.Next()
		if err != nil {
			if err == io.EOF {
				break
			}
			return readEntries, fmt.Errorf("Reading next tar header: %s", err)
		}

		readEntries = true

		switch header.Typeflag {
		case tar.TypeDir:
			// TODO should we make empty directories?
			continue

		case tar.TypeReg:
			err = t.writeIntoFile(tarReader, dstPath, header.Name)
			if err != nil {
				return true, err
			}

		case tar.TypeXGlobalHeader:
			continue

		case tar.TypeSymlink:
			err = createSymlink(dstPath, header.Name, header.Linkname)
			if err != nil {
				return true, err
			}

		default:
			return true, fmt.Errorf(
				"unsupported file type '%s' (%d)",
				header.Name,
				header.Typeflag,
			)
		}
	}

	return true, nil
}

func createSymlink(dstPath, symlinkPath, targetPath string) error {
	fullSymlinkPath, err := ScopedPath(dstPath, symlinkPath)
	if err != nil {
		return fmt.Errorf("scoping symlink path: %s", err)
	}

	if err := validatePathWithin(dstPath, fullSymlinkPath); err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(fullSymlinkPath), defaultDirPermissions)
	if err != nil {
		return fmt.Errorf("making intermediate dir for symlink: %s", err)
	}

	err = validateSymlinkTarget(dstPath, fullSymlinkPath, targetPath)
	if err != nil {
		return err
	}

	err = os.Symlink(targetPath, fullSymlinkPath)
	if err != nil {
		return fmt.Errorf("creating symlink: %s", err)
	}

	return nil
}

// validateSymlinkTarget checks that the symlink target resolves within the
// extraction destination. Relative symlink targets are interpreted relative
// to the resolved directory containing the symlink, matching filesystem
// semantics.
func validateSymlinkTarget(dstPath, fullSymlinkPath, targetPath string) error {
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(fullSymlinkPath))
	if err != nil {
		return fmt.Errorf("resolving symlink parent: %s", err)
	}

	target := filepath.Clean(targetPath)
	if !filepath.IsAbs(target) {
		target = filepath.Join(resolvedParent, target)
	}

	if err := validatePathWithin(dstPath, target); err != nil {
		return fmt.Errorf(
			"invalid symlink target outside destination: %s", targetPath)
	}
	return nil
}

// validatePathWithin verifies that path is lexically contained in rootPath
// and that every existing ancestor resolves within rootPath. The resolution
// check prevents archive entries from escaping through symlinks already
// present in the extraction tree.
func validatePathWithin(rootPath, path string) error {
	rootAbs, rootResolved, err := resolveRoot(rootPath)
	if err != nil {
		return err
	}

	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolving archive entry path: %s", err)
	}
	if !pathWithin(rootAbs, pathAbs) && !pathWithin(rootResolved, pathAbs) {
		return fmt.Errorf(
			"invalid archive entry path outside destination: %s", path)
	}

	return validateExistingAncestor(rootResolved, pathAbs, path)
}

func resolveRoot(rootPath string) (rootAbs, rootResolved string, err error) {
	rootAbs, err = filepath.Abs(rootPath)
	if err != nil {
		return "", "", fmt.Errorf("resolving destination path: %s", err)
	}
	rootResolved, err = filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", "", fmt.Errorf("resolving destination symlinks: %s", err)
	}
	return rootAbs, rootResolved, nil
}

func validateExistingAncestor(
	rootResolved, pathAbs, originalPath string,
) error {
	existing, err := nearestExistingAncestor(pathAbs)
	if err != nil {
		return fmt.Errorf("checking archive entry path: %s", err)
	}

	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return fmt.Errorf("resolving archive entry symlinks: %s", err)
	}
	if !pathWithin(rootResolved, resolved) {
		return fmt.Errorf(
			"archive entry path escapes destination through symlink: %s",
			originalPath)
	}
	return nil
}

func nearestExistingAncestor(path string) (string, error) {
	existing := path
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			return existing, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", fmt.Errorf("no existing ancestor: %s", path)
		}
		existing = parent
	}
}

func pathWithin(root, path string) bool {
	return path == root ||
		strings.HasPrefix(path, root+string(filepath.Separator))
}

func (t Archive) tryPlain(path, dstPath string) error {
	parsedURL, err := gourl.Parse(t.fallbackOnPlainURL)
	if err != nil {
		return fmt.Errorf("Parsing URL: %s", err)
	}

	pathSegs := strings.Split(parsedURL.Path, "/")

	fileName := pathSegs[len(pathSegs)-1]
	if len(fileName) == 0 {
		fileName = "content"
	}

	srcFile, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("Opening file %s: %s", path, err)
	}

	// Cannot just move since it may be on a different device
	return t.writeIntoFileAndClose(srcFile, dstPath, fileName)
}
