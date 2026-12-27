package omacove

import (
	"os"
	"strings"
	"testing"
)

// The bundle route binds a page to a widget only when the script it serves calls the
// runtime's register function, so that call and the runtime's global must use the same name.
func TestBundleRegisterCallMatchesRuntime(t *testing.T) {
	src, err := os.ReadFile("widgetrt/runtime.js")
	if err != nil {
		t.Fatal(err)
	}
	global := strings.TrimSuffix(widgetRegisterCall, ".register(")
	if !strings.Contains(string(src), global+" = {") || !strings.Contains(string(src), "register: function") {
		t.Fatalf("runtime.js does not define %s.register, which bundles call as %q", global, widgetRegisterCall)
	}
}
