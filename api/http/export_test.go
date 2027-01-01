package http

import (
	"context"
	"net/http"
)

// This file lists every private name the tests in package http_test reach.
// It is compiled only for tests.

// AuthMiddleware wraps next with the server's token check.
func (t *Server) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return t.authMiddleware(next)
}

// GetSubject returns the token's sub claim that authMiddleware stored in ctx.
func GetSubject(ctx context.Context) (string, error) {
	return getSubject(ctx)
}

// WithDefaults checks conf and fills its zero fields, as New does.
func (conf Config) WithDefaults() (Config, error) {
	return conf.withDefaults()
}
