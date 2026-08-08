package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/komari-monitor/komari-agent/update"
)

func TestVersionCommand(t *testing.T) {
	previousVersion, previousCommit, previousTime := update.CurrentVersion, update.BuildCommit, update.BuildTime
	t.Cleanup(func() {
		update.CurrentVersion, update.BuildCommit, update.BuildTime = previousVersion, previousCommit, previousTime
	})
	update.CurrentVersion = "v0.2.0-test"
	update.BuildCommit = "0123456789ab"
	update.BuildTime = "2026-08-07T00:00:00Z"

	var output bytes.Buffer
	versionCmd.SetOut(&output)
	if err := versionCmd.RunE(versionCmd, nil); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"version: v0.2.0-test", "commit: 0123456789ab", "build_time: 2026-08-07T00:00:00Z",
	} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("output %q does not contain %q", output.String(), expected)
		}
	}
}

func TestNormalizeVersionArgument(t *testing.T) {
	for _, alias := range []string{"-version", "--version"} {
		args := []string{"komari-disky-agent", alias}
		normalizeVersionArgument(args)
		if args[1] != "version" {
			t.Fatalf("alias %q normalized to %q", alias, args[1])
		}
	}
}

func TestNormalizeVersionArgumentDoesNotRewriteNormalStartup(t *testing.T) {
	args := []string{"komari-disky-agent", "--endpoint", "https://example.com"}
	normalizeVersionArgument(args)
	if args[1] != "--endpoint" {
		t.Fatalf("normal startup argument was rewritten to %q", args[1])
	}
}
