package integration_test

import (
	stdsql "database/sql"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/entdb"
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
			if tt.name == "entdb" {
				if strings.Contains(string(proto), "enum SampleOptStatus") {
					t.Errorf("expected SampleOptStatus to be deduplicated into SampleStatus:\n%s", proto)
				}
				if !strings.Contains(string(proto), "optional SampleStatus opt_status") {
					t.Errorf("expected opt_status to reuse SampleStatus:\n%s", proto)
				}
			}
			// Before it, go run reports the modules that it downloads.
			_, notes, ok := strings.Cut(report.String(), "Parameters of ")
			if !ok {
				t.Fatalf("no parameters in the report:\n%s", report.String())
			}
			if !strings.Contains(notes, "buf.gen.yaml snippet:") {
				t.Errorf("expected buf.gen.yaml snippet in stderr:\n%s", notes)
			}
			if !strings.Contains(notes, "protent.WithoutForeignKeys()") {
				t.Errorf("expected protent.WithoutForeignKeys() note in stderr:\n%s", notes)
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

func TestEnt2ProtentCheckDSNAndTakeover(t *testing.T) {
	if !onSQLite {
		t.Skip("ent2protent SQLite takeover test runs in SQLite mode")
	}
	ctx := t.Context()

	// 1. Seed a SQLite database using Ent's generated client.
	dbFile := filepath.Join(t.TempDir(), "ent.db")
	dsn := "file:" + dbFile + "?_pragma=foreign_keys(1)"
	pool, err := stdsql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	entClient := entdb.NewClient(entdb.Driver(entsql.OpenDB("sqlite3", pool)))
	if err := entClient.Schema.Create(ctx); err != nil {
		_ = pool.Close()
		t.Fatal(err)
	}
	adminRow := must[*entdb.Admin](t)(entClient.Admin.Create().
		SetID(101).
		SetUsername("alice").
		SetPassword("secret").
		SetRoles([]string{"owner"}).
		Save(ctx))
	parentRow := must[*entdb.Sample](t)(entClient.Sample.Create().
		SetCode("parent").
		SetI32(1).
		SetI64(2).
		SetU32(3).
		SetU64(4).
		SetF32(1.5).
		SetF64(2.5).
		SetNums([]int64{10}).
		SetStatus("paid").
		Save(ctx))
	childRow := must[*entdb.Sample](t)(entClient.Sample.Create().
		SetCode("child").
		SetI32(5).
		SetI64(6).
		SetU32(7).
		SetU64(8).
		SetF32(3.5).
		SetF64(4.5).
		SetNums([]int64{20}).
		SetStatus("closed").
		SetOptStatus("paid").
		SetProfile(&dbpb.Profile{Bio: "bio", Score: 99}).
		SetParentID(parentRow.ID).
		Save(ctx))
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Run ent2protent with -check-dsn against the Ent DB copy.
	workDir, err := os.MkdirTemp(".", "ent2protent-takeover-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })

	protoDir := filepath.Join(workDir, "proto", "entdb", "v1")
	if err := os.MkdirAll(protoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	protoOut := filepath.Join(protoDir, "entdb.proto")
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		t.Fatal(err)
	}
	basePkg := "github.com/go-sphere/protent/internal/integration/" + filepath.Base(absWorkDir)

	cmd := exec.CommandContext(ctx, "go", "run", "github.com/go-sphere/protent/cmd/ent2protent",
		"-schema", "entdb/schema",
		"-package", "entdb.v1",
		"-go_package", basePkg+"/api/entdb/v1;entdbv1",
		"-import_path", basePkg+"/db",
		"-dialect", "sqlite3",
		"-o", protoOut,
		"-check-dsn", dsn,
		"-proto-root", "proto",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("ent2protent -check-dsn failed: %v\n%s", err, stderr.String())
	}
	report := stderr.String()
	for _, want := range []string{
		"buf.gen.yaml snippet:",
		"Compatibility pre-check (sqlite3):",
		"HasDrift: true",
		"Migration SQL:",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q in ent2protent report:\n%s", want, report)
		}
	}

	// 2b. Verify -o inside -proto-root (alongside custom import dbpb/db.proto) works with -check-dsn.
	inRoot := filepath.Join(t.TempDir(), "proto")
	inRootDBPB := filepath.Join(inRoot, "dbpb")
	if err := os.MkdirAll(inRootDBPB, 0o755); err != nil {
		t.Fatal(err)
	}
	dbpbSrc, err := os.ReadFile(filepath.Join("proto", "dbpb", "db.proto"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inRootDBPB, "db.proto"), dbpbSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	inRootOutDir := filepath.Join(inRoot, "entdb", "v1")
	if err := os.MkdirAll(inRootOutDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inRootOut := filepath.Join(inRootOutDir, "entdb.proto")
	inRootCmd := exec.CommandContext(ctx, "go", "run", "github.com/go-sphere/protent/cmd/ent2protent",
		"-schema", "entdb/schema",
		"-package", "entdb.v1",
		"-go_package", basePkg+"/api/entdb/v1;entdbv1",
		"-import_path", basePkg+"/db",
		"-dialect", "sqlite3",
		"-o", inRootOut,
		"-check-dsn", dsn,
		"-proto-root", inRoot,
	)
	var inRootStderr strings.Builder
	inRootCmd.Stderr = &inRootStderr
	if err := inRootCmd.Run(); err != nil {
		t.Fatalf("ent2protent -o inside -proto-root with -check-dsn failed: %v\n%s", err, inRootStderr.String())
	}

	// 2c. Verify missing SQLite file returns error and does not create an empty DB file.
	missingFile := filepath.Join(t.TempDir(), "does-not-exist.db")
	missingCmd := exec.CommandContext(ctx, "go", "run", "github.com/go-sphere/protent/cmd/ent2protent",
		"-schema", "entdb/schema",
		"-package", "entdb.v1",
		"-dialect", "sqlite3",
		"-check-dsn", "file:"+missingFile+"?_pragma=foreign_keys(1)",
	)
	if out, err := missingCmd.CombinedOutput(); err == nil {
		t.Fatalf("expected -check-dsn to fail on missing SQLite file, got success:\n%s", out)
	}
	if _, err := os.Stat(missingFile); !os.IsNotExist(err) {
		t.Fatalf("missing SQLite file should not be created by -check-dsn (stat err = %v)", err)
	}

	// 3. Verify -check-dsn fails when an integer status column holds numbers incompatible with enum_string.
	badFile := filepath.Join(t.TempDir(), "bad.db")
	origBytes, err := os.ReadFile(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, origBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	badPool, err := stdsql.Open("sqlite", "file:"+badFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"PRAGMA foreign_keys = off",
		"CREATE TABLE samples_bad (id integer PRIMARY KEY, code text NOT NULL UNIQUE, status integer NOT NULL DEFAULT 1)",
		"INSERT INTO samples_bad (id, code, status) VALUES (1, 'x', 1)",
		"DROP TABLE samples",
		"ALTER TABLE samples_bad RENAME TO samples",
	} {
		if _, err := badPool.ExecContext(ctx, stmt); err != nil {
			_ = badPool.Close()
			t.Fatal(err)
		}
	}
	_ = badPool.Close()
	badCmd := exec.CommandContext(ctx, "go", "run", "github.com/go-sphere/protent/cmd/ent2protent",
		"-schema", "entdb/schema",
		"-package", "entdb.v1",
		"-dialect", "sqlite3",
		"-check-dsn", "file:"+badFile,
	)
	if out, err := badCmd.CombinedOutput(); err == nil {
		t.Fatalf("expected -check-dsn to fail on incompatible integer enum column, got success:\n%s", out)
	}

	// 4. Generate Go + protent client from the converted .proto and execute full takeover:
	// PlanMigration -> WriteMigration -> Migrate -> verify rows -> second PlanMigration HasDrift == false.
	protentProto, err := os.ReadFile(filepath.Join("..", "..", "proto", "sphere", "protent", "protent.proto"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "proto", "sphere", "protent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "proto", "sphere", "protent", "protent.proto"), protentProto, 0o644); err != nil {
		t.Fatal(err)
	}
	dbpbProto, err := os.ReadFile(filepath.Join("proto", "dbpb", "db.proto"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "proto", "dbpb"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "proto", "dbpb", "db.proto"), dbpbProto, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "proto", "buf.yaml"), []byte("version: v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	template, err := json.Marshal(map[string]any{
		"version": "v2",
		"plugins": []any{
			map[string]any{
				"local": []string{"go", "run", "google.golang.org/protobuf/cmd/protoc-gen-go"},
				"out":   filepath.Join(absWorkDir, "api"),
				"opt":   []string{"paths=source_relative"},
			},
			map[string]any{
				"local":    []string{"go", "run", "./cmd/protoc-gen-protent"},
				"out":      filepath.Join(absWorkDir, "db"),
				"strategy": "all",
				"opt":      []string{"import_path=" + basePkg + "/db", "dialect=sqlite3"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	genCmd := exec.CommandContext(ctx, "buf", "generate", filepath.Join(absWorkDir, "proto"),
		"--path", filepath.Join(absWorkDir, "proto", "entdb", "v1", "entdb.proto"),
		"--template", string(template),
	)
	genCmd.Dir = "../.."
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("buf generate failed: %v\n%s", err, out)
	}

	takeoverMain := `package main

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent/ent/dialect/sql"
	"` + basePkg + `/db"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	pool, err := stdsql.Open("sqlite", os.Getenv("TAKEOVER_DSN"))
	if err != nil {
		return err
	}
	defer func() { _ = pool.Close() }()
	client := db.NewClient(sql.OpenDB("sqlite3", pool))

	plan1, err := client.PlanMigration(ctx)
	if err != nil {
		return fmt.Errorf("plan1: %w", err)
	}
	if !plan1.HasDrift {
		return fmt.Errorf("expected initial drift before takeover")
	}
	var script bytes.Buffer
	if err := client.WriteMigration(ctx, &script); err != nil {
		return fmt.Errorf("WriteMigration: %w", err)
	}
	if script.Len() == 0 {
		return fmt.Errorf("expected non-empty migration script")
	}
	if err := client.Migrate(ctx); err != nil {
		return fmt.Errorf("Migrate: %w", err)
	}
	plan2, err := client.PlanMigration(ctx)
	if err != nil {
		return fmt.Errorf("plan2: %w", err)
	}
	if plan2.HasDrift {
		return fmt.Errorf("expected HasDrift=false after takeover, got %+v", plan2)
	}
	a, err := client.Admin.Get(ctx, ` + strconv.FormatInt(adminRow.ID, 10) + `)
	if err != nil || a.Username != "alice" {
		return fmt.Errorf("Admin.Get: %v, %v", a, err)
	}
	s, err := client.Sample.Get(ctx, ` + strconv.FormatInt(childRow.ID, 10) + `)
	if err != nil || s.Code != "child" || s.GetParentId() != ` + strconv.FormatInt(parentRow.ID, 10) + ` || s.Profile.GetBio() != "bio" {
		return fmt.Errorf("Sample.Get: %v, %v", s, err)
	}
	return nil
}
`
	cmdDir := filepath.Join(workDir, "cmd")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(cmdDir, "main.go")
	if err := os.WriteFile(mainFile, []byte(takeoverMain), 0o644); err != nil {
		t.Fatal(err)
	}
	runCmd := exec.CommandContext(ctx, "go", "run", mainFile)
	runCmd.Env = append(os.Environ(), "TAKEOVER_DSN="+dsn)
	if out, err := runCmd.CombinedOutput(); err != nil {
		t.Fatalf("takeover verification failed: %v\n%s", err, out)
	}
}
