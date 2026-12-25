// Command protoc-gen-protent generates a database client from proto3
// messages with sphere.protent options.
//
// Parameters:
//
//	import_path=<path>             import path of the generated package (required)
//	func.<name>=<path>;<Ident>     a function for default_func, such as
//	                               func.snowflake=example.com/id;Next
//
// All tables go into one package, so buf must run the plugin once for all
// files, with strategy: all.
package main

import (
	"flag"
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/go-sphere/protent/internal/plugin"
)

func main() {
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *version {
		fmt.Println("protoc-gen-protent " + plugin.Version)
		return
	}
	var cfg plugin.Config
	protogen.Options{ParamFunc: cfg.Set}.Run(func(p *protogen.Plugin) error {
		p.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
		return plugin.Generate(p, &cfg)
	})
}
