package cli_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func execToken(t *testing.T, deps cli.Deps, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := cli.NewRootCmd(deps)
	root.SetArgs(append([]string{"token"}, args...))

	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)

	err = root.Execute()
	return out.String(), errOut.String(), err
}

func fixedNow(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func TestTokenCommand(t *testing.T) {
	t.Run("PrintsToken", testTokenCommandPrintsToken)
	t.Run("RejectsExcessiveTTL", testTokenCommandRejectsExcessiveTTL)
}

func testTokenCommandPrintsToken(t *testing.T) {
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	tenantID := uuid.New().String()

	stdout, _, err := execToken(t, cli.Deps{Now: fixedNow(now)}, "--tenant-id", tenantID, "--ttl", "2h")
	require.NoError(t, err, "token command returned error: %v", err)

	require.True(t, strings.HasSuffix(stdout, "\n"), "expected trailing newline on stdout, got %q", stdout)
	token := strings.TrimSuffix(stdout, "\n")
	require.NotContains(t, token, "\n", "expected exactly one line of output (bare token), got %q", stdout)

	parts := strings.Split(token, ".")
	require.Len(t, parts, 3, "expected a 3-part JWT, got %d parts: %q", len(parts), token)

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err, "failed to base64-decode header: %v", err)
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	err = json.Unmarshal(headerJSON, &header)
	require.NoError(t, err, "failed to unmarshal header: %v", err)
	assert.Equal(t, "RS256", header.Alg, "header.alg = %q, want RS256", header.Alg)

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err, "failed to base64-decode payload: %v", err)
	var claims struct {
		TenantID string `json:"tenant_id"`
		Iat      int64  `json:"iat"`
		Exp      int64  `json:"exp"`
	}
	err = json.Unmarshal(payloadJSON, &claims)
	require.NoError(t, err, "failed to unmarshal claims: %v", err)

	assert.Equal(t, tenantID, claims.TenantID, "claims.tenant_id = %q, want %q", claims.TenantID, tenantID)
	assert.Equal(t, now.Unix(), claims.Iat, "claims.iat = %d, want %d (injected Now)", claims.Iat, now.Unix())
	got, want := claims.Exp-claims.Iat, int64(2*time.Hour/time.Second)
	assert.Equal(t, want, got, "claims.exp - claims.iat = %d, want %d (--ttl 2h)", got, want)
}

func testTokenCommandRejectsExcessiveTTL(t *testing.T) {
	_, stderr, err := execToken(t, cli.Deps{Now: fixedNow(time.Now())}, "--ttl", "25h")
	require.Error(t, err, "expected --ttl 25h to be rejected")
	assert.False(t, !strings.Contains(strings.ToLower(err.Error()+stderr), "ttl") &&
		!strings.Contains(strings.ToLower(err.Error()+stderr), "24h"),
		"expected error to mention the ttl/24h limit, got err=%q stderr=%q", err, stderr)
}
