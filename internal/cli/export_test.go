package cli

// This file lists every private name the tests in package cli_test reach.
// It is compiled only for tests.

// ServerURLFromFlag returns the server URL that a connection resolves when
// --server-url holds flag.
func ServerURLFromFlag(flag string) string {
	return (&connection{serverURLFlag: flag}).serverURL()
}

// TokenFromFlag returns the token that a connection resolves when --token
// holds flag.
func TokenFromFlag(flag string) string {
	return (&connection{tokenFlag: flag}).token()
}
