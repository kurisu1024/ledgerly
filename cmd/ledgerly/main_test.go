package main_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	main "github.com/kurisu1024/ledgerly/cmd/ledgerly"
)

// envRunMain makes the test binary run the server program in place of the tests.
const envRunMain = "LEDGERLY_TEST_RUN_MAIN"

// The port of brokenDSN is not a number, so pgx rejects the address before it
// opens a connection, and the server stops before it listens on its own port.
// The password is there to show that the error line does not print it.
const (
	brokenDSNPassword = "S3cretPw"
	brokenDSN         = "postgres://ledgerly:" + brokenDSNPassword + "@localhost:notaport/ledgerly"
)

// TestMain lets a test run the server as a child process of the test binary.
// A separate `go build` would hide the server code from Go's test cache, and
// `go test` could then report an old pass after that code changed.
func TestMain(m *testing.M) {
	if os.Getenv(envRunMain) != "" {
		main.Main()
		return
	}
	os.Exit(m.Run())
}

func TestStartup(t *testing.T) {
	t.Run("BrokenPostgresDSN", testStartupBrokenPostgresDSN)
}

func testStartupBrokenPostgresDSN(t *testing.T) {
	bin, err := os.Executable()
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin)
	// The child gets these variables and no other. No PG* variable and no real
	// connection string of the caller can reach it. Without GOCOVERDIR, a child
	// of `go test -cover` prints a warning to stderr.
	cmd.Env = []string{
		envRunMain + "=1",
		"LEDGERLY_POSTGRES_DSN=" + brokenDSN,
		"GOCOVERDIR=" + t.TempDir(),
	}
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second

	err = cmd.Run()
	require.NoError(t, ctx.Err(), "the server was still running at the time limit, stderr:\n%s", stderr.String())

	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "stderr:\n%s", stderr.String())
	assert.Equal(t, 1, exitErr.ExitCode())
	// One line and no more: `.` does not match a line break, so a stack trace fails here.
	assert.Regexp(t, `\Aservice failed to start: .*notaport.*\n\z`, stderr.String())
	assert.NotContains(t, stderr.String(), brokenDSNPassword)
}
