// Copyright 2024 The Carvel Authors.
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMinVersionErr(t *testing.T) {
	env := BuildEnv(t)
	vendir := Vendir{t, env.BinaryPath, Logger{}}

	path := "../../examples/min-version"

	_, err := vendir.RunWithOpts([]string{"sync"}, RunOpts{Dir: path, AllowError: true})
	if err == nil {
		t.Fatalf("Expected err")
	}
	if !strings.Contains(err.Error(), "does not meet the minimum required version '100.0.0'") {
		t.Fatalf("Expected overlapping err: %s", err)
	}
}

func TestMinVersionErrJSON(t *testing.T) {
	env := BuildEnv(t)
	vendir := Vendir{t, env.BinaryPath, Logger{}}

	out, err := vendir.RunWithOpts([]string{"sync", "--json"}, RunOpts{
		Dir:        "../../examples/min-version",
		AllowError: true,
	})
	if err == nil {
		t.Fatal("Expected sync to fail the minimum version check")
	}

	var result VendirOutput
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("Expected a JSON error response, got %q: %v", out, err)
	}
	if !strings.Contains(strings.Join(result.Lines, "\n"), "does not meet the minimum required version '100.0.0'") {
		t.Fatalf("Expected minimum version error in JSON lines, got %v", result.Lines)
	}
}
