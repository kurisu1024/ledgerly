package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kurisu1024/ledgerly/api/events"
	"github.com/kurisu1024/ledgerly/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func execExport(t *testing.T, deps cli.Deps, args ...string) (stdout string, err error) {
	t.Helper()
	root := cli.NewRootCmd(deps)
	root.SetArgs(append([]string{"export"}, args...))

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)

	err = root.Execute()
	return out.String(), err
}

func TestExport(t *testing.T) {
	t.Run("BlockIDQueryParam", testExportBlockIDQueryParam)
	t.Run("JSONRoundTripsBase64Hashes", testExportJSONRoundTripsBase64Hashes)
	t.Run("TableOutputHasRowPerEvent", testExportTableOutputHasRowPerEvent)
	t.Run("WritesToOutFile", testExportWritesToOutFile)
}

func testExportBlockIDQueryParam(t *testing.T) {
	var gotQuery string
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("blockID")
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, []events.Event{sampleEvent()})
	}))
	defer srv.Close()

	blockID := "22222222-2222-2222-2222-222222222222"
	_, err := execExport(t, cli.Deps{HTTPClient: srv.Client()},
		"--server-url", srv.URL, "--token", "test-token", "--block-id", blockID)
	require.NoError(t, err, "export returned error: %v", err)

	assert.Equal(t, "/v1/export", gotPath, "path = %q, want /v1/export", gotPath)
	assert.Equal(t, blockID, gotQuery, "blockID query param = %q, want %q", gotQuery, blockID)
}

func testExportJSONRoundTripsBase64Hashes(t *testing.T) {
	ev := sampleEvent()
	ev.PrevHash = []byte{0xDE, 0xAD, 0xBE, 0xEF}
	ev.EventHash = []byte{0xCA, 0xFE, 0xBA, 0xBE}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []events.Event{ev})
	}))
	defer srv.Close()

	stdout, err := execExport(t, cli.Deps{HTTPClient: srv.Client()},
		"--server-url", srv.URL, "--token", "test-token", "-o", "json")
	require.NoError(t, err, "export returned error: %v", err)

	var got []events.Event
	err = json.Unmarshal([]byte(stdout), &got)
	require.NoError(t, err, "failed to unmarshal -o json output: %v\noutput: %s", err, stdout)
	require.Len(t, got, 1, "expected 1 event, got %d", len(got))
	assert.Equal(t, ev.PrevHash, got[0].PrevHash, "PrevHash = %x, want %x", got[0].PrevHash, ev.PrevHash)
	assert.Equal(t, ev.EventHash, got[0].EventHash, "EventHash = %x, want %x", got[0].EventHash, ev.EventHash)
}

func testExportTableOutputHasRowPerEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []events.Event{sampleEvent(), sampleEvent()})
	}))
	defer srv.Close()

	stdout, err := execExport(t, cli.Deps{HTTPClient: srv.Client()},
		"--server-url", srv.URL, "--token", "test-token", "-o", "table")
	require.NoError(t, err, "export returned error: %v", err)

	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	// Expect at least a header row plus one row per event.
	require.GreaterOrEqual(t, len(lines), 3,
		"expected a header row + 2 event rows, got %d lines: %q", len(lines), stdout)
}

func testExportWritesToOutFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []events.Event{sampleEvent()})
	}))
	defer srv.Close()

	outPath := filepath.Join(t.TempDir(), "export.json")
	stdout, err := execExport(t, cli.Deps{HTTPClient: srv.Client()},
		"--server-url", srv.URL, "--token", "test-token", "-o", "json", "--out", outPath)
	require.NoError(t, err, "export returned error: %v", err)
	assert.Empty(t, stdout, "expected no stdout when --out is set, got %q", stdout)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err, "expected --out file to be written: %v", err)
	var got []events.Event
	err = json.Unmarshal(data, &got)
	require.NoError(t, err, "failed to unmarshal --out file contents: %v", err)
	require.Len(t, got, 1, "expected 1 event in --out file, got %d", len(got))
}
