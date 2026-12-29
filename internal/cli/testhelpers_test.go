package cli_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTempFile writes data to a temp file and returns its path, cleaned up
// automatically when the test ends.
func writeTempFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.json")
	err := os.WriteFile(path, data, 0o600)
	require.NoError(t, err, "failed to write temp file: %v", err)
	return path
}

// writeJSON encodes v as the test server's response and fails the test if it cannot.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	err := json.NewEncoder(w).Encode(v)
	assert.NoError(t, err, "encode test response: %v", err)
}
