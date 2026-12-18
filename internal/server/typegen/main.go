// Command typegen writes the API's TypeScript types: make generate
package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/gzuidhof/tygo/tygo"
	"golang.org/x/tools/go/packages"

	"github.com/pliu/projectbuilder/internal/project"
)

const (
	output         = "web/src/api/types.ts" // from the root of the repo
	projectPackage = "github.com/pliu/projectbuilder/internal/project"
	serverPackage  = "github.com/pliu/projectbuilder/internal/server"
)

func main() {
	text, err := generate()
	if err == nil {
		err = os.WriteFile(output, text, 0o644)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// generate translates the server package's types. The enumerations they use become
// unions of their values, which tygo can't do with their names.
func generate() ([]byte, error) {
	names, values, err := enumerations()
	if err != nil {
		return nil, err
	}
	mappings := map[string]string{"time.Time": "string", "project.Improvement": "Improvement", "project.ImprovementSettings": "ImprovementSettings"}
	var unions strings.Builder
	for _, name := range names {
		mappings["project."+name] = name
		fmt.Fprintf(&unions, "export type %s = %s;\n", name, strings.Join(values[name], " | "))
	}
	fmt.Fprintf(&unions, "\nexport const maxIterations: Record<Stage, number> = { correctness: %d, cleanup: %d };\n",
		project.MaxCorrectnessIterations, project.MaxCleanupIterations)
	dir, err := os.MkdirTemp("", "typegen")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var out []byte
	for _, part := range []struct{ source, optional, start string }{
		{"improvement_types.go", "null", unions.String()},
		{"types.go", "null", ""}, // responses have all fields, and nil is null
		{"requests.go", "undefined", ""},
	} {
		pkg := serverPackage
		if part.source == "improvement_types.go" {
			pkg = projectPackage
		}
		file := filepath.Join(dir, part.source+".ts")
		err := tygo.New(&tygo.Config{Packages: []*tygo.PackageConfig{{
			Path: pkg, IncludeFiles: []string{part.source}, OutputPath: file,
			TypeMappings: mappings, Frontmatter: part.start, OptionalType: part.optional, PreserveComments: "types",
		}}}).Generate()
		if err != nil {
			return nil, err
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out = append(out, text...)
	}
	return out, nil
}

// enumerations returns the string types of the project package that have constants,
// in the order of the source, and the literals of those constants.
func enumerations() (names []string, values map[string][]string, err error) {
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedSyntax | packages.NeedFiles}, projectPackage)
	if err != nil {
		return nil, nil, err
	}
	values = map[string][]string{}
	for _, file := range pkgs[0].Syntax {
		for _, d := range file.Decls {
			group, ok := d.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				c := spec.(*ast.ValueSpec)
				name, ok := c.Type.(*ast.Ident)
				if !ok {
					continue
				}
				literal, ok := c.Values[0].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				if values[name.Name] == nil {
					names = append(names, name.Name)
				}
				values[name.Name] = append(values[name.Name], literal.Value)
			}
		}
	}
	return names, values, nil
}
