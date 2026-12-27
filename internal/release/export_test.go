package release

import (
	"net/http/httptest"
	"testing"
	"time"
)

// SetStallTimeout changes it for a test.
func SetStallTimeout(t *testing.T, timeout time.Duration) {
	before := stallTimeout
	stallTimeout = timeout
	t.Cleanup(func() { stallTimeout = before })
}

// TrustServer accepts the certificate of a test server.
func TrustServer(t *testing.T, server *httptest.Server) {
	noDowngrade.Transport = server.Client().Transport
	t.Cleanup(func() { noDowngrade.Transport = nil })
}
