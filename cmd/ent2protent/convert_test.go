package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnumDeduplication(t *testing.T) {
	s := &schema{
		Package: "example.com/app/ent/schema",
		Tables: []*table{
			{
				Name:    "orders",
				Message: "Order",
				Columns: []*column{
					{Name: "id", Field: "id", Type: "int64"},
					{Name: "status", Field: "status", Type: "enum", Enums: []string{"paid", "closed"}, HasDefault: true, Default: "paid"},
					{Name: "opt_status", Field: "opt_status", Type: "enum", Enums: []string{"paid", "closed"}, Nullable: true},
				},
			},
			{
				Name:    "invoices",
				Message: "Invoice",
				Columns: []*column{
					{Name: "id", Field: "id", Type: "int64"},
					{Name: "state", Field: "state", Type: "enum", Enums: []string{"closed", "paid"}, HasDefault: true, Default: "closed"},
					{Name: "extra_status", Field: "extra_status", Type: "enum", Enums: []string{"paid", "closed", "pending"}},
				},
			},
		},
	}
	res := convert(s, options{
		Package:  "shop.v1",
		Dialects: []string{"sqlite3"},
	})

	if count := strings.Count(res.Proto, "enum "); count != 2 {
		t.Fatalf("emitted %d enums, want 2:\n%s", count, res.Proto)
	}
	if !strings.Contains(res.Proto, "enum OrderStatus {") {
		t.Errorf("expected OrderStatus enum:\n%s", res.Proto)
	}
	if strings.Contains(res.Proto, "enum OrderOptStatus") || strings.Contains(res.Proto, "enum InvoiceState") {
		t.Errorf("duplicate same-value-set enums were emitted:\n%s", res.Proto)
	}
	if !strings.Contains(res.Proto, "enum InvoiceExtraStatus {") {
		t.Errorf("expected distinct InvoiceExtraStatus enum:\n%s", res.Proto)
	}
	// First occurrence order (paid=1, closed=2) must be preserved.
	paidIdx := strings.Index(res.Proto, "ORDER_STATUS_PAID = 1")
	closedIdx := strings.Index(res.Proto, "ORDER_STATUS_CLOSED = 2")
	if paidIdx < 0 || closedIdx < 0 || paidIdx > closedIdx {
		t.Errorf("first occurrence order not preserved:\n%s", res.Proto)
	}
	// Second occurrence on Invoice reuses OrderStatus and its enum value prefix.
	if !strings.Contains(res.Proto, "OrderStatus state = 2") || !strings.Contains(res.Proto, `default: "ORDER_STATUS_CLOSED"`) {
		t.Errorf("Invoice.state did not reuse OrderStatus:\n%s", res.Proto)
	}
	if !strings.Contains(res.Proto, "optional OrderStatus opt_status = 3;") {
		t.Errorf("Order.opt_status did not reuse OrderStatus:\n%s", res.Proto)
	}
}

func TestBufGenYAMLAndNotes(t *testing.T) {
	s := &schema{
		Package: "example.com/app/ent/schema",
		Tables: []*table{
			{
				Name:    "users",
				Message: "User",
				Columns: []*column{
					{Name: "id", Field: "id", Type: "int64"},
				},
			},
			{
				Name:    "orders",
				Message: "Order",
				Columns: []*column{
					{Name: "id", Field: "id", Type: "int64"},
					{Name: "user_id", Field: "user_id", Type: "int64", References: "User", OnDelete: "CASCADE"},
				},
			},
		},
	}

	t.Run("default import_path from go_package", func(t *testing.T) {
		res := convert(s, options{
			Package:   "shop.v1",
			GoPackage: "github.com/acme/app/api/shop/v1;shopv1",
			Dialects:  []string{"mysql", "postgres"},
		})
		for _, want := range []string{
			"version: v2\n",
			"plugins:\n",
			"protoc-gen-go",
			"protoc-gen-protent",
			"strategy: all\n",
			"      - import_path=github.com/acme/app/api/shop/v1/internal/pkg/database/db\n",
			"      - dialect=mysql\n",
			"      - dialect=postgres\n",
		} {
			if !strings.Contains(res.BufGenYAML, want) {
				t.Errorf("BufGenYAML missing %q:\n%s", want, res.BufGenYAML)
			}
		}
		joinedNotes := strings.Join(res.Notes, "\n")
		if !strings.Contains(joinedNotes, "protent.WithoutForeignKeys()") {
			t.Errorf("notes missing protent.WithoutForeignKeys():\n%s", joinedNotes)
		}
		if strings.Contains(joinedNotes, "WithForeignKeys(false)") {
			t.Errorf("notes still contain stale WithForeignKeys(false):\n%s", joinedNotes)
		}
	})

	t.Run("default import_path without go_package", func(t *testing.T) {
		res := convert(s, options{
			Package:  "shop.v1",
			Dialects: []string{"sqlite3"},
		})
		if !strings.Contains(res.BufGenYAML, "      - import_path=example.com/app/internal/pkg/database/db\n") {
			t.Errorf("BufGenYAML = %s", res.BufGenYAML)
		}
	})

	t.Run("explicit import_path", func(t *testing.T) {
		res := convert(s, options{
			Package:    "shop.v1",
			GoPackage:  "github.com/acme/app/api/shop/v1",
			ImportPath: "github.com/acme/app/internal/db",
			Dialects:   []string{"sqlite3"},
		})
		if !strings.Contains(res.BufGenYAML, "      - import_path=github.com/acme/app/internal/db\n") {
			t.Errorf("BufGenYAML = %s", res.BufGenYAML)
		}
	})
}

func TestResolveCheckDialect(t *testing.T) {
	tests := []struct {
		name         string
		dsn          string
		checkDialect string
		dialects     []string
		want         string
		wantErr      string
	}{
		{name: "no dsn", dialects: []string{"sqlite3"}, want: ""},
		{name: "no dsn invalid dialect", checkDialect: "oracle", dialects: []string{"sqlite3"}, wantErr: "want mysql, postgres or sqlite3"},
		{name: "single dialect default", dsn: "file:test.db", dialects: []string{"sqlite3"}, want: "sqlite3"},
		{name: "multiple dialects missing check-dialect", dsn: "file:test.db", dialects: []string{"mysql", "sqlite3"}, wantErr: "-check-dialect is required"},
		{name: "multiple dialects explicit check-dialect", dsn: "file:test.db", checkDialect: "postgres", dialects: []string{"mysql", "postgres"}, want: "postgres"},
		{name: "invalid check-dialect", dsn: "file:test.db", checkDialect: "mssql", dialects: []string{"sqlite3"}, wantErr: "want mysql, postgres or sqlite3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveCheckDialect(tt.dsn, tt.checkDialect, tt.dialects)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunFlagValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{
		"-schema", "testdata",
		"-package", "shop.v1",
		"-dialect", "mysql",
		"-dialect", "sqlite3",
		"-check-dsn", "file:test.db",
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "-check-dialect is required") {
		t.Errorf("err = %v, want -check-dialect error", err)
	}

	stderr.Reset()
	err = run(t.Context(), []string{
		"-schema", "testdata",
		"-package", "shop.v1",
		"-dialect", "sqlite3",
		"-import_path", "example.com/my-db",
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "valid package name") {
		t.Errorf("err = %v, want valid package name error", err)
	}
}

func TestSelectDriver(t *testing.T) {
	tests := []struct {
		name    string
		dialect string
		modules []string
		want    driverSpec
		wantErr string
	}{
		{
			name:    "modernc sqlite preferred",
			dialect: "sqlite3",
			modules: []string{"github.com/mattn/go-sqlite3", "modernc.org/sqlite"},
			want:    driverSpec{ImportPath: "modernc.org/sqlite", DriverName: "sqlite", ProtentDialect: "sqlite3"},
		},
		{
			name:    "mattn sqlite fallback",
			dialect: "sqlite3",
			modules: []string{"github.com/mattn/go-sqlite3"},
			want:    driverSpec{ImportPath: "github.com/mattn/go-sqlite3", DriverName: "sqlite3", ProtentDialect: "sqlite3"},
		},
		{
			name:    "sqlite missing",
			dialect: "sqlite3",
			modules: []string{"github.com/go-sql-driver/mysql"},
			wantErr: "no SQLite driver found",
		},
		{
			name:    "mysql",
			dialect: "mysql",
			modules: []string{"github.com/go-sql-driver/mysql"},
			want:    driverSpec{ImportPath: "github.com/go-sql-driver/mysql", DriverName: "mysql", ProtentDialect: "mysql"},
		},
		{
			name:    "pgx preferred",
			dialect: "postgres",
			modules: []string{"github.com/lib/pq", "github.com/jackc/pgx/v5"},
			want:    driverSpec{ImportPath: "github.com/jackc/pgx/v5/stdlib", DriverName: "pgx", ProtentDialect: "postgres"},
		},
		{
			name:    "pq fallback",
			dialect: "postgres",
			modules: []string{"github.com/lib/pq"},
			want:    driverSpec{ImportPath: "github.com/lib/pq", DriverName: "postgres", ProtentDialect: "postgres"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := selectDriver(tt.dialect, tt.modules)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestProtoImportsAndMigrateGeneration(t *testing.T) {
	s := &schema{
		Package: "example.com/app/ent/schema",
		Tables: []*table{
			{
				Name:    "users",
				Message: "User",
				Columns: []*column{
					{Name: "id", Field: "id", Type: "int64"},
					{Name: "invite", Field: "invite", Type: "string", HasDefault: true},
					{Name: "status", Field: "status", Type: "enum", Enums: []string{"active", "disabled"}},
					{Name: "profile", Field: "profile", Type: "json"},
				},
			},
		},
		Fields: map[string]map[string]*info{
			"User": {
				"invite": {Default: &function{Name: "example.com/app/ent/schema.User.Fields.func1", Type: "string"}},
				"profile": {JSON: &jsonType{
					Type:   "dbpb.Profile",
					Import: "dbpb/db.proto",
				}},
			},
		},
	}
	res := convert(s, options{
		Package:  "app.v1",
		Dialects: []string{"sqlite3"},
	})

	imports := extractCustomImports(res.Proto)
	if !slices.Equal(imports, []string{"dbpb/db.proto"}) {
		t.Fatalf("custom imports = %v, want [dbpb/db.proto]", imports)
	}

	// Verify proto root discovery, copying, buf descriptor build, and migrate/schema.go generation
	// succeed even with custom dbpb imports and TODO; func.* parameters.
	ws := t.TempDir()
	dbpbDir := filepath.Join(ws, "proto", "dbpb")
	if err := os.MkdirAll(dbpbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "buf.yaml"), []byte("version: v2\nmodules:\n  - path: proto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbpbDir, "db.proto"), []byte("syntax = \"proto3\";\npackage dbpb;\noption go_package = \"example.com/app/dbpb\";\nmessage Profile { string bio = 1; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	schemaDir := filepath.Join(ws, "ent", "schema")
	if err := os.MkdirAll(schemaDir, 0o755); err != nil {
		t.Fatal(err)
	}

	roots := findProtoRoots("", "", schemaDir)
	protoTmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(protoTmp, "buf.yaml"), []byte("version: v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	protentProto, err := loadProtentProto(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTmpFile(filepath.Join(protoTmp, "sphere", "protent", "protent.proto"), protentProto); err != nil {
		t.Fatal(err)
	}
	outProto := filepath.Join(ws, "proto", "app", "v1", "app.proto")
	if err := writeTmpFile(outProto, []byte(res.Proto)); err != nil {
		t.Fatal(err)
	}
	if err := copyMatchedProtoRoots(protoTmp, roots, imports, outProto); err != nil {
		t.Fatal(err)
	}
	if err := writeTmpFile(filepath.Join(protoTmp, "check", "v1", "schema.proto"), []byte(res.Proto)); err != nil {
		t.Fatal(err)
	}
	fds, err := buildProtoDescriptors(t.Context(), protoTmp)
	if err != nil {
		t.Fatal(err)
	}
	migrateSrc, err := generateMigrateSchema(fds, "check/v1/schema.proto", "sqlite3", res.Params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(migrateSrc, "package migrate") || !strings.Contains(migrateSrc, "var Tables =") {
		t.Errorf("unexpected migrate/schema.go:\n%s", migrateSrc)
	}
	if strings.Contains(migrateSrc, "TODO") || strings.Contains(migrateSrc, "dbpb") {
		t.Errorf("migrate/schema.go must not reference TODO or dbpb:\n%s", migrateSrc)
	}
}

func TestPrepareCheckDSN(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "exist.db")
	if err := os.WriteFile(dbFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	// Resolve after Chdir so macOS /var vs /private/var symlinks match prepareCheckDSN.
	absDB, err := filepath.Abs("./exist.db")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("relative plain path", func(t *testing.T) {
		got, err := prepareCheckDSN("sqlite3", "./exist.db")
		if err != nil {
			t.Fatal(err)
		}
		if got != absDB {
			t.Fatalf("got %q, want %q", got, absDB)
		}
	})
	t.Run("relative URI preserves query", func(t *testing.T) {
		got, err := prepareCheckDSN("sqlite3", "file:./exist.db?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		want := "file:" + absDB + "?_pragma=foreign_keys(1)"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
	t.Run("missing file returns error without creating", func(t *testing.T) {
		missing := filepath.Join(dir, "missing.db")
		for _, dsn := range []string{"./missing.db", "file:./missing.db?_pragma=foreign_keys(1)"} {
			if _, err := prepareCheckDSN("sqlite3", dsn); err == nil {
				t.Errorf("prepareCheckDSN(%q) = nil, want error", dsn)
			}
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("missing.db should not be created (stat err = %v)", err)
		}
	})
	t.Run("in-memory and non-sqlite unchanged", func(t *testing.T) {
		for _, tc := range []struct {
			dialect string
			dsn     string
		}{
			{"sqlite3", ":memory:"},
			{"sqlite3", "file::memory:?cache=shared"},
			{"sqlite3", "file:memdb?mode=memory&cache=shared"},
			{"postgres", "postgres://user:pass@localhost/db"},
			{"mysql", "user:pass@tcp(127.0.0.1:3306)/db"},
		} {
			got, err := prepareCheckDSN(tc.dialect, tc.dsn)
			if err != nil || got != tc.dsn {
				t.Errorf("prepareCheckDSN(%q, %q) = (%q, %v), want (%q, nil)", tc.dialect, tc.dsn, got, err, tc.dsn)
			}
		}
	})
}
