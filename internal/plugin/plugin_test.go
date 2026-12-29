package plugin_test

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/go-sphere/protent/internal/plugin"
)

const (
	repo   = "../.."
	module = "github.com/go-sphere/protent/"
)

// compile returns the descriptors of the protos in a buf workspace.
func compile(t *testing.T, dir string) []*descriptorpb.FileDescriptorProto {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "buf", "build", "--as-file-descriptor-set", "-o", "-")
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("buf build, which these tests need: %v\n%s", err, stderr.String())
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(out, &set); err != nil {
		t.Fatal(err)
	}
	return set.File
}

// generate runs the plugin for the files whose path starts with prefix. It
// returns the files it writes and its error.
func generate(t *testing.T, files []*descriptorpb.FileDescriptorProto, prefix string, params ...string) (map[string]string, string) {
	t.Helper()
	req := &pluginpb.CodeGeneratorRequest{ProtoFile: files, Parameter: new(strings.Join(params, ","))}
	for _, f := range files {
		if strings.HasPrefix(f.GetName(), prefix) {
			req.FileToGenerate = append(req.FileToGenerate, f.GetName())
		}
	}
	var cfg plugin.Config
	p, err := protogen.Options{ParamFunc: cfg.Set}.New(req)
	if err != nil {
		return nil, err.Error()
	}
	p.Error(plugin.Generate(p, &cfg))
	res := p.Response()
	out := make(map[string]string)
	for _, f := range res.File {
		out[f.GetName()] = f.GetContent()
	}
	return out, res.GetError()
}

// TestExamples compares the output with the clients of the examples, whose tests
// check the behaviour. "make generate" updates them.
func TestExamples(t *testing.T) {
	t.Run("contract tests", func(t *testing.T) {
		testExample(t, "internal/integration", "db",
			"func.nextid="+module+"internal/integration/nextid;Next",
			"func.trace_id="+module+"internal/integration/nextid;Trace")
	})
	t.Run("shop", func(t *testing.T) {
		testExample(t, "examples/shop", "internal/db",
			"func.next_id="+module+"examples/shop/internal/id;Next",
			"func.order_no="+module+"examples/shop/internal/id;OrderNo",
			"func.session_id="+module+"examples/shop/internal/id;Session",
			"func.revision="+module+"examples/shop/internal/id;Revision",
			"comments=true")
	})
}

func testExample(t *testing.T, example, db string, params ...string) {
	files := compile(t, filepath.Join(repo, example, "proto"))
	params = append(params, "import_path="+module+example+"/"+db)
	got, msg := generate(t, files, "", params...)
	if msg != "" {
		t.Fatal(msg)
	}
	want := make(map[string]string)
	root := os.DirFS(filepath.Join(repo, example, db))
	err := fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(root, path)
		want[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if g, w := slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)); !slices.Equal(g, w) {
		t.Errorf("generated files:\n%v\nwant\n%v", g, w)
	}
	for name, content := range got {
		if content != want[name] {
			t.Errorf("%s is out of date: run make generate and review the change", name)
		}
	}

	if again, _ := generate(t, files, "", params...); !maps.Equal(got, again) {
		t.Error("a second run gives another result")
	}
}

var want = regexp.MustCompile(`// want (.*)$`)

// TestErrors runs the plugin on testdata/errors. Each comment there, want
// "text", stands for one error at its line that contains the text.
func TestErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/errors")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(repo, "proto"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "buf.yaml"), []byte("version: v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := compile(t, dir)
	cases, err := filepath.Glob("testdata/errors/*")
	if err != nil || len(cases) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	for _, c := range cases {
		name := filepath.Base(c)
		t.Run(name, func(t *testing.T) {
			out, msg := generate(t, files, name+"/", "import_path=example.com/db", "func.known=example.com/id;Next")
			if len(out) != 0 {
				t.Errorf("%d files were written in spite of the errors", len(out))
			}
			errs := strings.Split(msg, "\n")
			protos, _ := filepath.Glob(filepath.Join(c, "*.proto"))
			for _, path := range protos {
				content, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for i, line := range strings.Split(string(content), "\n") {
					m := want.FindStringSubmatch(line)
					if m == nil {
						continue
					}
					pos := name + "/" + filepath.Base(path) + ":" + strconv.Itoa(i+1) + ":"
					for rest := m[1]; rest != ""; rest = strings.TrimSpace(rest) {
						quoted, err := strconv.QuotedPrefix(rest)
						if err != nil {
							t.Fatalf("%s bad comment: %v", pos, err)
						}
						rest = rest[len(quoted):]
						text, _ := strconv.Unquote(quoted)
						j := slices.IndexFunc(errs, func(e string) bool { return strings.HasPrefix(e, pos) && strings.Contains(e, text) })
						if j < 0 {
							t.Errorf("%s no error with %q", pos, text)
							continue
						}
						errs = slices.Delete(errs, j, j+1)
					}
				}
			}
			if len(errs) > 0 {
				t.Errorf("unexpected errors:\n%s", strings.Join(errs, "\n"))
			}
		})
	}
}

// compileFile compiles one proto that may import the options.
func compileFile(t *testing.T, content []byte) []*descriptorpb.FileDescriptorProto {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(repo, "proto"))); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"buf.yaml": []byte("version: v2\n"), "test.proto": content} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return compile(t, dir)
}

func TestGeneratedNameTwice(t *testing.T) {
	content, err := os.ReadFile("testdata/generated_name.proto")
	if err != nil {
		t.Fatal(err)
	}
	_, msg := generate(t, compileFile(t, content), "test.proto", "import_path=example.com/db")
	if !strings.Contains(msg, "HasUidWith exists twice") {
		t.Errorf("error = %q", msg)
	}
}

func TestHiddenPackage(t *testing.T) {
	files := compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/b";
message Item {
  option (sphere.protent.table) = {};
  int64 id = 1;
}
`))
	_, msg := generate(t, files, "test.proto", "import_path=example.com/db")
	if !strings.Contains(msg, `a variable b, which hides the package "example.com/b"`) {
		t.Errorf("error = %q", msg)
	}
}

// TestHiddenTable: a parameter of the generated code has the name of the package
// of a table.
func TestHiddenTable(t *testing.T) {
	files := compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/test";
message Opts {
  option (sphere.protent.table) = {};
  int64 id = 1;
}
`))
	_, msg := generate(t, files, "test.proto", "import_path=example.com/db")
	if !strings.Contains(msg, "test.proto:5:1: test.Opts: the name Opts conflicts with the generated code") {
		t.Errorf("error = %q", msg)
	}
}

// TestComments: the text must be one that MySQL stores and the migration writes as it
// is, or every migration would change it again.
func TestComments(t *testing.T) {
	item := func(comment string) []*descriptorpb.FileDescriptorProto {
		return compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/test";
// Item is
//   a　thing.
//
// More.
message Item {
  option (sphere.protent.table) = {};
  int64 id = 1; // the key
  // buf:lint:ignore FIELD_LOWER_SNAKE_CASE
  // `+comment+`
  string name = 2;
  int64 plain = 3;
}
`))
	}
	for comment, want := range map[string]string{
		`it's "a" \ 中文`:                    `it's "a" \ 中文`,
		`"quoted"`:                         `"quoted".`,
		"a👍b" + string(rune(0x200d)) + "c": "abc",
		strings.Repeat("字", 1024):          strings.Repeat("字", 1024),
	} {
		out, msg := generate(t, item(comment), "test.proto", "import_path=example.com/db", "comments=true")
		if msg != "" {
			t.Fatal(msg)
		}
		var got []string
		for _, m := range regexp.MustCompile(`Comment: +(".*")[,}]`).FindAllStringSubmatch(out["migrate/schema.go"], -1) {
			text, err := strconv.Unquote(m[1])
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, text)
		}
		if want := []string{"the key", want, "Item is a thing."}; !slices.Equal(got, want) {
			t.Errorf("comments = %q, want %q", got, want)
		}
	}
	long := item(strings.Repeat("字", 1025))
	if _, msg := generate(t, long, "test.proto", "import_path=example.com/db", "comments=true"); !strings.Contains(msg, "test.proto:14:3: test.Item.name: the first paragraph of the comment has 1025 characters") {
		t.Errorf("error = %q", msg)
	}
	if out, msg := generate(t, long, "test.proto", "import_path=example.com/db"); msg != "" || strings.Contains(out["migrate/schema.go"], "Comment") {
		t.Errorf("without the parameter: error %q, or there are comments", msg)
	}
}

// TestCheckName: the migration compares the constraints of a table by name only.
func TestCheckName(t *testing.T) {
	name := func(expr string) string {
		files := compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/test";
message Item {
  option (sphere.protent.table) = {checks: {name: "price" expr: "`+expr+`"}};
  int64 id = 1;
}
`))
		out, msg := generate(t, files, "test.proto", "import_path=example.com/db")
		m := regexp.MustCompile(`"(items_price_[0-9a-f]{8})"`).FindStringSubmatch(out["migrate/schema.go"])
		if msg != "" || m == nil {
			t.Fatalf("error %q, or no constraint in\n%s", msg, out["migrate/schema.go"])
		}
		return m[1]
	}
	first := name("price > 0")
	if name("price >= 0") == first {
		t.Error("another condition has the same name")
	}
	if name("price > 0") != first {
		t.Error("the same condition has another name")
	}
}

// TestDialects: the limits of MySQL hold unless the client is not for MySQL.
func TestDialects(t *testing.T) {
	var fields, numbers strings.Builder
	for i := range 17 {
		fmt.Fprintf(&fields, "%q,", "n"+strconv.Itoa(i))
		fmt.Fprintf(&numbers, "int32 n%d = %d;\n", i, 20+i)
	}
	files := compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/test";
message Item {
  option (sphere.protent.table) = {indexes: [
    {fields: ["peer", "phone"]},
    {fields: ["raw"]},
    {fields: [`+strings.TrimSuffix(fields.String(), ",")+`]}
  ]};
  int64 id = 1;
  string url = 2 [(sphere.protent.column) = {text: true, unique: true}];
  string path = 3 [(sphere.protent.column) = {size: 1000, unique: true}];
  string peer = 4 [(sphere.protent.column) = {size: 512}];
  string phone = 5 [(sphere.protent.column) = {size: 512}];
  bytes raw = 6;
  string body = 7 [(sphere.protent.column) = {size: 20000}];
  string line = 8 [(sphere.protent.column) = {default: "\\n"}];
  `+numbers.String()+`
}
`))
	limits := []string{
		"the index on item, peer, phone has 4096 bytes",
		"text column raw",
		"has 17 fields",
		"text column url",
		"column path with more than 768 characters",
		"more than the 16381 characters",
		"cannot keep the default",
	}
	for params, limited := range map[string]bool{
		"":                                 true,
		"dialect=mysql":                    true,
		"dialect=sqlite3,dialect=mysql":    true,
		"dialect=sqlite3":                  false,
		"dialect=sqlite3,dialect=postgres": false,
	} {
		out, msg := generate(t, files, "test.proto", append([]string{"import_path=example.com/db"}, strings.Split(params, ",")...)...)
		if !limited {
			if msg != "" || len(out) == 0 {
				t.Errorf("%q: %d files, error %q", params, len(out), msg)
			}
			continue
		}
		if n := strings.Count(msg, "\n") + 1; n != len(limits) {
			t.Errorf("%q: %d errors, want %d:\n%s", params, n, len(limits), msg)
		}
		for _, text := range limits {
			if !strings.Contains(msg, text) {
				t.Errorf("%q: no error with %q in\n%s", params, text, msg)
			}
		}
	}
}

func TestParameters(t *testing.T) {
	files := compileFile(t, []byte(`syntax = "proto3";
package test;
option go_package = "example.com/test";
message Plain { int64 id = 1; }
`))
	if out, msg := generate(t, files, "test.proto", "import_path=example.com/db"); msg != "" || len(out) != 0 {
		t.Errorf("without tables: %d files, error %q", len(out), msg)
	}
	for param, text := range map[string]string{
		"":                              "import_path is required",
		"import_path=example.com/my-db": "valid package name",
		"unknown=1":                     "unknown parameter",
		"comments=yes":                  "want true or false",
		"dialect=sqlite":                "want mysql",
		"func.id=example.com/id":        "want import/path;Ident",
		"func.id=example.com/id;next":   "exported",
		"func.Id=example.com/id;Next":   "must match",
	} {
		if _, msg := generate(t, files, "test.proto", param); !strings.Contains(msg, text) {
			t.Errorf("parameter %q: error %q, want %q", param, msg, text)
		}
	}
}

func TestGeneratedClientAPIs(t *testing.T) {
	files := compileFile(t, []byte(`syntax = "proto3";
package test;
import "sphere/protent/protent.proto";
option go_package = "example.com/test";

message User {
  option (sphere.protent.table) = {};
  int64 id = 1;
  string name = 2;
}

message Order {
  option (sphere.protent.table) = {
    indexes: [{fields: ["user_id"]}]
  };
  int64 id = 1;
  optional int64 user_id = 2 [(sphere.protent.column) = {references: "test.User"}];
}
`))
	out, msg := generate(t, files, "test.proto", "import_path=example.com/db")
	if msg != "" {
		t.Fatalf("unexpected generation error: %s", msg)
	}

	clientSrc := out["client.go"]
	if strings.Contains(clientSrc, "ent/dialect/sql/schema") {
		t.Errorf("client.go must not import ent/dialect/sql/schema:\n%s", clientSrc)
	}
	clientFile, err := goparser.ParseFile(token.NewFileSet(), "client.go", clientSrc, 0)
	if err != nil {
		t.Fatalf("parse client.go: %v", err)
	}
	var foundMigrate, foundWrite, foundPlan bool
	for _, decl := range clientFile.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil {
			continue
		}
		switch fn.Name.Name {
		case "Migrate":
			foundMigrate = true
			sig := clientSrc[fn.Pos()-1 : fn.Body.Pos()-1]
			if !strings.Contains(sig, "opts ...protent.MigrateOption") {
				t.Errorf("Migrate signature = %q, want opts ...protent.MigrateOption", sig)
			}
		case "WriteMigration":
			foundWrite = true
			sig := clientSrc[fn.Pos()-1 : fn.Body.Pos()-1]
			if !strings.Contains(sig, "opts ...protent.MigrateOption") {
				t.Errorf("WriteMigration signature = %q, want opts ...protent.MigrateOption", sig)
			}
		case "PlanMigration":
			foundPlan = true
			sig := clientSrc[fn.Pos()-1 : fn.Body.Pos()-1]
			if !strings.Contains(sig, "opts ...protent.MigrateOption") || !strings.Contains(sig, "(*protent.MigrationPlan, error)") {
				t.Errorf("PlanMigration signature = %q, want opts ...protent.MigrateOption returning (*protent.MigrationPlan, error)", sig)
			}
			body := clientSrc[fn.Body.Pos()-1 : fn.Body.End()-1]
			if !strings.Contains(body, "runtime.PlanMigration(ctx, c.drv, migrate.Tables, opts...)") {
				t.Errorf("PlanMigration body = %q", body)
			}
		}
	}
	if !foundMigrate || !foundWrite || !foundPlan {
		t.Fatalf("missing client methods: migrate=%v write=%v plan=%v", foundMigrate, foundWrite, foundPlan)
	}

	orderSrc := out["order.go"]
	orderFile, err := goparser.ParseFile(token.NewFileSet(), "order.go", orderSrc, 0)
	if err != nil {
		t.Fatalf("parse order.go: %v", err)
	}
	var foundLoad, foundBatchSize bool
	for _, decl := range orderFile.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil {
			continue
		}
		switch fn.Name.Name {
		case "LoadUserId":
			foundLoad = true
			sig := orderSrc[fn.Pos()-1 : fn.Body.Pos()-1]
			if !strings.Contains(sig, "ms []*test.Order, opts ...func(q *UserQuery)") {
				t.Errorf("LoadUserId signature = %q, want slice + query options", sig)
			}
			body := orderSrc[fn.Body.Pos()-1 : fn.Body.End()-1]
			if !strings.Contains(body, "GetMany(ctx,") || !strings.Contains(body, ", opts...)") {
				t.Errorf("LoadUserId body = %q, want GetMany(..., opts...)", body)
			}
		case "BatchSize":
			foundBatchSize = true
			sig := orderSrc[fn.Pos()-1 : fn.Body.Pos()-1]
			if !strings.Contains(sig, "(b *OrderCreateBulk) BatchSize(n int) *OrderCreateBulk") {
				t.Errorf("BatchSize signature = %q", sig)
			}
			body := orderSrc[fn.Body.Pos()-1 : fn.Body.End()-1]
			if !strings.Contains(body, "runtime.BatchSize(b.orderCreateBulk, n)") || !strings.Contains(body, "return b") {
				t.Errorf("BatchSize body = %q", body)
			}
		}
	}
	if !foundLoad || !foundBatchSize {
		t.Fatalf("missing order methods: load=%v batchSize=%v", foundLoad, foundBatchSize)
	}
}
