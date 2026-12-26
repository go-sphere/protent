package integration_test

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the golden files of TestEnt2Protent")

// TestEnt2Protent converts schemas of ent, compares the protos and what the command
// reports with testdata, and generates a client from each. "make generate" updates the
// files.
func TestEnt2Protent(t *testing.T) {
	const dir = "testdata/ent2protent"
	for _, tt := range []struct {
		name, schema string
		dialects     []string
	}{
		{"people", dir + "/schema", []string{"mysql", "postgres", "sqlite3"}},
		// Without MySQL, a string has no limit.
		{"entdb", "entdb/schema", []string{"sqlite3"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			got := filepath.Join(tmp, "out.proto")
			args := []string{
				"run", "github.com/go-sphere/protent/cmd/ent2protent",
				"-schema", tt.schema, "-package", tt.name + ".v1", "-go_package", "example.com/" + tt.name, "-o", got,
			}
			for _, d := range tt.dialects {
				args = append(args, "-dialect", d)
			}
			cmd := exec.CommandContext(t.Context(), "go", args...)
			var report strings.Builder
			cmd.Stderr = &report
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, report.String())
			}
			proto, err := os.ReadFile(got)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, filepath.Join(dir, tt.name, "v1", tt.name+".proto"), string(proto))
			// Before it, go run reports the modules that it downloads.
			_, notes, ok := strings.Cut(report.String(), "Parameters of ")
			if !ok {
				t.Fatalf("no parameters in the report:\n%s", report.String())
			}
			golden(t, filepath.Join(dir, tt.name+".txt"), "Parameters of "+notes)

			opts := []string{"import_path=example.com/" + tt.name + "/db"}
			for line := range strings.Lines(notes) {
				if param := strings.TrimSpace(strings.TrimPrefix(line, "  - ")); strings.HasPrefix(param, "dialect=") || strings.HasPrefix(param, "func.") {
					opts = append(opts, param)
				}
			}
			template, err := json.Marshal(map[string]any{
				"version": "v2",
				"plugins": []any{map[string]any{
					"local": []string{"go", "run", "./cmd/protoc-gen-protent"}, "out": tmp, "strategy": "all", "opt": opts,
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			module := "internal/integration/" + dir
			cmd = exec.CommandContext(t.Context(), "buf", "generate", module, "--path", module+"/"+tt.name, "--template", string(template))
			cmd.Dir = "../.."
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("the plugin rejects the proto: %v\n%s", err, out)
			}
		})
	}
}

func golden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the output; run make generate and read the diff. Got:\n%s", path, got)
	}
}
