// Command ent2protent writes the tables of an ent schema package as proto messages for
// protoc-gen-protent. Run it in the module of the project:
//
//	go run github.com/go-sphere/protent/cmd/ent2protent \
//		-schema ./internal/ent/schema -package shop.v1 -dialect mysql -o proto/shop/v1/shop.proto
//
// It runs the schema package with the version of ent in the go.mod of the project, in a
// temporary directory next to the package, and changes nothing else.
//
// Standard error gets the parameters that protoc-gen-protent needs for the file, and
// what the messages do not say or say differently. The result is a start: read it, and
// read the statements of WriteMigration on a copy of the database.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/token"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"text/template"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/go-sphere/protent/internal/plugin"
)

// The programs that read the schema. They are not Go files here, since they need ent.
var (
	//go:embed helper/graph.go.txt
	graphSource string
	//go:embed helper/fields.go.txt
	fieldsSource string
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("ent2protent: ")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		stop()
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var opts options
	flags := flag.NewFlagSet("ent2protent", flag.ContinueOnError)
	flags.SetOutput(stderr)
	schemaDir := flags.String("schema", "", "directory of the ent schema package (required)")
	output := flags.String("o", "", "file to write instead of standard output")
	flags.StringVar(&opts.Package, "package", "", "package of the proto file (required)")
	flags.StringVar(&opts.GoPackage, "go_package", "", "option go_package of the proto file")
	flags.StringVar(&opts.ImportPath, "import_path", "", "import_path option for protoc-gen-protent in the buf.gen.yaml snippet")
	flags.Func("dialect", "database of the project: mysql, which includes MariaDB, postgres or sqlite3; repeat it for several (required)", func(s string) error {
		if !slices.Contains([]string{"mysql", "postgres", "sqlite3"}, s) {
			return errors.New("want mysql, postgres or sqlite3")
		}
		opts.Dialects = append(opts.Dialects, s)
		return nil
	})
	checkDSN := flags.String("check-dsn", "", "DSN of an existing Ent database copy for read-only PlanMigration + WriteMigration pre-check")
	checkDialect := flags.String("check-dialect", "", "dialect for -check-dsn (mysql, postgres, or sqlite3; defaults to -dialect when single)")
	protoRoot := flags.String("proto-root", "", "proto workspace root for resolving custom imports during -check-dsn")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *schemaDir == "" || opts.Package == "" || len(opts.Dialects) == 0 || flags.NArg() > 0 {
		flags.Usage()
		return errors.New("-schema, -package and -dialect are required, and there are no other arguments")
	}
	if opts.ImportPath != "" && !token.IsIdentifier(path.Base(opts.ImportPath)) {
		return fmt.Errorf("import_path %q: the last element must be a valid package name", opts.ImportPath)
	}
	resolvedDialect, err := resolveCheckDialect(*checkDSN, *checkDialect, opts.Dialects)
	if err != nil {
		return err
	}

	s, err := load(ctx, *schemaDir, stderr)
	if err != nil {
		return err
	}
	out := convert(s, opts)
	if *output == "" {
		_, err = io.WriteString(stdout, out.Proto)
	} else {
		err = os.WriteFile(*output, []byte(out.Proto), 0o644)
	}
	if err != nil {
		return err
	}
	report := "Parameters of protoc-gen-protent, besides import_path:\n\n  - " + strings.Join(out.Params, "\n  - ") + "\n"
	report += "\nbuf.gen.yaml snippet:\n\n" + indentLines(out.BufGenYAML, "  ") + "\n"
	if len(out.Notes) > 0 {
		report += "\nTo check by hand:\n\n  - " + strings.Join(out.Notes, "\n  - ") + "\n"
	}
	if _, err := io.WriteString(stderr, report); err != nil {
		return err
	}
	if *checkDSN != "" {
		return runMigrationCheck(ctx, checkConfig{
			schemaDir:  *schemaDir,
			outputPath: *output,
			protoRoot:  *protoRoot,
			dsn:        *checkDSN,
			dialect:    resolvedDialect,
			protoText:  out.Proto,
			params:     out.Params,
		}, stderr)
	}
	return nil
}

func indentLines(s, prefix string) string {
	var b strings.Builder
	for line := range strings.Lines(strings.TrimSuffix(s, "\n")) {
		b.WriteString(prefix)
		b.WriteString(line)
	}
	return b.String()
}

func resolveCheckDialect(checkDSN, checkDialect string, dialects []string) (string, error) {
	if checkDialect != "" && !slices.Contains([]string{"mysql", "postgres", "sqlite3"}, checkDialect) {
		return "", fmt.Errorf("-check-dialect %q: want mysql, postgres or sqlite3", checkDialect)
	}
	if checkDSN == "" {
		return "", nil
	}
	if checkDialect != "" {
		return checkDialect, nil
	}
	if len(dialects) == 1 {
		return dialects[0], nil
	}
	return "", errors.New("-check-dialect is required when multiple -dialect flags are specified")
}

type driverSpec struct {
	ImportPath     string
	DriverName     string
	ProtentDialect string
}

func selectDriver(dialectName string, modules []string) (driverSpec, error) {
	has := func(mod string) bool { return slices.Contains(modules, mod) }
	switch dialectName {
	case "sqlite3":
		if has("modernc.org/sqlite") {
			return driverSpec{ImportPath: "modernc.org/sqlite", DriverName: "sqlite", ProtentDialect: "sqlite3"}, nil
		}
		if has("github.com/mattn/go-sqlite3") {
			return driverSpec{ImportPath: "github.com/mattn/go-sqlite3", DriverName: "sqlite3", ProtentDialect: "sqlite3"}, nil
		}
		return driverSpec{}, errors.New("no SQLite driver found in go.mod (need modernc.org/sqlite or github.com/mattn/go-sqlite3)")
	case "mysql":
		if has("github.com/go-sql-driver/mysql") {
			return driverSpec{ImportPath: "github.com/go-sql-driver/mysql", DriverName: "mysql", ProtentDialect: "mysql"}, nil
		}
		return driverSpec{}, errors.New("no MySQL driver found in go.mod (need github.com/go-sql-driver/mysql)")
	case "postgres":
		if has("github.com/jackc/pgx/v5") {
			return driverSpec{ImportPath: "github.com/jackc/pgx/v5/stdlib", DriverName: "pgx", ProtentDialect: "postgres"}, nil
		}
		if has("github.com/lib/pq") {
			return driverSpec{ImportPath: "github.com/lib/pq", DriverName: "postgres", ProtentDialect: "postgres"}, nil
		}
		return driverSpec{}, errors.New("no PostgreSQL driver found in go.mod (need github.com/jackc/pgx/v5 or github.com/lib/pq)")
	default:
		return driverSpec{}, fmt.Errorf("unsupported check dialect %q", dialectName)
	}
}

type checkConfig struct {
	schemaDir  string
	outputPath string
	protoRoot  string
	dsn        string
	dialect    string
	protoText  string
	params     []string
}

func runMigrationCheck(ctx context.Context, cfg checkConfig, stderr io.Writer) error {
	dsn, err := prepareCheckDSN(cfg.dialect, cfg.dsn)
	if err != nil {
		return err
	}
	absSchema, err := filepath.Abs(cfg.schemaDir)
	if err != nil {
		return err
	}
	schemaParent := filepath.Dir(absSchema)
	modPath, modDir, modules, err := detectModule(ctx, schemaParent)
	if err != nil {
		return err
	}
	drv, err := selectDriver(cfg.dialect, modules)
	if err != nil {
		return err
	}
	protentProto, err := loadProtentProto(ctx, schemaParent)
	if err != nil {
		return err
	}

	protoTmp, err := os.MkdirTemp("", "ent2protent-proto-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(protoTmp) }()

	if err := os.WriteFile(filepath.Join(protoTmp, "buf.yaml"), []byte("version: v2\n"), 0o600); err != nil {
		return err
	}
	if err := writeTmpFile(filepath.Join(protoTmp, "sphere", "protent", "protent.proto"), protentProto); err != nil {
		return err
	}
	customImports := extractCustomImports(cfg.protoText)
	if len(customImports) > 0 {
		roots := findProtoRoots(cfg.protoRoot, cfg.outputPath, absSchema)
		if err := copyMatchedProtoRoots(protoTmp, roots, customImports, cfg.outputPath); err != nil {
			return err
		}
	}
	if err := writeTmpFile(filepath.Join(protoTmp, "check", "v1", "schema.proto"), []byte(cfg.protoText)); err != nil {
		return err
	}

	fds, err := buildProtoDescriptors(ctx, protoTmp)
	if err != nil {
		return err
	}
	migrateSource, err := generateMigrateSchema(fds, "check/v1/schema.proto", cfg.dialect, cfg.params)
	if err != nil {
		return err
	}

	checkTmp, err := os.MkdirTemp(schemaParent, ".ent2protent-check-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(checkTmp) }()

	if err := writeTmpFile(filepath.Join(checkTmp, "migrate", "schema.go"), []byte(migrateSource)); err != nil {
		return err
	}
	rel, err := filepath.Rel(modDir, checkTmp)
	if err != nil {
		return err
	}
	migrateImport := path.Join(modPath, filepath.ToSlash(rel), "migrate")

	var mainBuf bytes.Buffer
	err = template.Must(template.New("check").Parse(checkMainTemplate)).Execute(&mainBuf, map[string]string{
		"DriverImport":   drv.ImportPath,
		"DriverName":     drv.DriverName,
		"ProtentDialect": drv.ProtentDialect,
		"MigrateImport":  migrateImport,
	})
	if err != nil {
		return err
	}
	mainPath := filepath.Join(checkTmp, "main.go")
	if err := os.WriteFile(mainPath, mainBuf.Bytes(), 0o600); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "go", "run", mainPath)
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil || !isWithinDir(cwd, modDir) {
		cmd.Dir = modDir
	}
	cmd.Env = append(os.Environ(), "ENT2PROTENT_CHECK_DSN="+dsn)
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compatibility pre-check failed: %w", err)
	}
	return nil
}

const checkMainTemplate = `package main

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"os"
	"strings"

	_ {{printf "%q" .DriverImport}}

	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/runtime"
	migrate {{printf "%q" .MigrateImport}}
)

func main() {
	if err := runCheck(); err != nil {
		fmt.Fprintf(os.Stderr, "check-dsn: %v\n", err)
		os.Exit(1)
	}
}

func runCheck() error {
	ctx := context.Background()
	db, err := stdsql.Open({{printf "%q" .DriverName}}, os.Getenv("ENT2PROTENT_CHECK_DSN"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := db.PingContext(ctx); err != nil {
		return err
	}
	if {{printf "%q" .ProtentDialect}} == "sqlite3" {
		var fk int
		if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err == nil && fk == 0 {
			db.SetMaxOpenConns(1)
			if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
				return err
			}
		}
	}
	drv := sql.OpenDB({{printf "%q" .ProtentDialect}}, db)
	plan, err := runtime.PlanMigration(ctx, drv, migrate.Tables)
	if err != nil {
		return err
	}
	var sqlBuf strings.Builder
	if err := runtime.WriteMigration(ctx, drv, &sqlBuf, migrate.Tables); err != nil {
		return err
	}
	fmt.Printf("\nCompatibility pre-check (%s):\n", plan.Dialect)
	fmt.Printf("  HasDrift: %v\n", plan.HasDrift)
	fmt.Printf("  MaxRisk: %s\n", plan.MaxRisk)
	if len(plan.Warnings) > 0 {
		fmt.Println("  Warnings:")
		for _, w := range plan.Warnings {
			fmt.Printf("    - %s\n", w)
		}
	}
	if len(plan.Changes) > 0 {
		fmt.Println("  Changes:")
		for _, ch := range plan.Changes {
			target := ch.Table
			if ch.Column != "" {
				target += "." + ch.Column
			} else if ch.Target != "" {
				target += " (" + ch.Target + ")"
			}
			line := fmt.Sprintf("    - [%s] %s %s", ch.Risk, ch.Kind, target)
			if len(ch.Reasons) > 0 {
				line += ": " + strings.Join(ch.Reasons, "; ")
			}
			fmt.Println(line)
		}
	}
	if sqlText := strings.TrimSpace(sqlBuf.String()); sqlText != "" {
		fmt.Println("\nMigration SQL:")
		fmt.Println(sqlText)
	} else {
		fmt.Println("\nMigration SQL: (none)")
	}
	return nil
}
`

func writeTmpFile(dst string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, content, 0o600)
}

func prepareCheckDSN(dialectName, dsn string) (string, error) {
	if dialectName != "sqlite3" {
		return dsn, nil
	}
	rest, hasFilePrefix := strings.CutPrefix(dsn, "file:")
	pathPart, query, hasQuery := strings.Cut(rest, "?")
	if pathPart == "" || pathPart == ":memory:" {
		return dsn, nil
	}
	if hasQuery {
		if vals, err := url.ParseQuery(query); err == nil && vals.Get("mode") == "memory" {
			return dsn, nil
		}
	}
	absPath, err := filepath.Abs(pathPart)
	if err != nil {
		return "", fmt.Errorf("resolve SQLite check DSN path %q: %w", pathPart, err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("SQLite check DSN database %q: %w", absPath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("SQLite check DSN path %q is a directory", absPath)
	}
	if hasFilePrefix || hasQuery {
		if hasQuery {
			return "file:" + absPath + "?" + query, nil
		}
		return "file:" + absPath, nil
	}
	return absPath, nil
}

func isWithinDir(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func detectModule(ctx context.Context, dir string) (modPath, modDir string, modules []string, err error) {
	gomodCmd := exec.CommandContext(ctx, "go", "env", "GOMOD")
	gomodCmd.Dir = dir
	gomodOut, err := gomodCmd.Output()
	if err != nil {
		return "", "", nil, fmt.Errorf("locate go.mod: %w", err)
	}
	gomod := strings.TrimSpace(string(gomodOut))
	if gomod == "" || gomod == os.DevNull {
		return "", "", nil, fmt.Errorf("no go.mod found for %s", dir)
	}
	wantDir := filepath.Clean(filepath.Dir(gomod))

	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Path}}\t{{.Dir}}")
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", "", nil, fmt.Errorf("detect target go module: %w\n%s", err, stderr.String())
	}
	for line := range strings.Lines(string(out)) {
		parts := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(parts) == 2 && filepath.Clean(parts[1]) == wantDir {
			modPath, modDir = parts[0], parts[1]
			break
		}
	}
	if modPath == "" || modDir == "" {
		return "", "", nil, fmt.Errorf("cannot match go.mod directory %s in go list -m output: %q", wantDir, string(out))
	}

	allCmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Path}}", "all")
	allCmd.Dir = dir
	var allStderr strings.Builder
	allCmd.Stderr = &allStderr
	allOut, err := allCmd.Output()
	if err != nil {
		return "", "", nil, fmt.Errorf("list module dependencies: %w\n%s", err, allStderr.String())
	}
	for line := range strings.Lines(string(allOut)) {
		if m := strings.TrimSpace(line); m != "" {
			modules = append(modules, m)
		}
	}
	return modPath, modDir, modules, nil
}

func loadProtentProto(ctx context.Context, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", "github.com/go-sphere/protent")
	cmd.Dir = dir
	if out, err := cmd.Output(); err == nil {
		p := filepath.Join(strings.TrimSpace(string(out)), "proto", "sphere", "protent", "protent.proto")
		if b, readErr := os.ReadFile(p); readErr == nil {
			return b, nil
		}
	}
	_, file, _, ok := runtime.Caller(0)
	if ok {
		p := filepath.Join(filepath.Dir(file), "..", "..", "proto", "sphere", "protent", "protent.proto")
		if b, readErr := os.ReadFile(p); readErr == nil {
			return b, nil
		}
	}
	return nil, errors.New("cannot locate proto/sphere/protent/protent.proto in github.com/go-sphere/protent")
}

func extractCustomImports(protoText string) []string {
	var imports []string
	for line := range strings.Lines(protoText) {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "import ")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(strings.TrimSuffix(rest, ";"))
		if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
			imp := rest[1 : len(rest)-1]
			if imp == "sphere/protent/protent.proto" || strings.HasPrefix(imp, "google/protobuf/") {
				continue
			}
			imports = append(imports, imp)
		}
	}
	return imports
}

func parseBufYAMLModules(bufYAMLPath string) []string {
	b, err := os.ReadFile(bufYAMLPath)
	if err != nil {
		return nil
	}
	var out []string
	inModules := false
	for line := range strings.Lines(string(b)) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inModules = strings.HasPrefix(trimmed, "modules:")
			continue
		}
		if !inModules {
			continue
		}
		after, ok := strings.CutPrefix(trimmed, "- ")
		if ok {
			trimmed = strings.TrimSpace(after)
		}
		if val, ok := strings.CutPrefix(trimmed, "path:"); ok {
			val = strings.TrimSpace(val)
			val = strings.Trim(val, `"'`)
			if val != "" {
				out = append(out, filepath.Clean(val))
			}
		}
	}
	return out
}

func findProtoRoots(explicitRoot, outputPath, schemaDir string) []string {
	var roots []string
	seen := make(map[string]bool)
	add := func(p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			seen[p] = true
			roots = append(roots, p)
		}
	}
	addDirAndBuf := func(dir string) {
		add(filepath.Join(dir, "proto"))
		for _, mod := range parseBufYAMLModules(filepath.Join(dir, "buf.yaml")) {
			add(filepath.Join(dir, mod))
		}
		add(dir)
	}
	if explicitRoot != "" {
		if abs, err := filepath.Abs(explicitRoot); err == nil {
			add(abs)
			addDirAndBuf(abs)
		}
		return roots
	}
	starts := []string{schemaDir}
	if outputPath != "" {
		if absOut, err := filepath.Abs(outputPath); err == nil {
			starts = append([]string{filepath.Dir(absOut)}, starts...)
		}
	}
	for _, start := range starts {
		for dir := start; ; {
			addDirAndBuf(dir)
			_, modErr := os.Stat(filepath.Join(dir, "go.mod"))
			_, bufErr := os.Stat(filepath.Join(dir, "buf.yaml"))
			parent := filepath.Dir(dir)
			if parent == dir || (modErr == nil && bufErr == nil) {
				break
			}
			dir = parent
		}
	}
	return roots
}

func copyMatchedProtoRoots(protoTmp string, roots, customImports []string, excludePath string) error {
	var absExclude string
	var excludeInfo os.FileInfo
	if excludePath != "" {
		if abs, err := filepath.Abs(excludePath); err == nil {
			absExclude = filepath.Clean(abs)
		}
		if info, err := os.Stat(excludePath); err == nil {
			excludeInfo = info
		}
	}
	copiedRoots := make(map[string]bool)
	for _, imp := range customImports {
		var matchedRoot string
		for _, root := range roots {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(imp))); err == nil {
				matchedRoot = root
				break
			}
		}
		if matchedRoot == "" {
			return fmt.Errorf("cannot resolve proto import %q (pass -proto-root pointing to the proto root)", imp)
		}
		if copiedRoots[matchedRoot] {
			continue
		}
		copiedRoots[matchedRoot] = true
		err := filepath.WalkDir(matchedRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || filepath.Ext(d.Name()) != ".proto" {
				return walkErr
			}
			if excludePath != "" {
				if absP, err := filepath.Abs(p); err == nil && absExclude != "" && filepath.Clean(absP) == absExclude {
					return nil
				}
				if excludeInfo != nil {
					if info, err := d.Info(); err == nil && os.SameFile(excludeInfo, info) {
						return nil
					}
				}
			}
			rel, err := filepath.Rel(matchedRoot, p)
			if err != nil {
				return err
			}
			slash := filepath.ToSlash(rel)
			if slash == "sphere/protent/protent.proto" || slash == "check/v1/schema.proto" {
				return nil
			}
			dst := filepath.Join(protoTmp, rel)
			if _, err := os.Stat(dst); err == nil {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return writeTmpFile(dst, b)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func buildProtoDescriptors(ctx context.Context, protoDir string) (*descriptorpb.FileDescriptorSet, error) {
	cmd := exec.CommandContext(ctx, "buf", "build", "--as-file-descriptor-set", "-o", "-")
	cmd.Dir = protoDir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("buf build converted proto: %w\n%s", err, stderr.String())
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(out, &set); err != nil {
		return nil, err
	}
	return &set, nil
}

func generateMigrateSchema(fds *descriptorpb.FileDescriptorSet, targetFile, dialectName string, params []string) (string, error) {
	pluginOpts := []string{"import_path=example.com/ent2protentcheck/db", "dialect=" + dialectName}
	for i, f := range fds.File {
		if f.GetOptions().GetGoPackage() == "" {
			pluginOpts = append(pluginOpts, fmt.Sprintf("M%s=example.com/ent2protentcheck/pb/p%d", f.GetName(), i))
		}
	}
	for _, p := range params {
		if strings.HasPrefix(p, "func.") {
			pluginOpts = append(pluginOpts, p)
		}
	}
	req := &pluginpb.CodeGeneratorRequest{
		FileToGenerate: []string{targetFile},
		ProtoFile:      fds.File,
		Parameter:      proto.String(strings.Join(pluginOpts, ",")),
	}
	var cfg plugin.Config
	p, err := protogen.Options{ParamFunc: cfg.Set}.New(req)
	if err != nil {
		return "", fmt.Errorf("initialize protoc-gen-protent: %w", err)
	}
	if err := plugin.Generate(p, &cfg); err != nil {
		return "", fmt.Errorf("generate schema for pre-check: %w", err)
	}
	res := p.Response()
	if res.GetError() != "" {
		return "", fmt.Errorf("generate schema for pre-check: %s", res.GetError())
	}
	for _, f := range res.File {
		if f.GetName() == "migrate/schema.go" {
			return f.GetContent(), nil
		}
	}
	return "", errors.New("protoc-gen-protent produced no migrate/schema.go")
}

// load runs the two programs and returns what they found.
func load(ctx context.Context, dir string, stderr io.Writer) (*schema, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	docs, err := typeComments(dir)
	if err != nil {
		return nil, err
	}
	// Next to the package, so that it may import an internal one.
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".ent2protent")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	goRun := func(name, source string, out any, args ...string) error {
		main, result := filepath.Join(tmp, name, "main.go"), filepath.Join(tmp, name+".json")
		if err := os.Mkdir(filepath.Dir(main), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(main, []byte(source), 0o600); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "go", append([]string{"run", main}, append(args, result)...)...)
		cmd.Stdout, cmd.Stderr = stderr, stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("read the %s of the schema: %w", name, err)
		}
		b, err := os.ReadFile(result)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.UseNumber() // a default can be more than a float64 holds
		return dec.Decode(out)
	}
	s := &schema{Docs: docs}
	if err := goRun("graph", graphSource, s, dir); err != nil {
		return nil, err
	}
	var source strings.Builder
	if err := template.Must(template.New("").Parse(fieldsSource)).Execute(&source, s); err != nil {
		return nil, err
	}
	return s, goRun("fields", source.String(), s)
}
