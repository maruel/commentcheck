// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Go doc link syntax checks for exported doc comments.

package commentcheck

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strings"
)

var (
	qualSymRe  = regexp.MustCompile(`\b([a-z][a-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)\b`)
	typeMethRe = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)\b`)
)

// collectPackageMethods returns the exported Type.Method names declared across
// non-test files of one package.
func collectPackageMethods(files []*ast.File) map[string]struct{} {
	methods := map[string]struct{}{}
	for _, f := range files {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !ast.IsExported(d.Name.Name) || d.Recv == nil || len(d.Recv.List) == 0 {
					continue
				}
				recv := receiverTypeName(d.Recv.List[0].Type)
				if ast.IsExported(recv) {
					methods[recv+"."+d.Name.Name] = struct{}{}
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || !ast.IsExported(ts.Name.Name) {
						continue
					}
					it, ok := ts.Type.(*ast.InterfaceType)
					if !ok || it.Methods == nil {
						continue
					}
					for _, m := range it.Methods.List {
						for _, name := range m.Names {
							if ast.IsExported(name.Name) {
								methods[ts.Name.Name+"."+name.Name] = struct{}{}
							}
						}
					}
				}
			}
		}
	}
	return methods
}

// checkDocLinks reports unlinked pkg.Symbol and Type.Method references in
// exported doc comments of f.
func checkDocLinks(fset *token.FileSet, f *ast.File, pkgMethods map[string]struct{}) []Violation {
	imports := collectFileImports(f)
	if len(imports) == 0 && len(pkgMethods) == 0 {
		return nil
	}
	var vs []Violation
	seen := map[*ast.Comment]struct{}{}
	checkGroup := func(cg *ast.CommentGroup, self string) {
		if cg == nil {
			return
		}
		for _, c := range cg.List {
			if _, ok := seen[c]; ok || !strings.HasPrefix(c.Text, "//") {
				continue
			}
			seen[c] = struct{}{}
			vs = append(vs, checkCommentDocLinks(fset, c, imports, pkgMethods, self)...)
		}
	}

	checkGroup(f.Doc, "")
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !ast.IsExported(d.Name.Name) {
				continue
			}
			self := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) != 0 {
				recv := receiverTypeName(d.Recv.List[0].Type)
				if !ast.IsExported(recv) {
					continue
				}
				self = recv + "." + d.Name.Name
			}
			checkGroup(d.Doc, self)
		case *ast.GenDecl:
			exported := false
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if !ast.IsExported(s.Name.Name) {
						continue
					}
					exported = true
					checkGroup(s.Doc, s.Name.Name)
					checkGroup(s.Comment, s.Name.Name)
					if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
						for _, field := range st.Fields.List {
							checkGroup(field.Doc, s.Name.Name)
							checkGroup(field.Comment, s.Name.Name)
						}
					}
					if it, ok := s.Type.(*ast.InterfaceType); ok && it.Methods != nil {
						for _, m := range it.Methods.List {
							self := s.Name.Name
							if len(m.Names) == 1 {
								self = s.Name.Name + "." + m.Names[0].Name
							}
							checkGroup(m.Doc, self)
							checkGroup(m.Comment, self)
						}
					}
				case *ast.ValueSpec:
					for _, name := range s.Names {
						if ast.IsExported(name.Name) {
							exported = true
							checkGroup(s.Doc, name.Name)
							checkGroup(s.Comment, name.Name)
							break
						}
					}
				}
			}
			if exported {
				checkGroup(d.Doc, "")
			}
		}
	}
	return vs
}

// checkCommentDocLinks scans one // comment line for unlinked symbol references.
func checkCommentDocLinks(fset *token.FileSet, c *ast.Comment, imports, pkgMethods map[string]struct{}, self string) []Violation {
	body := strings.TrimPrefix(c.Text, "//")
	body = strings.TrimPrefix(body, " ")
	if strings.HasPrefix(body, "\t") || strings.HasPrefix(body, "  ") ||
		strings.HasPrefix(body, "go:") || strings.HasPrefix(body, "nolint") || strings.HasPrefix(body, "+") {
		return nil
	}
	var vs []Violation
	file := pathOf(fset, c.Pos())
	line := fset.Position(c.Pos()).Line

	for _, m := range qualSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		pkg := c.Text[m[2]:m[3]]
		sym := c.Text[m[4]:m[5]]
		if _, ok := imports[pkg]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		ref := pkg + "." + sym
		vs = append(vs, Violation{
			File:    file,
			Line:    line,
			Pos:     c.Pos(),
			Message: fmt.Sprintf("doc comment references %s without Go doc link syntax; write [%s]", ref, ref),
		})
	}
	for _, m := range typeMethRe.FindAllStringSubmatchIndex(c.Text, -1) {
		ref := c.Text[m[0]:m[1]]
		if ref == self {
			continue
		}
		if _, ok := pkgMethods[ref]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		vs = append(vs, Violation{
			File:    file,
			Line:    line,
			Pos:     c.Pos(),
			Message: fmt.Sprintf("doc comment references %s without Go doc link syntax; write [%s]", ref, ref),
		})
	}
	return vs
}

// skipDocLinkMatch reports whether a match at pos in comment should not be
// flagged because it is already bracketed, quoted, in a URL, chained, or in a
// Go parameter list.
func skipDocLinkMatch(comment string, pos int) bool {
	if isInsideBrackets(comment, pos) || isInQuotes(comment, pos) || isInGoSig(comment, pos) {
		return true
	}
	if pos > 0 {
		switch comment[pos-1] {
		case '/', ':', '.', '-':
			return true
		}
	}
	if i := strings.LastIndex(comment[:pos], "http"); i >= 0 {
		if strings.HasPrefix(comment[i:], "http://") || strings.HasPrefix(comment[i:], "https://") {
			if strings.LastIndexAny(comment[:pos], " \t") < i {
				return true
			}
		}
	}
	return false
}

func isInsideBrackets(s string, pos int) bool {
	depth := 0
	for i := range pos {
		switch s[i] {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return depth > 0
}

func isInQuotes(s string, pos int) bool {
	inDouble := false
	inBacktick := false
	for i := range pos {
		switch s[i] {
		case '"':
			if !inBacktick {
				inDouble = !inDouble
			}
		case '`':
			if !inDouble {
				inBacktick = !inBacktick
			}
		}
	}
	return inDouble || inBacktick
}

func isInGoSig(s string, pos int) bool {
	open := strings.LastIndexByte(s[:pos], '(')
	closeIdx := strings.LastIndexByte(s[:pos], ')')
	if open <= closeIdx {
		return false
	}
	before := strings.TrimRight(s[open+1:pos], "*[]")
	if len(before) == 0 || before[len(before)-1] != ' ' {
		return false
	}
	trimmed := strings.TrimSpace(before)
	return trimmed != "" && !strings.ContainsAny(trimmed, " \t") && trimmed[0] >= 'a' && trimmed[0] <= 'z'
}

func collectFileImports(f *ast.File) map[string]struct{} {
	m := map[string]struct{}{}
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		var name string
		if imp.Name != nil {
			name = imp.Name.Name
		} else {
			parts := strings.Split(p, "/")
			name = parts[len(parts)-1]
			if len(name) > 1 && name[0] == 'v' && name[1] >= '0' && name[1] <= '9' && len(parts) >= 2 {
				// Standard-library v2 packages such as encoding/json/v2 have
				// package name "json". Keep v1/v2 package names only when the
				// parent is not a versioned module path; in practice, checking
				// both or preferring the non-vN parent matches stdlib.
				name = parts[len(parts)-2]
			}
		}
		if name != "_" && name != "." {
			m[name] = struct{}{}
		}
	}
	return m
}
