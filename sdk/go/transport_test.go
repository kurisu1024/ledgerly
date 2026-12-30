package ledgerly_test

import (
	"testing"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/require"
)

func TestNewHandlerTransport(t *testing.T) {
	t.Run("HTTPSEventsURLAccepted", testNewHandlerTransportHTTPSEventsURLAccepted)
	t.Run("PlainHTTPEventsURLRejected", testNewHandlerTransportPlainHTTPEventsURLRejected)
	t.Run("PlainHTTPRulesURLRejected", testNewHandlerTransportPlainHTTPRulesURLRejected)
	t.Run("PlainHTTPWithInsecureOptInAccepted", testNewHandlerTransportPlainHTTPWithInsecureOptInAccepted)
	t.Run("PlainHTTPLoopbackAcceptedWithoutOptIn", testNewHandlerTransportPlainHTTPLoopbackAcceptedWithoutOptIn)
	t.Run("NonHTTPSchemeRejected", testNewHandlerTransportNonHTTPSchemeRejected)
}

func testNewHandlerTransportHTTPSEventsURLAccepted(t *testing.T) {
	h, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithEventsURL("https://ledgerly.example.com/v1/events"),
	)
	require.NoError(t, err, "expected an https events URL to be accepted, got %v", err)
	_ = h
}

func testNewHandlerTransportPlainHTTPEventsURLRejected(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithEventsURL("http://ledgerly.example.com/v1/events"),
	)
	require.Error(t, err, "expected a plain-http events URL to a non-loopback host to be rejected, got nil")
	require.Contains(t, err.Error(), "WithInsecureHTTP",
		"expected the rejection to point at the WithInsecureHTTP opt-in, got %q", err)
}

func testNewHandlerTransportPlainHTTPRulesURLRejected(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithRulesURL("http://ledgerly.example.com/v1/rules"),
	)
	require.Error(t, err, "expected a plain-http rules URL to a non-loopback host to be rejected, got nil")
}

func testNewHandlerTransportPlainHTTPWithInsecureOptInAccepted(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithEventsURL("http://ledgerly.example.com/v1/events"),
		ledgerly.WithInsecureHTTP(),
	)
	require.NoError(t, err, "expected a plain-http events URL with WithInsecureHTTP to be accepted, got %v", err)
}

func testNewHandlerTransportPlainHTTPLoopbackAcceptedWithoutOptIn(t *testing.T) {
	for _, url := range []string{
		"http://localhost:8080/v1/events",
		"http://127.0.0.1:8080/v1/events",
		"http://[::1]:8080/v1/events",
	} {
		_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
			ledgerly.WithBufferDir(t.TempDir()),
			ledgerly.WithEventsURL(url),
		)
		require.NoError(t, err,
			"expected the loopback dev-flow URL %q to be accepted without WithInsecureHTTP, got %v", url, err)
	}
}

func testNewHandlerTransportNonHTTPSchemeRejected(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true),
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithEventsURL("ftp://ledgerly.example.com/v1/events"),
	)
	require.Error(t, err, "expected a non-http(s) events URL to be rejected, got nil")
}
