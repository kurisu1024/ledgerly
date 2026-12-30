package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurisu1024/ledgerly/api/events"
	"github.com/kurisu1024/ledgerly/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func execEvents(t *testing.T, deps cli.Deps, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := cli.NewRootCmd(deps)
	root.SetArgs(append([]string{"events"}, args...))

	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)

	err = root.Execute()
	return out.String(), errOut.String(), err
}

func sampleEvent() events.Event {
	return events.Event{
		TenantID: "11111111-1111-1111-1111-111111111111",
		Action:   "project.create",
		Actor:    map[string]string{"id": "user-1", "type": "user"},
		Resource: map[string]string{"type": "project", "id": "proj-1"},
	}
}

func TestEventsPost(t *testing.T) {
	t.Run("Success", testEventsPostSuccess)
	t.Run("FromStdin", testEventsPostFromStdin)
	t.Run("QueueFull", testEventsPostQueueFull)
	t.Run("MissingTokenErrorsBeforeHTTP", testEventsPostMissingTokenErrorsBeforeHTTP)
}

func testEventsPostSuccess(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/events", r.URL.Path, "unexpected request: %s %s", r.Method, r.URL.Path)
		assert.Equal(t, http.MethodPost, r.Method, "unexpected request: %s %s", r.Method, r.URL.Path)
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		err := json.Unmarshal(body, &gotBody)
		assert.NoError(t, err, "failed to unmarshal posted body: %v", err)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(t, w, sampleEvent())
	}))
	defer srv.Close()

	payload, _ := json.Marshal(sampleEvent())

	stdout, _, err := execEvents(t, cli.Deps{HTTPClient: srv.Client()},
		"post", "--server-url", srv.URL, "--token", "test-token", "--file", writeTempFile(t, payload))
	require.NoError(t, err, "events post returned error: %v", err)

	assert.Equal(t, "Bearer test-token", gotAuth, "Authorization header = %q, want %q", gotAuth, "Bearer test-token")
	assert.Contains(t, gotBody, "tenant-id",
		"expected kebab-case %q key in posted body, got keys %v", "tenant-id", keysOf(gotBody))
	assert.NotContains(t, gotBody, "tenant_id", "posted body must not use snake_case tenant_id key")

	lower := strings.ToLower(stdout)
	assert.Contains(t, lower, "accepted", "expected stdout to mention 'accepted', got %q", stdout)
	assert.NotContains(t, lower, "persisted",
		"stdout must not claim the event was persisted/stored (202 is async), got %q", stdout)
	assert.NotContains(t, lower, "stored",
		"stdout must not claim the event was persisted/stored (202 is async), got %q", stdout)
}

func testEventsPostFromStdin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		writeJSON(t, w, sampleEvent())
	}))
	defer srv.Close()

	payload, _ := json.Marshal(sampleEvent())

	root := cli.NewRootCmd(cli.Deps{HTTPClient: srv.Client()})
	root.SetArgs([]string{"events", "post", "--server-url", srv.URL, "--token", "test-token"})
	root.SetIn(bytes.NewReader(payload))
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)

	err := root.Execute()
	require.NoError(t, err, "events post from stdin returned error: %v", err)
	assert.Contains(t, strings.ToLower(out.String()), "accepted",
		"expected stdout to mention 'accepted', got %q", out.String())
}

func testEventsPostQueueFull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Event queue is full", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	payload, _ := json.Marshal(sampleEvent())

	_, stderr, err := execEvents(t, cli.Deps{HTTPClient: srv.Client()},
		"post", "--server-url", srv.URL, "--token", "test-token", "--file", writeTempFile(t, payload))
	require.Error(t, err, "expected non-zero exit when server returns 503")
	require.False(t, stderr == "" && err.Error() == "", "expected an error message on 503")
}

func testEventsPostMissingTokenErrorsBeforeHTTP(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()

	payload, _ := json.Marshal(sampleEvent())

	_, _, err := execEvents(t, cli.Deps{HTTPClient: srv.Client()},
		"post", "--server-url", srv.URL, "--file", writeTempFile(t, payload))
	require.Error(t, err, "expected an error when no token is configured")
	require.False(t, called, "expected no HTTP request to be made when token is missing")
}

func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
