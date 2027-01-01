package main_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	main "github.com/kurisu1024/ledgerly/cmd/ledgerly"
)

// envRunMain makes the test binary run the server program in place of the tests.
const envRunMain = "LEDGERLY_TEST_RUN_MAIN"

// envRunServiceAddr makes the test binary run the server program on the
// address the variable holds.
const envRunServiceAddr = "LEDGERLY_TEST_RUN_SERVICE_ADDR"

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
	if addr := os.Getenv(envRunServiceAddr); addr != "" {
		// The same two lines as in main, which always listens on :8080.
		if err := main.RunService(addr); err != nil {
			fmt.Fprintf(os.Stderr, "service failed to start: %v\n", err)
			os.Exit(1)
		}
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

func TestShutdown(t *testing.T) {
	t.Run("InterruptExitsZero", testShutdownInterruptExitsZero)
	t.Run("TerminateExitsZero", testShutdownTerminateExitsZero)
}

func testShutdownInterruptExitsZero(t *testing.T) { requireCleanStop(t, os.Interrupt) }

func testShutdownTerminateExitsZero(t *testing.T) { requireCleanStop(t, syscall.SIGTERM) }

// requireCleanStop starts the server program, sends it sig and checks that it
// stops with exit code 0.
func requireCleanStop(t *testing.T, sig os.Signal) {
	t.Helper()
	bin, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, bin)
	// Port 0 lets the system pick a free port, so the test never needs :8080.
	// The child gets no connection string, so it runs on memory.
	cmd.Env = []string{
		envRunServiceAddr + "=127.0.0.1:0",
		"GOCOVERDIR=" + t.TempDir(),
	}
	cmd.Stdout = &stdout
	stderr, err := cmd.StderrPipe()
	require.NoError(t, err)
	cmd.WaitDelay = 5 * time.Second
	require.NoError(t, cmd.Start())

	// The server writes this line after it has set up signal handling and
	// built the service. Reading up to it needs no sleep. If the line never
	// comes, the time limit stops the child and the read ends.
	var seen strings.Builder
	ready := false
	lines := bufio.NewScanner(stderr)
	for lines.Scan() {
		seen.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "Starting HTTP server") {
			ready = true
			break
		}
	}
	require.True(t, ready, "the server did not start, stderr:\n%s", seen.String())
	assert.Contains(t, seen.String(), " WARN JWT signature verification DISABLED")
	assert.Contains(t, seen.String(), " INFO Starting HTTP server addr=127.0.0.1:0\n")

	require.NoError(t, cmd.Process.Signal(sig))
	rest, err := io.ReadAll(stderr)
	require.NoError(t, err)
	err = cmd.Wait()
	require.NoError(t, ctx.Err(), "the server was still running at the time limit")

	require.NoError(t, err, "stderr after the signal:\n%s", rest)
	assert.Equal(t, 0, cmd.ProcessState.ExitCode())
	assert.Contains(t, stdout.String(), "Received signal "+sig.String()+", shutting down gracefully...")
	assert.Contains(t, string(rest), " INFO Shutting down HTTP server\n")
	// Closing the handler stops the worker, which does the last flush.
	assert.Contains(t, string(rest), " INFO stopping worker category=worker-")
}
