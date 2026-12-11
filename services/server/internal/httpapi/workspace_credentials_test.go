package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestProtectedCredentialTransport(t *testing.T) {
	for _, tc := range []struct {
		host, remote string
		allowed      bool
	}{{"localhost:8080", "127.0.0.1:1234", true}, {"[::1]:8080", "[::1]:1234", true}, {"public.test", "127.0.0.1:1234", false}, {"localhost", "172.18.0.2:1234", false}} {
		r := httptest.NewRequest("PUT", "http://"+tc.host+"/", nil)
		r.RemoteAddr = tc.remote
		if protectedCredentialTransport(r) != tc.allowed {
			t.Fatalf("transport %s %s", tc.host, tc.remote)
		}
	}
}
