// Package plugin turns table messages into the Go code of a database client.
package plugin

import (
	"errors"
	"fmt"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
)

// Version is written to the header of the generated files.
const Version = "v0.1.0-rc.2"

// Config holds the plugin parameters.
type Config struct {
	// ImportPath is the import path of the generated package.
	ImportPath string
	// Funcs maps the names used by default_func and update_func to Go functions.
	Funcs map[string]protogen.GoIdent
	// Comments writes the proto comments of tables and columns to the database.
	Comments bool
}

var funcName = regexp.MustCompile("^[a-z][a-z0-9_]*$")

// Set stores one parameter of the plugin.
func (c *Config) Set(name, value string) error {
	if name == "import_path" {
		if base := path.Base(value); !token.IsIdentifier(base) {
			return fmt.Errorf("import_path %q: the last element must be a valid package name", value)
		}
		c.ImportPath = value
		return nil
	}
	if name == "comments" {
		on, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("parameter comments=%s: want true or false", value)
		}
		c.Comments = on
		return nil
	}
	fn, ok := strings.CutPrefix(name, "func.")
	if !ok {
		return fmt.Errorf("unknown parameter %q", name)
	}
	if !funcName.MatchString(fn) {
		return fmt.Errorf("parameter %q: the name of the function must match %s", name, funcName)
	}
	importPath, ident, _ := strings.Cut(value, ";")
	if importPath == "" || !token.IsExported(ident) || !token.IsIdentifier(ident) {
		return fmt.Errorf("parameter %s=%s: want import/path;Ident with an exported Ident", name, value)
	}
	if c.Funcs == nil {
		c.Funcs = make(map[string]protogen.GoIdent)
	}
	c.Funcs[fn] = protogen.GoImportPath(importPath).Ident(ident)
	return nil
}

func (c *Config) validate() error {
	if c.ImportPath == "" {
		return errors.New("the parameter import_path is required: set it to the import path of the generated package")
	}
	return nil
}
