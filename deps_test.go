package orm_test

import (
	"os/exec"
	"strings"
	"testing"
)

// The code generator of ent is for the plugin only: a service that uses the
// runtime must not link it.
func TestRuntimeDoesNotImportEntc(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for path := range strings.Lines(string(out)) {
		if strings.HasPrefix(path, "entgo.io/ent/entc") {
			t.Errorf("the runtime imports %s", strings.TrimSpace(path))
		}
	}
}
