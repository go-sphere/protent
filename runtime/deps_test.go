package runtime_test

import (
	"os/exec"
	"strings"
	"testing"
)

// A service that uses the runtime or the generator chooses its own database
// driver, and does not get ent with its code generator.
func TestDependencies(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-test", "github.com/go-sphere/protent/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for path := range strings.Lines(string(out)) {
		for _, banned := range []string{"entgo.io/", "modernc.org/", "github.com/go-sql-driver/"} {
			if strings.HasPrefix(path, banned) {
				t.Errorf("the module imports %s", strings.TrimSpace(path))
			}
		}
	}
}
