package pwgen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// InputField is one argument of an operation, as a form submits it.
type InputField struct {
	// Name is the argument's name: the field's input tag, or its Go name.
	Name string
	// Required reports check:"required".
	Required bool
}

// InputFields reads the fields of an operation's input struct, declared in
// directory, by the rule the binder uses: the input tag's name, falling back
// to the Go field name. A field tagged input:"-" is not an argument.
func InputFields(directory, typeName string) ([]InputField, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(directory, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				typeSpec := spec.(*ast.TypeSpec)
				if typeSpec.Name.Name != typeName {
					continue
				}
				structType, ok := typeSpec.Type.(*ast.StructType)
				if !ok {
					return nil, fmt.Errorf("%s: %s is not a struct", directory, typeName)
				}
				return structFields(structType), nil
			}
		}
	}
	return nil, fmt.Errorf("%s: no type %s", directory, typeName)
}

func structFields(structType *ast.StructType) []InputField {
	var out []InputField
	for _, field := range structType.Fields.List {
		var tag reflect.StructTag
		if field.Tag != nil {
			tag = reflect.StructTag(strings.Trim(field.Tag.Value, "`"))
		}
		inputName, _, _ := strings.Cut(tag.Get("input"), ",")
		if inputName == "-" {
			continue
		}
		required := false
		for _, rule := range strings.Split(tag.Get("check"), ",") {
			if strings.TrimSpace(rule) == "required" {
				required = true
			}
		}
		for _, ident := range field.Names {
			if !ident.IsExported() {
				continue
			}
			name := inputName
			if name == "" {
				name = ident.Name
			}
			out = append(out, InputField{Name: name, Required: required})
		}
	}
	return out
}
