// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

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
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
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
	dec := json.NewDecoder(bytes.NewReader(out))
	var pkgs []Package
	for {
		var raw struct {
			Package

			Error *struct{ Err string }
		}
		if err := dec.Decode(&raw); err != nil { //nolint:musttag // go list emits exported Go field names.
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
	return pkgs, nil
}

// Check parses the package files and returns one Violation per invalid or
// detached comment, sorted by file then line.
func Check(pkg *Package) ([]Violation, error) {
	fset := token.NewFileSet()
	var nonTest []*ast.File
	for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles) {
		f, err := parseNonGenerated(fset, filepath.Join(pkg.Dir, name))
		if err != nil {
			return nil, err
		}
		if f != nil {
			nonTest = append(nonTest, f)
		}
	}
	syms := collectPackageSymbols(nonTest)
	var violations []Violation
	for _, f := range nonTest {
		violations = append(violations, checkFile(fset, f, false, syms, nil)...)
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
