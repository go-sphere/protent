package integration_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sqlmigrate "ariga.io/atlas/sql/migrate"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/atlas"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/migrate"
	"github.com/go-sphere/protent/runtime"
)

func TestAtlasLiveDB(t *testing.T) {
	ctx := t.Context()

	t.Run("StateReader and WriteSQL", func(t *testing.T) {
		drv := openEmpty(t)
		client := db.NewClient(drv)

		sr, err := atlas.StateReader(drv.Dialect(), migrate.Tables)
		if err != nil {
			t.Fatal(err)
		}
		realm, err := sr.ReadState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if realm == nil || len(realm.Schemas) != 1 || len(realm.Schemas[0].Tables) != len(migrate.Tables) {
			t.Fatalf("unexpected realm: %+v", realm)
		}

		// Offline WriteSQL produces valid DDL that brings an empty DB in sync with migrate.Tables.
		var ddl bytes.Buffer
		if err := atlas.WriteSQL(ctx, drv.Dialect(), &ddl, migrate.Tables); err != nil {
			t.Fatal(err)
		}
		if ddl.Len() == 0 {
			t.Fatal("WriteSQL emitted empty output")
		}
		if err := runScript(ctx, client, ddl.String()); err != nil {
			t.Fatalf("executing WriteSQL output failed: %v\n%s", err, ddl.String())
		}
		// WriteSQL runs offline assuming MySQL 8.4 for the "mysql" dialect, so MariaDB 11.4
		// differs on json/text default expression syntax; live WriteVersionedDiff handles MariaDB.
		if databaseName(t, drv) != "mariadb" {
			plan, err := client.PlanMigration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if plan.HasDrift {
				t.Errorf("PlanMigration after WriteSQL has drift: %+v", plan)
			}
		}

		// WithoutForeignKeys omits foreign key constraints from StateReader and WriteSQL.
		var noFK bytes.Buffer
		if err := atlas.WriteSQL(ctx, drv.Dialect(), &noFK, migrate.Tables, protent.WithoutForeignKeys()); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToUpper(noFK.String()), "FOREIGN KEY") {
			t.Errorf("WriteSQL(WithoutForeignKeys) emitted FOREIGN KEY:\n%s", noFK.String())
		}
	})

	t.Run("WriteVersionedDiff with LocalDir", func(t *testing.T) {
		drv := openEmpty(t)
		dirPath := t.TempDir()
		dir, err := sqlmigrate.NewLocalDir(dirPath)
		if err != nil {
			t.Fatal(err)
		}

		idCol := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
		v1 := []*schema.Table{{
			Name:       "widgets",
			PrimaryKey: []*schema.Column{idCol},
			Columns: []*schema.Column{
				idCol,
				{Name: "name", Type: field.TypeString, Size: 64, Default: ""},
			},
		}}

		if err := atlas.WriteVersionedDiff(ctx, drv, dir, "init_widgets", v1); err != nil {
			t.Fatal(err)
		}
		files, err := dir.Files()
		if err != nil {
			t.Fatal(err)
		}
		var v1Up []byte
		for _, f := range files {
			if strings.Contains(f.Name(), "init_widgets") && !strings.Contains(f.Name(), ".down.") {
				v1Up = f.Bytes()
			}
		}
		if len(v1Up) == 0 {
			t.Fatalf("missing v1 up migration in files: %v", files)
		}
		if _, err := os.Stat(filepath.Join(dirPath, "atlas.sum")); err != nil {
			t.Fatalf("atlas.sum missing: %v", err)
		}
		if err := runScript(ctx, db.NewClient(drv), string(v1Up)); err != nil {
			t.Fatalf("applying v1 migration failed: %v", err)
		}
		plan1, err := runtime.PlanMigration(ctx, drv, v1)
		if err != nil {
			t.Fatal(err)
		}
		if plan1.HasDrift {
			t.Errorf("drift after applying v1 diff: %+v", plan1)
		}

		// Incremental diff adding a nullable column and index.
		noteCol := &schema.Column{Name: "note", Type: field.TypeString, Nullable: true}
		v2 := []*schema.Table{{
			Name:       "widgets",
			PrimaryKey: []*schema.Column{idCol},
			Columns:    append(slices.Clone(v1[0].Columns), noteCol),
			Indexes: []*schema.Index{
				{Name: "widgets_name_idx", Columns: []*schema.Column{v1[0].Columns[1]}},
			},
		}}
		v1Count := len(files)
		if err := atlas.WriteVersionedDiff(ctx, drv, dir, "add_note", v2); err != nil {
			t.Fatal(err)
		}
		files, err = dir.Files()
		if err != nil {
			t.Fatal(err)
		}
		var v2Up []byte
		for _, f := range files {
			if strings.Contains(f.Name(), "add_note") && !strings.Contains(f.Name(), ".down.") {
				v2Up = f.Bytes()
			}
		}
		if len(files) <= v1Count || len(v2Up) == 0 {
			t.Fatalf("missing v2 up migration in files: %v", files)
		}
		if err := runScript(ctx, db.NewClient(drv), string(v2Up)); err != nil {
			t.Fatalf("applying v2 migration failed: %v", err)
		}
		plan2, err := runtime.PlanMigration(ctx, drv, v2)
		if err != nil {
			t.Fatal(err)
		}
		if plan2.HasDrift {
			t.Errorf("drift after applying v2 diff: %+v", plan2)
		}
	})
}
