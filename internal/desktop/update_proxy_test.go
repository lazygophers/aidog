package desktop

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/egoist/mygo/netproxy"
)

// Update downloads go through the proxy set in the system settings, not only the environment's.
func TestUpdateClientUsesSystemProxy(t *testing.T) {
	tr, ok := updateClient.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil || reflect.ValueOf(tr.Proxy).Pointer() != reflect.ValueOf(netproxy.Proxy).Pointer() {
		t.Fatalf("update client transport %T does not use netproxy.Proxy", updateClient.Transport)
	}
}
