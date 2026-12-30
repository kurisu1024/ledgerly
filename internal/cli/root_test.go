package cli_test

import (
	"bytes"
	"testing"

	"github.com/kurisu1024/ledgerly/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConnection(t *testing.T) {
	t.Run("ServerURLPrecedence", testConnectionServerURLPrecedence)
	t.Run("TokenPrecedence", testConnectionTokenPrecedence)
}

func testConnectionServerURLPrecedence(t *testing.T) {
	tests := []struct {
		name string
		flag string
		env  string
		want string
	}{
		{"FlagWinsOverEnv", "https://flag.example", "https://env.example", "https://flag.example"},
		{"EnvUsedWhenFlagEmpty", "", "https://env.example", "https://env.example"},
		{"EmptyWhenNeitherSet", "", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(cli.EnvServerURL, tt.env)
			got := cli.ServerURLFromFlag(tt.flag)
			require.Equal(t, tt.want, got, "serverURL() = %q, want %q", got, tt.want)
		})
	}
}

func testConnectionTokenPrecedence(t *testing.T) {
	tests := []struct {
		name string
		flag string
		env  string
		want string
	}{
		{"FlagWinsOverEnv", "flag-token", "env-token", "flag-token"},
		{"EnvUsedWhenFlagEmpty", "", "env-token", "env-token"},
		{"EmptyWhenNeitherSet", "", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(cli.EnvToken, tt.env)
			got := cli.TokenFromFlag(tt.flag)
			require.Equal(t, tt.want, got, "token() = %q, want %q", got, tt.want)
		})
	}
}

func TestRootCmd(t *testing.T) {
	t.Run("UnknownCommand", testRootCmdUnknownCommand)
	t.Run("RegistersSubcommands", testRootCmdRegistersSubcommands)
}

func testRootCmdUnknownCommand(t *testing.T) {
	root := cli.NewRootCmd(cli.DefaultDeps())
	root.SetArgs([]string{"bogus-command"})

	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)

	require.Error(t, root.Execute(), "expected usage error for unknown command, got nil")
}

func testRootCmdRegistersSubcommands(t *testing.T) {
	root := cli.NewRootCmd(cli.DefaultDeps())
	want := []string{"token", "events", "export", "verify"}

	for _, name := range want {
		found := false
		for _, cmd := range root.Commands() {
			if cmd.Name() == name {
				found = true
				break
			}
		}
		assert.True(t, found, "expected root command to register %q subcommand", name)
	}
}
