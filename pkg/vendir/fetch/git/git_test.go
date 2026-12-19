// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package git_test

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"carvel.dev/vendir/pkg/vendir/config"
	"carvel.dev/vendir/pkg/vendir/fetch"
	"carvel.dev/vendir/pkg/vendir/fetch/git"
	"github.com/stretchr/testify/require"
)

const (
	truncatedVersion = "v1.2"
	fullVersion      = "v1.2.0"
)

func TestGit_Retrieve(t *testing.T) {
	t.Run("Force basic auth header when flag is enabled and the user/pass is provided", func(t *testing.T) {
		secretFetcher := &fetch.SingleSecretRefFetcher{Secret: &config.Secret{
			Metadata: config.GenericMetadata{
				Name: "some-secret",
			},
			Data: map[string][]byte{
				"username": []byte("YWRtaW4="),     // admin
				"password": []byte("cGFzc3dvcmQ="), // password
			},
		}}
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:                "https://some.git/repo",
			Ref:                "origin/main",
			SecretRef:          &config.DirectoryContentsLocalRef{Name: "some-secret"},
			ForceHTTPBasicAuth: true,
		}, os.Stdout, secretFetcher, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)
		isPresent := false
		// Check that the header was added with the correct values
		for _, args := range runner.commandsToRun {
			if args[0] == "config" && args[1] == "--add" {
				isPresent = true
				require.Equal(t, "config --add http.extraHeader Authorization: Basic WVdSdGFXND06Y0dGemMzZHZjbVE9", strings.Join(args, " "))
			}
		}
		require.True(t, isPresent, "could not find the configuration")
	})

	t.Run("Lowercases the host in the stored credentials URL", func(t *testing.T) {
		secretFetcher := &fetch.SingleSecretRefFetcher{Secret: &config.Secret{
			Metadata: config.GenericMetadata{Name: "some-secret"},
			Data: map[string][]byte{
				"username": []byte("admin"),
				"password": []byte("password"),
			},
		}}
		runner := &credsReadingRunner{}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:       "https://Some.GIT.example.com/Repo",
			Ref:       "origin/main",
			SecretRef: &config.DirectoryContentsLocalRef{Name: "some-secret"},
		}, os.Stdout, secretFetcher, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)
		require.Equal(t, "https://admin:password@some.git.example.com\n", runner.credsFileContents)
	})

	t.Run("Normalizes remote hostname to match credentials file", func(t *testing.T) {
		secretFetcher := &fetch.SingleSecretRefFetcher{Secret: &config.Secret{
			Metadata: config.GenericMetadata{Name: "some-secret"},
			Data: map[string][]byte{
				"username": []byte("admin"),
				"password": []byte("password"),
			},
		}}
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:       "https://Some.GIT.example.com/Repo",
			Ref:       "origin/main",
			SecretRef: &config.DirectoryContentsLocalRef{Name: "some-secret"},
		}, os.Stdout, secretFetcher, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)

		var remoteURL string
		for _, args := range runner.commandsToRun {
			if len(args) == 4 &&
				args[0] == "remote" &&
				args[1] == "add" &&
				args[2] == "origin" {
				remoteURL = args[3]
				break
			}
		}

		require.NotEmpty(t, remoteURL, "expected a git remote add command")
		require.Equal(
			t,
			"https://some.git.example.com/Repo",
			remoteURL,
			"normalize the remote hostname to match the credentials "+
				"while preserving repository path case",
		)
	})

	t.Run("Errors when authenticating with user/pass on http URL", func(t *testing.T) {
		secretFetcher := &fetch.SingleSecretRefFetcher{Secret: &config.Secret{
			Metadata: config.GenericMetadata{
				Name: "some-secret",
			},
			Data: map[string][]byte{
				"username": []byte("YWRtaW4="),     // admin
				"password": []byte("cGFzc3dvcmQ="), // password
			},
		}}
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:                "http://some.git/repo",
			Ref:                "origin/main",
			SecretRef:          &config.DirectoryContentsLocalRef{Name: "some-secret"},
			ForceHTTPBasicAuth: true,
		}, os.Stdout, secretFetcher, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.ErrorContains(t, err, "Username/password authentication is only supported for https remotes")
	})
}

// hasWantedCommand reports whether cmds contains the exact command wanted.
func hasWantedCommand(cmds [][]string, wanted ...string) bool {
	for _, args := range cmds {
		if slices.Equal(args, wanted) {
			return true
		}
	}
	return false
}

// checkoutRefArgument extracts the ref argument passed to the "checkout" command.
func checkoutRefArgument(cmds [][]string) (string, bool) {
	for _, args := range cmds {
		for i, a := range args {
			if a == "checkout" && i+1 < len(args) {
				return args[i+1], true
			}
		}
	}
	return "", false
}

func TestGit_FetchRefHandling(t *testing.T) {
	t.Run("non origin ref fetches all tags", func(t *testing.T) {
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL: "https://some.git/repo",
			Ref: "v0.0.1",
		}, io.Discard, nil, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)

		require.True(t, hasWantedCommand(runner.commandsToRun, "fetch", "origin"),
			"missing expected plain fetch command without a specific ref")
		require.True(t, hasWantedCommand(runner.commandsToRun, "config", "remote.origin.tagOpt", "--tags"),
			"missing expected tagOpt configuration")
		ref, ok := checkoutRefArgument(runner.commandsToRun)
		require.True(t, ok, "missing expected checkout command")
		require.Equal(t, "v0.0.1", ref,
			"missing name for non-origin ref")
	})

	t.Run("exact origin ref skips tags when fetching", func(t *testing.T) {
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL: "https://some.git/repo",
			Ref: "origin/v0.0.1",
		}, io.Discard, nil, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)

		require.True(t, hasWantedCommand(runner.commandsToRun, "fetch", "origin", "v0.0.1"),
			"expected fetch to request only the exact ref")
		require.False(t, hasWantedCommand(runner.commandsToRun, "config", "remote.origin.tagOpt", "--tags"),
			"got unexpected tag configuration")
		ref, ok := checkoutRefArgument(runner.commandsToRun)
		require.True(t, ok, "missing expected checkout command")
		require.Equal(t, "FETCH_HEAD", ref,
			"missing expected FETCH_HEAD checkout for exact ref")
	})

	t.Run("exact origin ref still honors fetch depth", func(t *testing.T) {
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:   "https://some.git/repo",
			Ref:   "origin/v0.0.1",
			Depth: 1,
		}, io.Discard, nil, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)

		require.True(t, hasWantedCommand(runner.commandsToRun, "fetch", "origin", "v0.0.1", "--depth", "1"),
			"missing expected depth argument")
	})

	t.Run("lockfile ref skips tags", func(t *testing.T) {
		sha := "9f918b5f7cd4289e0cef954e582c3acef262afeb"
		runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
		gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
			URL:       "https://some.git/repo",
			Ref:       sha,
			LockedRef: true,
		}, io.Discard, nil, runner)
		_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
		require.NoError(t, err)

		require.True(t, hasWantedCommand(runner.commandsToRun, "fetch", "origin", sha),
			"expected fetch to request only the locked ref")
		require.False(t, hasWantedCommand(runner.commandsToRun, "config", "remote.origin.tagOpt", "--tags"),
			"got unexpected tag configuration")
		ref, ok := checkoutRefArgument(runner.commandsToRun)
		require.True(t, ok, "missing expected checkout command")
		require.Equal(t, "FETCH_HEAD", ref,
			"missing expected FETCH_HEAD checkout for locked ref")
	})
}

func TestGit_RetrieveDescribeTags(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	// The commit carries an annotated floating tag (v1.2) and a lightweight
	// version tag (v1.2.0). `git describe --tags` prefers annotated tags, so
	// without patterns the floating tag ends up in the lock file.
	srcPath := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = srcPath
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %s: %s", strings.Join(args, " "), out)
	}
	runGit("init", "-q")
	runGit("commit", "-q", "--allow-empty", "-m", "release 1.2.0")
	runGit("tag", fullVersion)
	runGit("tag", "-a", "-m", "floating", truncatedVersion)

	tests := []struct {
		name         string
		describeTags *config.DirectoryContentsDescribeTags
		want         []string
	}{
		{
			name: "default prefers annotated tag",
			want: []string{truncatedVersion},
		},
		{
			name:         "match selects full version tag",
			describeTags: &config.DirectoryContentsDescribeTags{Match: []string{"v*.*.*"}},
			want:         []string{fullVersion},
		},
		{
			name:         "exclude ignores floating tag",
			describeTags: &config.DirectoryContentsDescribeTags{Exclude: []string{truncatedVersion}},
			want:         []string{fullVersion},
		},
		{
			name:         "no matching tag leaves tags empty",
			describeTags: &config.DirectoryContentsDescribeTags{Match: []string{"nomatch-*"}},
			want:         nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gitRetriever := git.NewGit(config.DirectoryContentsGit{
				URL:          srcPath,
				Ref:          fullVersion,
				DescribeTags: tc.describeTags,
			}, io.Discard, nil)

			info, err := gitRetriever.Retrieve(t.TempDir(), &tmpFolder{t}, "")
			require.NoError(t, err)
			require.Equal(t, tc.want, info.Tags)
		})
	}
}

func TestGit_RetrieveDescribeTagsArgs(t *testing.T) {
	runner := &cmdRunnerLocal{commandsToRun: [][]string{}}
	gitRetriever := git.NewGitWithRunner(config.DirectoryContentsGit{
		URL: "https://some.git/repo",
		Ref: "origin/main",
		DescribeTags: &config.DirectoryContentsDescribeTags{
			Match:   []string{"v*.*.*", "release-*"},
			Exclude: []string{"*-rc*"},
		},
	}, os.Stdout, nil, runner)
	_, err := gitRetriever.Retrieve("", &tmpFolder{t}, "")
	require.NoError(t, err)

	var describe []string
	for _, args := range runner.commandsToRun {
		if args[0] == "describe" {
			describe = args
		}
	}
	require.Equal(t, []string{
		"describe", "--tags",
		"--match", "v*.*.*", "--match", "release-*",
		"--exclude", "*-rc*",
		"",
	}, describe)
}

type cmdRunnerLocal struct {
	commandsToRun [][]string
}

func (c *cmdRunnerLocal) RunMultiple(argss [][]string, _ []string, _ string) error {
	c.commandsToRun = append(c.commandsToRun, argss...)
	return nil
}

func (c *cmdRunnerLocal) Run(args []string, _ []string, _ string) (string, string, error) {
	c.commandsToRun = append(c.commandsToRun, args)
	return "", "", nil
}

type tmpFolder struct {
	t *testing.T
}

func (t tmpFolder) NewTempDir(_ string) (string, error) {
	return t.t.TempDir(), nil
}

func (t tmpFolder) NewTempFile(_ string) (*os.File, error) {
	panic("Not implemented")
}

// noOutput is the empty stdout/stderr returned by the fake runner
const noOutput = ""

// credentialHelperArgCount is the number of args in "config credential.helper <value>"
const credentialHelperArgCount = 3

// credsReadingRunner captures the contents of the git credential store file
// before it is cleaned up at the end of the fetch
type credsReadingRunner struct {
	credsFileContents string
}

func (c *credsReadingRunner) RunMultiple(argss [][]string, _ []string, _ string) error {
	for _, args := range argss {
		if len(args) == credentialHelperArgCount && args[0] == "config" && args[1] == "credential.helper" {
			path := strings.TrimPrefix(args[2], "store --file ")
			bs, err := os.ReadFile(path)
			if err == nil {
				c.credsFileContents = string(bs)
			}
		}
	}
	return nil
}

func (*credsReadingRunner) Run(_ []string, _ []string, _ string) (stdout, stderr string, err error) {
	return noOutput, noOutput, nil
}
