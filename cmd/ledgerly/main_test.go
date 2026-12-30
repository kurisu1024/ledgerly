package main_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The port of brokenDSN is not a number, so pgx rejects the address before it
// opens a connection, and the server stops before it listens on its own port.
// The password is there to show that the error line does not print it.
const (
	brokenDSNPassword = "S3cretPw"
	brokenDSN         = "postgres://ledgerly:" + brokenDSNPassword + "@localhost:notaport/ledgerly"
)

func TestStartup(t *testing.T) {
	t.Run("BrokenPostgresDSN", testStartupBrokenPostgresDSN)
}

func testStartupBrokenPostgresDSN(t *testing.T) {
	bin := buildServer(t)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin)
	// The child gets this one variable and no other. No PG* variable and no
	// real connection string of the caller can reach it.
	cmd.Env = []string{"LEDGERLY_POSTGRES_DSN=" + brokenDSN}
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	require.NoError(t, ctx.Err(), "the server was still running at the time limit, stderr:\n%s", stderr.String())

	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "stderr:\n%s", stderr.String())
	assert.Equal(t, 1, exitErr.ExitCode())
	// One line and no more: `.` does not match a line break, so a stack trace fails here.
	assert.Regexp(t, `\Aservice failed to start: .*notaport.*\n\z`, stderr.String())
	assert.NotContains(t, stderr.String(), brokenDSNPassword)
}

// buildServer compiles the server program of this directory into a temporary directory.
func buildServer(t *testing.T) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "ledgerly")
	out, err := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", bin, ".").CombinedOutput()
	require.NoError(t, err, "during go build:\n%s", out)
	return bin
}
