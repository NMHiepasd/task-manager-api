package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRunCLI(t *testing.T) {
	t.Run("MissingSubcommandReturnsUsage", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(nil, &stdout, &stderr)
		assert.Equal(t, 2, code)
		assert.Contains(t, stderr.String(), "Usage: tool <subcommand>")
	})

	t.Run("HelpFlagReturnsZero", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--help"}, &stdout, &stderr)
		assert.Equal(t, 0, code)
		assert.Contains(t, stdout.String(), "create-admin")
		assert.Contains(t, stdout.String(), "encrypt-webhook-secrets")
	})

	t.Run("UnknownSubcommandReturnsTwo", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"unknown-cmd"}, &stdout, &stderr)
		assert.Equal(t, 2, code)
		assert.Contains(t, stderr.String(), `unknown subcommand "unknown-cmd"`)
	})

	t.Run("SubcommandHelpFlagsReturnZero", func(t *testing.T) {
		for _, sub := range []string{"create-admin", "encrypt-webhook-secrets"} {
			var stdout, stderr bytes.Buffer
			code := run([]string{sub, "--help"}, &stdout, &stderr)
			assert.Equal(t, 0, code, "subcommand %s --help should return 0", sub)
		}
	})
}
