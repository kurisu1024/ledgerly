package service

// This file lists every private name the tests in package service_test reach.
// It is compiled only for tests.

// ListenAddr returns the address that Run listens on.
func (s *Service) ListenAddr() string {
	return s.conf.ListenAddr
}
