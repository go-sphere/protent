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
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/template"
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
	schema := flags.String("schema", "", "directory of the ent schema package (required)")
	output := flags.String("o", "", "file to write instead of standard output")
	flags.StringVar(&opts.Package, "package", "", "package of the proto file (required)")
	flags.StringVar(&opts.GoPackage, "go_package", "", "option go_package of the proto file")
	flags.Func("dialect", "database of the project: mysql, which includes MariaDB, postgres or sqlite3; repeat it for several (required)", func(s string) error {
		if !slices.Contains([]string{"mysql", "postgres", "sqlite3"}, s) {
			return errors.New("want mysql, postgres or sqlite3")
		}
		opts.Dialects = append(opts.Dialects, s)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *schema == "" || opts.Package == "" || len(opts.Dialects) == 0 || flags.NArg() > 0 {
		flags.Usage()
		return errors.New("-schema, -package and -dialect are required, and there are no other arguments")
	}
	s, err := load(ctx, *schema, stderr)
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
	if len(out.Notes) > 0 {
		report += "\nTo check by hand:\n\n  - " + strings.Join(out.Notes, "\n  - ") + "\n"
	}
	_, err = io.WriteString(stderr, report)
	return err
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
