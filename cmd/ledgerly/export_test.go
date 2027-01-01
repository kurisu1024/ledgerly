package main

// This file lists every private name the tests in package main_test reach.
// It is compiled only for tests.

// Main runs the server program.
func Main() {
	main()
}

// RunService runs the server program's body with the given listen address.
func RunService(listenAddr string) error {
	return runService(listenAddr)
}
