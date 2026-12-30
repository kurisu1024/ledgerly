package rules_test

// Server-side parity guard for the SDK conformance fixtures (issue #26,
// deep-plan D4). The fixtures at sdk/conformance/*.json are the shared
// matcher spec for every language SDK; this test pins their rule-list wire
// shape to what api/rules actually accepts, so an SDK's re-declared wire
// types can never silently drift from the server's.
//
// This is a decode/encode round-trip of the wire envelope only — it does
// NOT exercise ToDomain (tenant scoping + uuid.Parse), because fixture rule
// IDs are short mnemonic strings ("r1", "r2") for matcher-test readability,
// not real UUIDs. Schema-version acceptance is checked directly against
// domain.SchemaVersion instead.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	apirules "github.com/kurisu1024/ledgerly/api/rules"
	domain "github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/stretchr/testify/require"
)

func conformancePath(t *testing.T, name string) string {
	t.Helper()
	// api/rules -> repo root -> sdk/conformance
	return filepath.Join("..", "..", "sdk", "conformance", name)
}

func loadFixtureBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(conformancePath(t, name))
	require.NoError(t, err, "reading fixture %s: %v", name, err)
	return b
}

// matcherFixtureCase mirrors the shape of sdk/conformance/matcher.json well
// enough to pull out the embedded rule lists; the matcher-specific fields
// are irrelevant here.
type matcherFixtureCase struct {
	Name  string          `json:"name"`
	Rules []apirules.Rule `json:"rules"`
}

func TestConformanceFixtures(t *testing.T) {
	t.Run("MatcherRuleListsRoundTripThroughAPIRules", testConformanceFixturesMatcherRuleListsRoundTripThroughAPIRules)
	t.Run("EnvelopeSchemaVersionMatchesServerRefusalRule", testConformanceFixturesEnvelopeSchemaVersionMatchesServerRefusalRule)
}

func testConformanceFixturesMatcherRuleListsRoundTripThroughAPIRules(t *testing.T) {
	raw := loadFixtureBytes(t, "matcher.json")

	var cases []matcherFixtureCase
	err := json.Unmarshal(raw, &cases)
	require.NoError(t, err, "decoding sdk/conformance/matcher.json: %v", err)
	require.NotEmpty(t, cases, "expected at least one matcher conformance case, got none")

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, rule := range c.Rules {
				require.Equal(t, domain.SchemaVersion, rule.SchemaVersion,
					"rule %q: fixture schema-version %d does not match server domain.SchemaVersion %d", rule.ID, rule.SchemaVersion, domain.SchemaVersion)
			}

			encoded, err := json.Marshal(c.Rules)
			require.NoError(t, err, "re-encoding fixture rule list: %v", err)

			var roundTripped []apirules.Rule
			err = json.Unmarshal(encoded, &roundTripped)
			require.NoError(t, err, "decoding re-encoded fixture rule list: %v", err)

			require.Len(t, roundTripped, len(c.Rules),
				"expected %d rules to round-trip, got %d", len(c.Rules), len(roundTripped))
			for i := range c.Rules {
				require.Equal(t, c.Rules[i], roundTripped[i],
					"rule %d did not round-trip: want %+v, got %+v", i, c.Rules[i], roundTripped[i])
			}
		})
	}
}

// envelopeFixtureCase mirrors sdk/conformance/envelope.json.
type envelopeFixtureCase struct {
	Name     string            `json:"name"`
	Envelope apirules.RuleList `json:"envelope"`
	Accepted bool              `json:"accepted"`
}

func testConformanceFixturesEnvelopeSchemaVersionMatchesServerRefusalRule(t *testing.T) {
	raw := loadFixtureBytes(t, "envelope.json")

	var cases []envelopeFixtureCase
	err := json.Unmarshal(raw, &cases)
	require.NoError(t, err, "decoding sdk/conformance/envelope.json: %v", err)
	require.NotEmpty(t, cases, "expected at least one envelope conformance case, got none")

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			accepted := c.Envelope.SchemaVersion == domain.SchemaVersion
			require.Equal(t, c.Accepted, accepted,
				"envelope schema-version %d: fixture says accepted=%v, server rule (== %d) says %v", c.Envelope.SchemaVersion, c.Accepted, domain.SchemaVersion, accepted)

			encoded, err := json.Marshal(c.Envelope)
			require.NoError(t, err, "re-encoding fixture envelope: %v", err)
			var roundTripped apirules.RuleList
			err = json.Unmarshal(encoded, &roundTripped)
			require.NoError(t, err, "decoding re-encoded fixture envelope: %v", err)
			require.Equal(t, c.Envelope.SchemaVersion, roundTripped.SchemaVersion,
				"envelope schema-version did not round-trip: want %d, got %d", c.Envelope.SchemaVersion, roundTripped.SchemaVersion)
		})
	}
}
