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
	qualSymRe    = regexp.MustCompile(`\b([a-z][a-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)(?:\.([A-Z][A-Za-z0-9_]*))?\b`)
	typeMethRe   = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\.([A-Z][A-Za-z0-9_]*)\b`)
	nameSymRe    = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\b`)
	linkMethRe   = regexp.MustCompile(`\[(\*?)((?:[a-z][a-z0-9_]*\.)?[A-Z][A-Za-z0-9_]*)\]\.([A-Z][A-Za-z0-9_]*)\b`)
	chainRe      = regexp.MustCompile(`\[\*?((?:[a-z][a-z0-9_]*\.)?[A-Z][A-Za-z0-9_]*\.[A-Z][A-Za-z0-9_]*)\]((?:\.[A-Z][A-Za-z0-9_]*)+)\b`)
	bracketRefRe = regexp.MustCompile(`\[(\*?)([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*){0,2})\]`)
)

// properNouns are CamelCase product and protocol names. Prose names them more
// often than it refers to a declaration of the same name, which then must be
// linked explicitly.
var properNouns = map[string]struct{}{
	"DeepSeek":    {},
	"GitHub":      {},
	"GitLab":      {},
	"GraphQL":     {},
	"JavaScript":  {},
	"MySQL":       {},
	"OAuth":       {},
	"OpenAI":      {},
	"OpenRouter":  {},
	"PostgreSQL":  {},
	"PowerShell":  {},
	"TypeScript":  {},
	"WebAssembly": {},
	"WebRTC":      {},
	"WebSocket":   {},
	"YouTube":     {},
}

// pkgSymbols indexes exported symbols declared across non-test files of one package.
type pkgSymbols struct {
	all map[string]struct{}
	// names holds the top-level names that a doc comment must link: the
	// CamelCase ones, since a single word such as Client reads as prose.
	names map[string]struct{}
	// members holds Type.Name for methods, interface methods and named struct
	// fields: the members that go/doc links.
	members map[string]struct{}
	// imports maps each package name imported by any file to its path, as
	// go/doc resolves [pkg.Symbol] package-wide. A name that two files import
	// from different paths is ambiguous and absent.
	imports map[string]string
}

// collectPackageSymbols collects exported top-level symbols, CamelCase
// top-level names, Type.Member names, and imports across non-test files of one
// package.
func collectPackageSymbols(files []*ast.File) pkgSymbols {
	syms := pkgSymbols{
		all:     map[string]struct{}{},
		names:   map[string]struct{}{},
		members: map[string]struct{}{},
		imports: map[string]string{},
	}
	ambiguous := map[string]struct{}{}
	addName := func(name string) {
		syms.all[name] = struct{}{}
		if isCamelCase(name) {
			syms.names[name] = struct{}{}
		}
	}
	addMember := func(ref string) {
		syms.members[ref] = struct{}{}
		syms.all[ref] = struct{}{}
	}
	for _, f := range files {
		for name, path := range collectFileImports(f) {
			if _, ok := ambiguous[name]; ok {
				continue
			}
			if old, ok := syms.imports[name]; ok && old != path {
				delete(syms.imports, name)
				ambiguous[name] = struct{}{}
				continue
			}
			syms.imports[name] = path
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !ast.IsExported(d.Name.Name) {
					continue
				}
				if d.Recv == nil || len(d.Recv.List) == 0 {
					addName(d.Name.Name)
					continue
				}
				recv := receiverTypeName(d.Recv.List[0].Type)
				if ast.IsExported(recv) {
					addMember(recv + "." + d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !ast.IsExported(s.Name.Name) {
							continue
						}
						addName(s.Name.Name)
						var list *ast.FieldList
						switch t := s.Type.(type) {
						case *ast.InterfaceType:
							list = t.Methods
						case *ast.StructType:
							list = t.Fields
						}
						if list == nil {
							continue
						}
						// Like go/doc, link named members only, not embedded ones.
						for _, m := range list.List {
							for _, name := range m.Names {
								if ast.IsExported(name.Name) {
									addMember(s.Name.Name + "." + name.Name)
								}
							}
						}
					case *ast.ValueSpec:
						for _, name := range s.Names {
							if !ast.IsExported(name.Name) {
								continue
							}
							addName(name.Name)
						}
					}
				}
			}
		}
	}
	return syms
}

// checkDocLinks reports unlinked pkg.Symbol, Type.Member, and CamelCase
// name references, plus broken doc links, in exported doc comments of f.
func checkDocLinks(fset *token.FileSet, f *ast.File, lines []string, syms pkgSymbols, typesPkg *types.Package) []Violation {
	imports := syms.imports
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
	// resolveImported reports whether the imported package pkgName declares
	// sym, or sym.member when member is set. known is false without type
	// information for the package.
	resolveImported := func(pkgName, sym, member string) (ok, known bool) {
		p, found := importedPkgs[pkgName]
		if !found {
			return false, false
		}
		return resolveTypesSym(p, sym, member), true
	}
	staleImported := func(pkgName, sym, member string) bool {
		p, found := importedPkgs[pkgName]
		if !found {
			return false
		}
		_, stale := unresolvedRef(p, sym, member)
		return stale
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
			if v, ok := checkCommentDocLinks(fset, c, lines, imports, syms, self, resolveImported, staleImported); ok {
				vs = append(vs, v)
			}
			vs = append(vs, checkBrokenDocLinks(fset, c, imports, importedPkgs, syms, typesPkg)...)
			if typesPkg != nil {
				vs = append(vs, checkUnresolvedRefs(fset, c, importedPkgs, typesPkg, self)...)
			}
			vs = append(vs, checkChainedLinks(fset, c, imports, importedPkgs, typesPkg)...)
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
//
// A leading * joins the link, as in [*Type], and [Type].Member becomes
// [Type.Member] when the type has that method or named field. resolveImported
// reports whether an imported package declares a symbol or member;
// staleImported reports whether type information proves one missing, and such
// a reference is left alone.
func checkCommentDocLinks(fset *token.FileSet, c *ast.Comment, lines []string, imports map[string]string, syms pkgSymbols, self string, resolveImported func(pkgName, sym, member string) (ok, known bool), staleImported func(pkgName, sym, member string) bool) (Violation, bool) {
	if skipDocCommentLine(c.Text) {
		return Violation{}, false
	}
	var spans []docLinkSpan
	// withStar extends a span to the * that precedes it.
	withStar := func(start, end int, ref string) docLinkSpan {
		if start > 0 && c.Text[start-1] == '*' {
			return docLinkSpan{start: start - 1, end: end, ref: "*" + ref}
		}
		return docLinkSpan{start: start, end: end, ref: ref}
	}
	for _, m := range linkMethRe.FindAllStringSubmatchIndex(c.Text, -1) {
		typ := c.Text[m[4]:m[5]]
		member := c.Text[m[6]:m[7]]
		var found bool
		if pkgName, name, ok := strings.Cut(typ, "."); ok {
			found, _ = resolveImported(pkgName, name, member)
		} else {
			_, found = syms.members[typ+"."+member]
		}
		if isInQuotes(c.Text, m[0]) || isInURL(c.Text, m[0]) || !found {
			continue
		}
		spans = append(spans, docLinkSpan{start: m[0], end: m[1], ref: typ + "." + member})
	}
	for _, m := range qualSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		pkg := c.Text[m[2]:m[3]]
		sym := c.Text[m[4]:m[5]]
		if _, ok := imports[pkg]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		member := ""
		if m[6] >= 0 {
			member = c.Text[m[6]:m[7]]
		}
		// A missing symbol or member is stale; checkUnresolvedRefs reports it.
		if staleImported(pkg, sym, member) {
			continue
		}
		end, ref := m[5], pkg+"."+sym
		if member != "" {
			if ok, _ := resolveImported(pkg, sym, member); ok {
				end, ref = m[7], ref+"."+member
			}
		}
		spans = append(spans, withStar(m[0], end, ref))
	}
	for _, m := range typeMethRe.FindAllStringSubmatchIndex(c.Text, -1) {
		ref := c.Text[m[0]:m[1]]
		if ref == self {
			continue
		}
		if _, ok := syms.members[ref]; !ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		spans = append(spans, docLinkSpan{start: m[0], end: m[1], ref: ref})
	}
	for _, m := range nameSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		ref := c.Text[m[0]:m[1]]
		// A declaration does not link itself, nor a method its receiver type.
		if ref == self || (self != "" && (strings.HasSuffix(self, "."+ref) || strings.HasPrefix(self, ref+"."))) {
			continue
		}
		if _, ok := syms.names[ref]; !ok {
			continue
		}
		if _, ok := properNouns[ref]; ok {
			continue
		}
		if skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		// Type.Method is matched above; a period that ends a sentence is not a
		// selector. Type[T] is an instantiation, which a link would split.
		if m[1] < len(c.Text) && (c.Text[m[1]] == '[' || (m[1]+1 < len(c.Text) && c.Text[m[1]] == '.' && c.Text[m[1]+1] >= 'A' && c.Text[m[1]+1] <= 'Z')) {
			continue
		}
		spans = append(spans, withStar(m[0], m[1], ref))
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

// checkUnresolvedRefs reports unlinked pkg.Symbol, pkg.Type.Member, and
// Type.Member references in c that type information proves do not exist, such
// as a method that moved to another type. They get no fix: the right target
// needs judgment. A member is missing only when the type has no field or
// method of that name, promoted ones included, so an informal Type.Member
// reference to an embedded member is not reported.
func checkUnresolvedRefs(fset *token.FileSet, c *ast.Comment, importedPkgs map[string]*types.Package, typesPkg *types.Package, self string) []Violation {
	if skipDocCommentLine(c.Text) {
		return nil
	}
	var refs []string
	var where []string
	for _, m := range qualSymRe.FindAllStringSubmatchIndex(c.Text, -1) {
		p, ok := importedPkgs[c.Text[m[2]:m[3]]]
		if !ok || skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		member := ""
		if m[6] >= 0 {
			member = c.Text[m[6]:m[7]]
		}
		if ref, ok := unresolvedRef(p, c.Text[m[4]:m[5]], member); ok {
			refs = append(refs, c.Text[m[2]:m[3]]+"."+ref)
			where = append(where, "package "+c.Text[m[2]:m[3]])
		}
	}
	for _, m := range typeMethRe.FindAllStringSubmatchIndex(c.Text, -1) {
		if c.Text[m[0]:m[1]] == self || skipDocLinkMatch(c.Text, m[0]) {
			continue
		}
		// Only a declared type with a missing member is reported: Type.Word
		// text whose Type is not declared is prose.
		if ref, ok := unresolvedRef(typesPkg, c.Text[m[2]:m[3]], c.Text[m[4]:m[5]]); ok && strings.Contains(ref, ".") {
			refs = append(refs, ref)
			where = append(where, "this package")
		}
	}
	vs := make([]Violation, 0, len(refs))
	for i, ref := range refs {
		vs = append(vs, Violation{
			File:    pathOf(fset, c.Pos()),
			Line:    fset.Position(c.Pos()).Line,
			Pos:     c.Pos(),
			Message: fmt.Sprintf("doc comment references %s, which does not resolve in %s", ref, where[i]),
		})
	}
	return vs
}

// checkChainedLinks reports a link followed by more members, such as
// [Result.Usage].FinishReason: go doc links one level of members only, so the
// trailing members render as plain text. With type information, the message
// names the link to the last member on its own type, such as
// [Usage.FinishReason]. It has no fix, because the sentence usually needs
// rewording around the new link.
func checkChainedLinks(fset *token.FileSet, c *ast.Comment, imports map[string]string, importedPkgs map[string]*types.Package, typesPkg *types.Package) []Violation {
	if skipDocCommentLine(c.Text) {
		return nil
	}
	var vs []Violation
	for _, m := range chainRe.FindAllStringSubmatchIndex(c.Text, -1) {
		if isInQuotes(c.Text, m[0]) || isInURL(c.Text, m[0]) {
			continue
		}
		chain := c.Text[m[0]:m[1]]
		hint := "link the last member on its own type instead"
		if ref, ok := chainTarget(c.Text[m[2]:m[3]], strings.Split(c.Text[m[4]+1:m[5]], "."), imports, importedPkgs, typesPkg); ok {
			hint = "write [" + ref + "] instead"
		}
		vs = append(vs, Violation{
			File:    pathOf(fset, c.Pos()),
			Line:    fset.Position(c.Pos()).Line,
			Pos:     c.Pos(),
			Message: fmt.Sprintf("doc comment chains %s, which go doc does not link; %s", chain, hint),
		})
	}
	return vs
}

// chainTarget follows the fields of link through members and returns the doc
// link of the last member on the type that declares it, qualified by its
// import name when another package declares it.
func chainTarget(link string, members []string, imports map[string]string, importedPkgs map[string]*types.Package, typesPkg *types.Package) (string, bool) {
	if typesPkg == nil {
		return "", false
	}
	pkg := typesPkg
	parts := strings.Split(link, ".")
	if len(parts) == 3 {
		p, ok := importedPkgs[parts[0]]
		if !ok {
			return "", false
		}
		pkg, parts = p, parts[1:]
	}
	tn, ok := pkg.Scope().Lookup(parts[0]).(*types.TypeName)
	if !ok {
		return "", false
	}
	typ := tn.Type()
	for _, name := range append([]string{parts[1]}, members[:len(members)-1]...) {
		field, ok := lookupField(typ, name)
		if !ok {
			return "", false
		}
		typ = field
	}
	last := members[len(members)-1]
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = ptr.Elem()
	}
	named, ok := typ.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return "", false
	}
	if o, _, _ := types.LookupFieldOrMethod(named, true, named.Obj().Pkg(), last); o == nil {
		return "", false
	}
	ref := named.Obj().Name() + "." + last
	if p := named.Obj().Pkg(); p != typesPkg {
		name := ""
		for n, path := range imports {
			if path == p.Path() && (name == "" || n < name) {
				name = n
			}
		}
		if name == "" {
			return "", false
		}
		ref = name + "." + ref
	}
	return ref, true
}

// lookupField returns the type of the field name of typ, dereferencing
// pointers. A method or a missing name ends the chain.
func lookupField(typ types.Type, name string) (types.Type, bool) {
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = ptr.Elem()
	}
	named, ok := typ.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return nil, false
	}
	o, _, _ := types.LookupFieldOrMethod(named, true, named.Obj().Pkg(), name)
	v, ok := o.(*types.Var)
	if !ok {
		return nil, false
	}
	return v.Type(), true
}

// unresolvedRef returns the part of sym, or sym.member, that pkg proves
// missing. A missing exported symbol is reported alone. A member is reported
// only when sym is a type without any field or method of that name.
func unresolvedRef(pkg *types.Package, sym, member string) (string, bool) {
	obj := pkg.Scope().Lookup(sym)
	if obj == nil {
		return sym, true
	}
	tn, ok := obj.(*types.TypeName)
	if member == "" || !ok {
		return "", false
	}
	if o, _, _ := types.LookupFieldOrMethod(tn.Type(), true, pkg, member); o != nil {
		return "", false
	}
	return sym + "." + member, true
}

// checkBrokenDocLinks reports bracketed Go doc links in c that do not resolve
// to a declared symbol, method, or named field.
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

func resolvePackageSym(name, member string, syms pkgSymbols, typesPkg *types.Package) bool {
	if typesPkg != nil {
		return resolveTypesSym(typesPkg, name, member)
	}
	if member == "" {
		_, ok := syms.all[name]
		return ok
	}
	_, ok := syms.members[name+"."+member]
	return ok
}

// resolveTypesSym reports whether pkg exports name and, when member is set,
// whether the type has that method or named struct field.
func resolveTypesSym(pkg *types.Package, name, member string) bool {
	if pkg == nil {
		return true
	}
	obj := pkg.Scope().Lookup(name)
	if obj == nil || !obj.Exported() {
		return false
	}
	if member == "" {
		return true
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return false
	}
	t := tn.Type()
	if types.NewMethodSet(t).Lookup(pkg, member) != nil || types.NewMethodSet(types.NewPointer(t)).Lookup(pkg, member) != nil {
		return true
	}
	// Like go/doc, link named fields only, not embedded or promoted ones.
	if st, ok := t.Underlying().(*types.Struct); ok {
		for f := range st.Fields() {
			if f.Name() == member && !f.Embedded() {
				return true
			}
		}
	}
	return false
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
