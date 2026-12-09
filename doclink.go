// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Go doc link syntax and target resolution checks for exported doc comments.

package commentcheck

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"iter"
	"regexp"
	"slices"
	"strings"
)

var (
	qualSymRe    = regexp.MustCompile(`\b([a-z][a-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)\b`)
	typeMethRe   = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)\b`)
	constSymRe   = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\b`)
	bracketRefRe = regexp.MustCompile(`\[(\*?)([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*){0,2})\]`)
)

// pkgSymbols indexes exported symbols declared across non-test files of one package.
type pkgSymbols struct {
	all     map[string]struct{}
	consts  map[string]struct{}
	methods map[string]struct{}
}

// collectPackageSymbols collects exported top-level symbols, CamelCase
// constants, and Type.Method names declared across non-test files of one package.
func collectPackageSymbols(files []*ast.File) pkgSymbols {
	syms := pkgSymbols{
		all:     map[string]struct{}{},
		consts:  map[string]struct{}{},
		methods: map[string]struct{}{},
	}
	for _, f := range files {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !ast.IsExported(d.Name.Name) {
					continue
				}
				if d.Recv == nil || len(d.Recv.List) == 0 {
					syms.all[d.Name.Name] = struct{}{}
					continue
				}
				recv := receiverTypeName(d.Recv.List[0].Type)
				if ast.IsExported(recv) {
					ref := recv + "." + d.Name.Name
					syms.methods[ref] = struct{}{}
					syms.all[ref] = struct{}{}
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !ast.IsExported(s.Name.Name) {
							continue
						}
						syms.all[s.Name.Name] = struct{}{}
						it, ok := s.Type.(*ast.InterfaceType)
						if !ok || it.Methods == nil {
							continue
						}
						for _, m := range it.Methods.List {
							for _, name := range m.Names {
								if ast.IsExported(name.Name) {
									ref := s.Name.Name + "." + name.Name
									syms.methods[ref] = struct{}{}
									syms.all[ref] = struct{}{}
								}
							}
						}
					case *ast.ValueSpec:
						for _, name := range s.Names {
							if !ast.IsExported(name.Name) {
								continue
							}
							syms.all[name.Name] = struct{}{}
							if d.Tok == token.CONST && isCamelCase(name.Name) {
								syms.consts[name.Name] = struct{}{}
							}
						}
					}
				}
			}
		}
	}
	return syms
}

// checkDocLinks reports unlinked pkg.Symbol, Type.Method, and CamelCase const
// references, plus broken doc links, in exported doc comments of f.
func checkDocLinks(fset *token.FileSet, f *ast.File, lines []string, syms pkgSymbols, typesPkg *types.Package) []Violation {
	imports := collectFileImports(f)
	importedPkgs := map[string]*types.Package{}
	if typesPkg != nil {
		byPath := make(map[string]*types.Package, len(typesPkg.Imports()))
		for _, imp := range typesPkg.Imports() {
			byPath[imp.Path()] = imp
		}
		for name, path := range imports {
			if p, ok := byPath[path]; ok {
				importedPkgs[name] = p
			}
		}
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
			if v, ok := checkCommentDocLinks(fset, c, lines, imports, syms, self); ok {
				vs = append(vs, v)
			}
			vs = append(vs, checkBrokenDocLinks(fset, c, imports, importedPkgs, syms, typesPkg)...)
		}
	}

	for cg, self := range exportedDocGroups(f) {
		checkGroup(cg, self)
	}
	return vs
}

// exportedDocGroups yields each comment group rendered in Go documentation for
// exported declarations in f, paired with the owning symbol name.
func exportedDocGroups(f *ast.File) iter.Seq2[*ast.CommentGroup, string] {
	return func(yield func(*ast.CommentGroup, string) bool) {
		if f.Doc != nil && !yield(f.Doc, "") {
			return
		}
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
				if d.Doc != nil && !yield(d.Doc, self) {
					return
				}
			case *ast.GenDecl:
				exported := false
				selfDecl := ""
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !ast.IsExported(s.Name.Name) {
							continue
						}
						exported = true
						if len(d.Specs) == 1 {
							selfDecl = s.Name.Name
						}
						if s.Doc != nil && !yield(s.Doc, s.Name.Name) {
							return
						}
						if s.Comment != nil && !yield(s.Comment, s.Name.Name) {
							return
						}
						if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
							for _, field := range st.Fields.List {
								if !isExportedField(field) {
									continue
								}
								fSelf := s.Name.Name
								if len(field.Names) == 1 {
									fSelf = field.Names[0].Name
								}
								if field.Doc != nil && !yield(field.Doc, fSelf) {
									return
								}
								if field.Comment != nil && !yield(field.Comment, fSelf) {
									return
								}
							}
						}
						if it, ok := s.Type.(*ast.InterfaceType); ok && it.Methods != nil {
							for _, m := range it.Methods.List {
								if !isExportedField(m) {
									continue
								}
								mSelf := s.Name.Name
								if len(m.Names) == 1 {
									mSelf = s.Name.Name + "." + m.Names[0].Name
								}
								if m.Doc != nil && !yield(m.Doc, mSelf) {
									return
								}
								if m.Comment != nil && !yield(m.Comment, mSelf) {
									return
								}
							}
						}
					case *ast.ValueSpec:
						for _, name := range s.Names {
							if !ast.IsExported(name.Name) {
								continue
							}
							exported = true
							if len(d.Specs) == 1 {
								selfDecl = name.Name
							}
							if s.Doc != nil && !yield(s.Doc, name.Name) {
								return
							}
							if s.Comment != nil && !yield(s.Comment, name.Name) {
								return
							}
							break
						}
					}
				}
				if exported && d.Doc != nil && !yield(d.Doc, selfDecl) {
					return
				}
			}
		}
	}
}

// isExportedField reports whether a struct field or interface method/embedded
// type is exported and therefore rendered by go doc.
func isExportedField(f *ast.Field) bool {
	if len(f.Names) == 0 {
		return ast.IsExported(embeddedTypeName(f.Type))
	}
	for _, n := range f.Names {
		if ast.IsExported(n.Name) {
			return true
		}
	}
	return false
}

// embeddedTypeName returns the identifier name of an embedded field type,
// unwrapping pointers, type arguments, and package selectors.
func embeddedTypeName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.SelectorExpr:
		return expr.Sel.Name
	case *ast.StarExpr:
		return embeddedTypeName(expr.X)
	case *ast.IndexExpr:
		return embeddedTypeName(expr.X)
	case *ast.IndexListExpr:
		return embeddedTypeName(expr.X)
	default:
		return receiverTypeName(expr)
	}
}

type docLinkSpan struct {
	start, end int
	ref        string
}

// checkCommentDocLinks scans one // comment line for unlinked symbol references
// and returns a single violation with an in-place [Fix] when any are found.
func checkCommentDocLinks(fset *token.FileSet, c *ast.Comment, lines []string, imports map[string]string, syms pkgSymbols, self string) (Violation, bool) {
	if skipDocCommentLine(c.Text) {
		return Violation{}, false
	}
	var spans []docLinkSpan
	for _, m := range qualSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		pkg := c.Text[m[2]:m[3]]
		sym := c.Text[m[4]:m[5]]
		if _, ok := imports[pkg]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		spans = append(spans, docLinkSpan{start: m[0], end: m[1], ref: pkg + "." + sym})
	}
	for _, m := range typeMethRe.FindAllStringSubmatchIndex(c.Text, -1) {
		ref := c.Text[m[0]:m[1]]
		if ref == self {
			continue
		}
		if _, ok := syms.methods[ref]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		spans = append(spans, docLinkSpan{start: m[0], end: m[1], ref: ref})
	}
	for _, m := range constSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		ref := c.Text[m[0]:m[1]]
		if ref == self || (self != "" && strings.HasSuffix(self, "."+ref)) {
			continue
		}
		if _, ok := syms.consts[ref]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		if m[1] < len(c.Text) && c.Text[m[1]] == '.' {
			continue
		}
		spans = append(spans, docLinkSpan{start: m[0], end: m[1], ref: ref})
	}
	if len(spans) == 0 {
		return Violation{}, false
	}
	slices.SortFunc(spans, func(a, b docLinkSpan) int {
		return cmp.Compare(a.start, b.start)
	})
	// Drop any overlapping span (e.g. pkg.Type.Method matched twice).
	filtered := spans[:0]
	for _, s := range spans {
		if len(filtered) > 0 && s.start < filtered[len(filtered)-1].end {
			continue
		}
		filtered = append(filtered, s)
	}
	spans = filtered

	var rewritten strings.Builder
	last := 0
	refs := make([]string, 0, len(spans))
	bracketed := make([]string, 0, len(spans))
	for _, s := range spans {
		rewritten.WriteString(c.Text[last:s.start])
		rewritten.WriteByte('[')
		rewritten.WriteString(s.ref)
		rewritten.WriteByte(']')
		last = s.end
		refs = append(refs, s.ref)
		bracketed = append(bracketed, "["+s.ref+"]")
	}
	rewritten.WriteString(c.Text[last:])

	file := pathOf(fset, c.Pos())
	line := fset.Position(c.Pos()).Line
	v := Violation{
		File:    file,
		Line:    line,
		Pos:     c.Pos(),
		Message: fmt.Sprintf("doc comment references %s without Go doc link syntax; write %s", strings.Join(refs, ", "), strings.Join(bracketed, ", ")),
	}
	if line >= 1 && line <= len(lines) {
		origLine := lines[line-1]
		if idx := strings.Index(origLine, c.Text); idx >= 0 {
			v.Fix = &Fix{
				File:  file,
				Start: line,
				End:   line,
				Text:  origLine[:idx] + rewritten.String() + origLine[idx+len(c.Text):],
			}
		}
	}
	return v, true
}

// checkBrokenDocLinks reports bracketed Go doc links in c that do not resolve
// to a declared symbol or method.
func checkBrokenDocLinks(
	fset *token.FileSet,
	c *ast.Comment,
	imports map[string]string,
	importedPkgs map[string]*types.Package,
	syms pkgSymbols,
	typesPkg *types.Package,
) []Violation {
	if skipDocCommentLine(c.Text) {
		return nil
	}
	var vs []Violation
	file := pathOf(fset, c.Pos())
	line := fset.Position(c.Pos()).Line

	for _, m := range bracketRefRe.FindAllStringSubmatchIndex(c.Text, -1) {
		start, end := m[0], m[1]
		// Skip Markdown links [Text](url), [Text]: url, [Text][ref], quotes, and URLs.
		if end < len(c.Text) && (c.Text[end] == '(' || c.Text[end] == ':' || c.Text[end] == '[') {
			continue
		}
		if isInQuotes(c.Text, start) || isInURL(c.Text, start) {
			continue
		}
		ref := c.Text[m[4]:m[5]]
		parts := strings.Split(ref, ".")
		switch len(parts) {
		case 1:
			// Bare [Symbol]: only check CamelCase identifiers to avoid prose
			// words ([Note]), acronyms ([RFC]), and type parameters ([T]).
			sym := parts[0]
			if !isCamelCase(sym) {
				continue
			}
			if !resolvePackageSym(sym, "", syms, typesPkg) {
				vs = append(vs, Violation{
					File:    file,
					Line:    line,
					Pos:     c.Pos(),
					Message: fmt.Sprintf("doc comment link [%s] does not resolve in this package", ref),
				})
			}
		case 2:
			first, second := parts[0], parts[1]
			if first[0] >= 'a' && first[0] <= 'z' {
				if _, ok := imports[first]; !ok {
					continue
				}
				impPkg, ok := importedPkgs[first]
				if !ok {
					continue
				}
				if !resolveTypesSym(impPkg, second, "") {
					vs = append(vs, Violation{
						File:    file,
						Line:    line,
						Pos:     c.Pos(),
						Message: fmt.Sprintf("doc comment link [%s] does not resolve in package %s", ref, first),
					})
				}
			} else if !resolvePackageSym(first, second, syms, typesPkg) {
				vs = append(vs, Violation{
					File:    file,
					Line:    line,
					Pos:     c.Pos(),
					Message: fmt.Sprintf("doc comment link [%s] does not resolve in this package", ref),
				})
			}
		case 3:
			pkgName, typeName, methName := parts[0], parts[1], parts[2]
			if pkgName[0] < 'a' || pkgName[0] > 'z' {
				continue
			}
			if _, ok := imports[pkgName]; !ok {
				continue
			}
			impPkg, ok := importedPkgs[pkgName]
			if !ok {
				continue
			}
			if !resolveTypesSym(impPkg, typeName, methName) {
				vs = append(vs, Violation{
					File:    file,
					Line:    line,
					Pos:     c.Pos(),
					Message: fmt.Sprintf("doc comment link [%s] does not resolve in package %s", ref, pkgName),
				})
			}
		}
	}
	return vs
}

func resolvePackageSym(name, method string, syms pkgSymbols, typesPkg *types.Package) bool {
	if typesPkg != nil {
		return resolveTypesSym(typesPkg, name, method)
	}
	if method == "" {
		_, ok := syms.all[name]
		return ok
	}
	_, ok := syms.methods[name+"."+method]
	return ok
}

func resolveTypesSym(pkg *types.Package, name, method string) bool {
	if pkg == nil {
		return true
	}
	obj := pkg.Scope().Lookup(name)
	if obj == nil || !obj.Exported() {
		return false
	}
	if method == "" {
		return true
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return false
	}
	t := tn.Type()
	if types.NewMethodSet(t).Lookup(pkg, method) != nil {
		return true
	}
	return types.NewMethodSet(types.NewPointer(t)).Lookup(pkg, method) != nil
}

func skipDocCommentLine(text string) bool {
	body := strings.TrimPrefix(text, "//")
	body = strings.TrimPrefix(body, " ")
	return strings.HasPrefix(body, "\t") || strings.HasPrefix(body, "  ") ||
		strings.HasPrefix(body, "go:") || strings.HasPrefix(body, "nolint") || strings.HasPrefix(body, "+")
}

// skipDocLinkMatch reports whether a match at pos in comment should not be
// flagged because it is already bracketed, quoted, in a URL, chained, or in a
// Go parameter list.
func skipDocLinkMatch(comment string, pos int) bool {
	if isInsideBrackets(comment, pos) || isInQuotes(comment, pos) || isInGoSig(comment, pos) || isInURL(comment, pos) {
		return true
	}
	if pos > 0 {
		switch comment[pos-1] {
		case '/', ':', '.', '-':
			return true
		}
	}
	return false
}

func isInURL(comment string, pos int) bool {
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
	if before == "" || before[len(before)-1] != ' ' {
		return false
	}
	trimmed := strings.TrimSpace(before)
	return trimmed != "" && !strings.ContainsAny(trimmed, " \t") && trimmed[0] >= 'a' && trimmed[0] <= 'z'
}

func isCamelCase(s string) bool {
	upper := 0
	lower := 0
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			upper++
		case r >= 'a' && r <= 'z':
			lower++
		}
	}
	return upper >= 2 && lower >= 1
}

// collectFileImports maps each imported package identifier in f to its import path.
func collectFileImports(f *ast.File) map[string]string {
	m := map[string]string{}
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		var name string
		if imp.Name != nil {
			name = imp.Name.Name
		} else {
			parts := strings.Split(p, "/")
			name = parts[len(parts)-1]
			if len(name) > 1 && name[0] == 'v' && name[1] >= '0' && name[1] <= '9' && len(parts) >= 2 {
				name = parts[len(parts)-2]
			}
		}
		if name != "_" && name != "." {
			m[name] = p
		}
	}
	return m
}
