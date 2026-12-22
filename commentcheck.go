// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Checker entry point: package listing, syntax and type checks, non-generated file parsing, violation ordering

// Package commentcheck reports invalid Go declaration comments and detached
// doc comments that look like they belong to a declaration in the same file.
//
// An exported function, method, or type must carry a doc comment starting
// with its name. A comment group that names a declaration further below in
// the same file, separated from it by blank lines only, is a doc comment
// that lost its attachment: it is reported with a [Fix] that re-attaches or
// relocates it, so the whole check is auto-fixable.
package commentcheck

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Package describes one Go package to check or fix.
type Package struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	CgoFiles     []string
	TestGoFiles  []string
	XTestGoFiles []string
	ImportMap    map[string]string

	// exports maps each dependency's import path to its compiled export data,
	// so [Check] can type-check the package. It is nil when [ListPackages]
	// could not build the dependencies; Check then runs on syntax alone.
	exports map[string]string
}

// ListPackages resolves the patterns like `go list` does and returns each
// package, including its test files.
func ListPackages(patterns []string) ([]Package, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	args := append([]string{"list", "-json"}, patterns...)
	cmd := exec.Command("go", args...) //nolint:noctx // Package listing has no caller context.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, bytes.TrimSpace(stderr.Bytes()))
	}
	dec := jsontext.NewDecoder(bytes.NewReader(out))
	var pkgs []Package
	for {
		var raw struct {
			Package

			Error *struct{ Err string }
		}
		if err := json.UnmarshalDecode(dec, &raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode go list JSON: %w", err)
		}
		if raw.Error != nil {
			return nil, fmt.Errorf("%s: %s", raw.ImportPath, raw.Error.Err)
		}
		pkgs = append(pkgs, raw.Package)
	}
	exports := listExports(patterns)
	for i := range pkgs {
		pkgs[i].exports = exports
	}
	return pkgs, nil
}

// Check parses the package files and returns one Violation per invalid or
// detached comment, sorted by file then line.
func Check(pkg *Package) ([]Violation, error) {
	fset := token.NewFileSet()
	// Generated files take part in type checking but are not checked.
	var all, nonTest []*ast.File
	for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles) {
		path := filepath.Join(pkg.Dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		all = append(all, f)
		if !ast.IsGenerated(f) {
			nonTest = append(nonTest, f)
		}
	}
	typesPkg := typeCheck(fset, all, pkg)
	syms := collectPackageSymbols(nonTest)
	var violations []Violation
	for _, f := range nonTest {
		violations = append(violations, checkFile(fset, f, false, syms, typesPkg)...)
	}
	for _, name := range slices.Concat(pkg.TestGoFiles, pkg.XTestGoFiles) {
		f, err := parseNonGenerated(fset, filepath.Join(pkg.Dir, name))
		if err != nil {
			return nil, err
		}
		if f != nil {
			violations = append(violations, checkFile(fset, f, true, pkgSymbols{}, nil)...)
		}
	}
	sortViolations(violations)
	return violations, nil
}

// CheckSyntax reports violations for already parsed files belonging to one
// package, skipping generated files. It is meant for integrations that parse
// the code themselves without type information. The file names in fset must be
// absolute. It does not sort the violations.
func CheckSyntax(fset *token.FileSet, files []*ast.File) []Violation {
	return CheckTypes(fset, files, nil)
}

// CheckTypes reports violations for already parsed files belonging to one
// package, skipping generated files. When pkg is non-nil, bracketed Go doc
// links referencing imported packages are also checked against pkg's imports.
// The file names in fset must be absolute. It does not sort the violations.
func CheckTypes(fset *token.FileSet, files []*ast.File, pkg *types.Package) []Violation {
	var nonTest []*ast.File
	for _, f := range files {
		if !ast.IsGenerated(f) && !strings.HasSuffix(fset.Position(f.Pos()).Filename, "_test.go") {
			nonTest = append(nonTest, f)
		}
	}
	syms := collectPackageSymbols(nonTest)
	var violations []Violation
	for _, f := range files {
		if ast.IsGenerated(f) {
			continue
		}
		test := strings.HasSuffix(fset.Position(f.Pos()).Filename, "_test.go")
		violations = append(violations, checkFile(fset, f, test, syms, pkg)...)
	}
	return violations
}

// listExports returns the export data file of every package the patterns
// depend on, or nil when go list cannot build them, e.g. for code that does not
// compile. Type information is optional, so its failure is not an error.
func listExports(patterns []string) map[string]string {
	args := append([]string{"list", "-e", "-export", "-deps", "-json=ImportPath,Export"}, patterns...)
	out, err := exec.Command("go", args...).Output() //nolint:noctx // Package listing has no caller context.
	if err != nil {
		return nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(out))
	exports := map[string]string{}
	for {
		var raw struct{ ImportPath, Export string }
		if err := json.UnmarshalDecode(dec, &raw); err != nil {
			if errors.Is(err, io.EOF) {
				return exports
			}
			return nil
		}
		if raw.Export != "" {
			exports[raw.ImportPath] = raw.Export
		}
	}
}

// typeCheck type-checks files with the export data of pkg's dependencies. It
// returns nil without export data or when the package does not type-check, so
// the checks that need types are skipped rather than reporting on bad input.
func typeCheck(fset *token.FileSet, files []*ast.File, pkg *Package) *types.Package {
	if pkg.exports == nil {
		return nil
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if p, ok := pkg.ImportMap[path]; ok {
			path = p
		}
		export, ok := pkg.exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(export) //nolint:gosec // go list reports the export data path.
	})
	conf := types.Config{Importer: imp, FakeImportC: true}
	typesPkg, err := conf.Check(pkg.ImportPath, fset, files, nil)
	if err != nil {
		return nil
	}
	return typesPkg
}

// parseNonGenerated parses one source file and returns nil when it is generated.
func parseNonGenerated(fset *token.FileSet, path string) (*ast.File, error) {
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if ast.IsGenerated(f) {
		return nil, nil //nolint:nilnil // Generated files are skipped cleanly.
	}
	return f, nil
}

func sortViolations(vs []Violation) {
	slices.SortFunc(vs, func(a, b Violation) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
}
