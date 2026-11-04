//go:build ignore

// scripts/symbol-map.go — 生成 docs/symbol-map.md（符号地图）与 AGENTS.md 摘要块。
//
// 用法:
//
//	go run scripts/symbol-map.go --write   // 重新生成文档 + AGENTS.md 摘要块
//	go run scripts/symbol-map.go --check   // 严格比对（行号漂移/符号增删 → 退出码 1）
//	go run scripts/symbol-map.go --verify  // 语义比对（符号存在性/镜像同步/摘要块在位；行号漂移只警告）
//	go run scripts/symbol-map.go --audit   // 打印候选符号扇入排名，供人工挑选
//
// 每台机器需要启用一次提交钩子: git config core.hooksPath .githooks
//
// 解析手段: Go 侧使用标准库 go/ast + go/parser（真 AST，非正则）；
// TS/JSON 侧使用本文件自带的词法扫描器，理由见 docLimitations()。
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// ---------------------------------------------------------------------------
// 全局配置
// ---------------------------------------------------------------------------

// skipDirNames 是完全不进入索引的目录名（构建产物、依赖、素材、缓存）。
var skipDirNames = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true,
	"build-artifacts": true, ".git": true, ".qoder": true, ".trellis": true,
	"assets": true, "backups": true, "备份": true, "data": true, "logs": true,
	"tmp": true, "graphflow-out": true, "bin": true, "__pycache__": true,
	"coverage": true, ".next": true, ".turbo": true, "electron": true,
}

// skipDirPaths 按仓库相对路径（斜杠分隔）整体排除的目录。
// web/default 是本地主力前端，必须保留索引；只排除上游 classic 前端源码。
var skipDirPaths = map[string]bool{
	"docs":         true, // 文档只作为数据文件参与镜像比对，不进代码索引
	"e2e":          true,
	"web/src":      true,
	"web/docusaur": true,
	"scripts":      true, // 本生成器自身
	".github":      true,
}

type lang int

const (
	langGo lang = iota
	langTS
)

// ---------------------------------------------------------------------------
// 数据结构
// ---------------------------------------------------------------------------

type goFile struct {
	rel        string // 仓库相对路径，斜杠分隔
	abs        string
	pkg        string
	importPath string
	imports    map[string]string // 本地引用名 -> import path
	test       bool
	declNames  []string // 该文件内声明的导出包级符号名（用于同包跨文件引用）
}

type tsFile struct {
	rel     string
	abs     string
	imports []tsImport
	test    bool
}

type tsImport struct {
	target string // 解析后的仓库相对路径；外部包为空
	line   int
	names  []tsImportName
}

type tsImportName struct {
	local string
	orig  string
}

type Decl struct {
	Key  string // "github.com/x/y#Name" 或 "web/default/src/a.ts#NAME"
	Name string
	Kind string // const/var/type/func/method/interface/struct/function/class/object/array/...
	File string // rel path
	Line int
	End  int
	Lang lang
}

type Ref struct {
	File      string
	Line      int
	Enclosing string
	Test      bool
}

type Index struct {
	root      string
	decls     map[string]*Decl
	byName    map[string][]*Decl
	pkgByRel  map[string]string
	refs      map[string][]Ref
	goFiles   []goFile
	tsFiles   []tsFile
	dataFiles []string
	tsSrcRoot string
}

func newIndex() *Index {
	return &Index{
		decls:    map[string]*Decl{},
		byName:   map[string][]*Decl{},
		pkgByRel: map[string]string{},
		refs:     map[string][]Ref{},
	}
}

func (ix *Index) addRef(key string, r Ref) {
	ix.refs[key] = append(ix.refs[key], r)
}

// Importers 返回引用该符号的文件数（不含声明所在文件）。
// excludeTests=true 时只统计生产代码进口方。
func (ix *Index) Importers(key string, excludeTests bool) int {
	seen := map[string]bool{}
	self := ""
	if d, ok := ix.decls[key]; ok {
		self = d.File
	}
	for _, r := range ix.refs[key] {
		if r.File == self || r.File == "" {
			continue
		}
		if excludeTests && r.Test {
			continue
		}
		seen[r.File] = true
	}
	return len(seen)
}

func (ix *Index) importerList(key string, excludeTests bool) []Ref {
	self := ""
	if d, ok := ix.decls[key]; ok {
		self = d.File
	}
	latest := map[string]Ref{}
	var order []string
	for _, r := range ix.refs[key] {
		if r.File == self || r.File == "" {
			continue
		}
		if excludeTests && r.Test {
			continue
		}
		if _, ok := latest[r.File]; !ok {
			order = append(order, r.File)
		}
		// 保留首个引用点（行号最小），便于定位
		prev, ok := latest[r.File]
		if !ok || r.Line < prev.Line {
			latest[r.File] = r
		}
	}
	sort.Strings(order)
	out := make([]Ref, 0, len(order))
	for _, f := range order {
		out = append(out, latest[f])
	}
	return out
}

func (ix *Index) mentions(key string) int {
	n := 0
	self := ""
	if d, ok := ix.decls[key]; ok {
		self = d.File
	}
	for _, r := range ix.refs[key] {
		if r.File != self {
			n++
		}
	}
	return n
}

func (ix *Index) enclosingFuncs(key string) int {
	seen := map[string]bool{}
	for _, r := range ix.refs[key] {
		if r.Enclosing != "" {
			seen[r.Enclosing] = true
		}
	}
	return len(seen)
}

// ---------------------------------------------------------------------------
// 仓库定位与 module path
// ---------------------------------------------------------------------------

func findRepoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := cwd
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			if strings.Contains(string(b), "module github.com/QuantumNous/new-api") {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("未找到仓库根（go.mod 中 module github.com/QuantumNous/new-api）；当前目录 %s", cwd)
		}
		dir = parent
	}
}

// modulePrefixes: 目录（相对仓库根，斜杠）-> module path
type moduleSet struct {
	entries []moduleEntry
}

type moduleEntry struct {
	dir    string // 相对仓库根，斜杠，"" 表示根
	prefix string
}

func loadModules(root string) (*moduleSet, error) {
	ms := &moduleSet{}
	for _, rel := range []string{"", "relaykit", "tokenkit"} {
		p := filepath.Join(root, filepath.FromSlash(rel), "go.mod")
		b, err := os.ReadFile(p)
		if err != nil {
			if rel == "" {
				return nil, err
			}
			continue
		}
		line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
		if !strings.HasPrefix(line, "module ") {
			continue
		}
		ms.entries = append(ms.entries, moduleEntry{dir: rel, prefix: strings.TrimSpace(strings.TrimPrefix(line, "module "))})
	}
	// 深目录优先，保证子 module 不被根 module 吞掉
	sort.Slice(ms.entries, func(i, j int) bool {
		return strings.Count(ms.entries[i].dir, "/") > strings.Count(ms.entries[j].dir, "/")
	})
	return ms, nil
}

func (ms *moduleSet) importPathFor(relDir string) (string, bool) {
	for _, e := range ms.entries {
		if e.dir == "" {
			if relDir == "" {
				return e.prefix, true
			}
			// 根 module 覆盖除子 module 之外的目录，交由调用方顺序保证
			return path.Join(e.prefix, relDir), true
		}
		if relDir == e.dir || strings.HasPrefix(relDir, e.dir+"/") {
			sub := strings.TrimPrefix(relDir, e.dir)
			sub = strings.TrimPrefix(sub, "/")
			if sub == "" {
				return e.prefix, true
			}
			return path.Join(e.prefix, sub), true
		}
	}
	return "", false
}

// ---------------------------------------------------------------------------
// 目录遍历
// ---------------------------------------------------------------------------

func (ix *Index) walk(root string) error {
	ix.root = root
	var goRels, tsRels []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 读不到的目录（权限/软链）直接跳过
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		base := path.Base(rel)
		if d.IsDir() {
			if skipDirNames[base] || skipDirPaths[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(rel, "docs/") || strings.HasPrefix(rel, "scripts/") {
			return nil
		}
		switch {
		case strings.HasSuffix(rel, ".go"):
			goRels = append(goRels, rel)
		case (strings.HasSuffix(rel, ".ts") || strings.HasSuffix(rel, ".tsx")) && strings.HasPrefix(rel, "web/default/src/"):
			if !strings.HasSuffix(rel, ".gen.ts") && !strings.HasSuffix(rel, ".gen.tsx") {
				tsRels = append(tsRels, rel)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(goRels)
	sort.Strings(tsRels)
	fmt.Fprintf(os.Stderr, "扫描: Go %d 文件, TS/TSX %d 文件\n", len(goRels), len(tsRels))
	for _, rel := range goRels {
		if err := ix.indexGoFile(root, rel); err != nil {
			fmt.Fprintf(os.Stderr, "跳过 %s: %v\n", rel, err)
		}
	}
	res := &tsModuleResolver{known: map[string]bool{}}
	for _, rel := range tsRels {
		res.known[rel] = true
	}
	for _, rel := range ix.extraDataFiles(root) {
		res.known[rel] = true
		ix.dataFiles = append(ix.dataFiles, rel)
	}
	for _, rel := range tsRels {
		ix.indexTSFile(root, rel, res)
	}
	ix.tsSrcRoot = "web/default/src"
	return nil
}

// extraDataFiles 收集参与镜像比对的 JSON 数据文件（不建符号索引）。
func (ix *Index) extraDataFiles(root string) []string {
	var out []string
	for _, rel := range []string{
		"web/default/src/i18n/locales/en.json",
		"web/default/src/i18n/locales/zh.json",
		"web/default/src/i18n/locales/fr.json",
		"web/default/src/i18n/locales/ja.json",
		"web/default/src/i18n/locales/ru.json",
		"web/default/src/i18n/locales/vi.json",
		"docs/plugin-api/v1.schema.json",
		"docs/openapi/api.json",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			out = append(out, rel)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Go：真 AST 解析
// ---------------------------------------------------------------------------

func exported(name string) bool {
	r := firstRune(name)
	return r != 0 && unicode.IsUpper(r)
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func (ix *Index) indexGoFile(root, rel string) error {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, abs, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("解析失败: %w", err)
	}
	if f.Name == nil {
		return fmt.Errorf("无 package 名")
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	importPath, ok := goModules.importPathFor(dir)
	if !ok {
		return fmt.Errorf("无法确定 module 路径: %s", dir)
	}
	gf := goFile{rel: rel, abs: abs, pkg: f.Name.Name, importPath: importPath,
		imports: map[string]string{}, test: strings.HasSuffix(rel, "_test.go")}
	ix.pkgByRel[rel] = importPath
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		gf.imports[name] = p
	}
	for _, d := range f.Decls {
		switch dd := d.(type) {
		case *ast.FuncDecl:
			if dd.Name == nil || !exported(dd.Name.Name) || gf.test {
				continue
			}
			kind := "func"
			if dd.Recv != nil {
				kind = "method"
			}
			ix.addDecl(&Decl{Key: importPath + "#" + dd.Name.Name, Name: dd.Name.Name, Kind: kind,
				File: rel, Line: fset.Position(dd.Pos()).Line, End: fset.Position(dd.End()).Line, Lang: langGo})
			gf.declNames = append(gf.declNames, dd.Name.Name)
		case *ast.GenDecl:
			ix.addGenDecl(dd, fset, importPath, rel, &gf, gf.test)
		}
	}
	ix.goFiles = append(ix.goFiles, gf)
	return nil
}

func (ix *Index) addGenDecl(gd *ast.GenDecl, fset *token.FileSet, importPath, rel string, gf *goFile, isTest bool) {
	for _, s := range gd.Specs {
		switch sp := s.(type) {
		case *ast.ValueSpec:
			for _, n := range sp.Names {
				if !exported(n.Name) || isTest {
					continue
				}
				kind := "var"
				if gd.Tok == token.CONST {
					kind = "const"
				}
				ix.addDecl(&Decl{Key: importPath + "#" + n.Name, Name: n.Name, Kind: kind, File: rel,
					Line: fset.Position(n.Pos()).Line, End: fset.Position(n.Pos()).Line, Lang: langGo})
				gf.declNames = append(gf.declNames, n.Name)
			}
		case *ast.TypeSpec:
			if !exported(sp.Name.Name) || isTest {
				continue
			}
			kind := "type"
			switch sp.Type.(type) {
			case *ast.StructType:
				kind = "struct"
			case *ast.InterfaceType:
				kind = "interface"
			}
			ix.addDecl(&Decl{Key: importPath + "#" + sp.Name.Name, Name: sp.Name.Name, Kind: kind, File: rel,
				Line: fset.Position(sp.Name.Pos()).Line, End: fset.Position(sp.Pos()).Line, Lang: langGo})
			gf.declNames = append(gf.declNames, sp.Name.Name)
		}
	}
}

func (ix *Index) addDecl(d *Decl) {
	if _, ok := ix.decls[d.Key]; ok {
		return
	}
	ix.decls[d.Key] = d
	ix.byName[d.Name] = append(ix.byName[d.Name], d)
}

// goConstTable 汇总全仓包级 const 的字面量值，供集合抽取时解引用标识符。
var goConstTable = map[string]any{} // "importPath#Name" -> int | string

func (ix *Index) buildConstTable(root string) {
	for _, gf := range ix.goFiles {
		if gf.test {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, gf.abs, nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, s := range gd.Specs {
				vs, ok := s.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, n := range vs.Names {
					if i >= len(vs.Values) {
						continue // iota / 无初值：跳过
					}
					if v, ok := evalLiteral(vs.Values[i]); ok {
						goConstTable[gf.importPath+"#"+n.Name] = v
					}
				}
			}
		}
	}
}

func evalLiteral(e ast.Expr) (any, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		switch v.Kind {
		case token.STRING:
			s, err := strconv.Unquote(v.Value)
			if err != nil {
				return nil, false
			}
			return s, true
		case token.INT:
			n, err := strconv.Atoi(strings.ReplaceAll(v.Value, "_", ""))
			if err != nil {
				return nil, false
			}
			return n, true
		}
	case *ast.UnaryExpr:
		if v.Op == token.SUB {
			if n, ok := evalLiteral(v.X); ok {
				if iv, ok := n.(int); ok {
					return -iv, true
				}
			}
		}
	case *ast.Ident:
		return v.Name, true
	}
	return nil, false
}

// resolveExprValue 已删除：统一使用 resolveMember。

// collectGoSet 取出 var 字面量（map / slice）的 keys 或 values 集合。
func collectGoSet(root, rel, declName, part string) ([]string, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, abs, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	importPath, _ := goModules.importPathFor(dir)
	var out []string
	found := false
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range gd.Specs {
			vs, ok := s.(*ast.ValueSpec)
			if !ok || len(vs.Names) == 0 || vs.Names[0].Name != declName {
				continue
			}
			var lit *ast.CompositeLit
			if len(vs.Values) == 1 {
				if c, ok := vs.Values[0].(*ast.CompositeLit); ok {
					lit = c
				}
			}
			if lit == nil {
				continue
			}
			found = true
			switch lit.Type.(type) {
			case *ast.MapType:
				for _, kv := range lit.Elts {
					e, ok := kv.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					var val ast.Expr
					switch part {
					case "keys":
						val = e.Key
					case "values":
						val = e.Value
					default:
						return nil, fmt.Errorf("未知 part %q", part)
					}
					if sv, ok := resolveMember(val, importPath); ok {
						out = append(out, sv)
					}
				}
			case *ast.ArrayType:
				for _, el := range lit.Elts {
					if part != "values" {
						return nil, fmt.Errorf("切片只支持 values")
					}
					if sv, ok := resolveMember(el, importPath); ok {
						out = append(out, sv)
					}
				}
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("%s 中未找到 %s 的字面量集合", rel, declName)
	}
	return dedupeSorted(out), nil
}

// resolveMember 解析集合成员为字符串：字面量 / 同包或他包 const 引用 / 非字面量则用源码文本。
func resolveMember(e ast.Expr, curImportPath string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			if err != nil {
				return "", false
			}
			return s, true
		}
		if v.Kind == token.INT {
			n, err := strconv.ParseInt(strings.ReplaceAll(v.Value, "_", ""), 10, 64)
			if err != nil {
				return "", false
			}
			return strconv.FormatInt(n, 10), true
		}
		return "", false
	case *ast.Ident:
		if val, ok := goConstTable[curImportPath+"#"+v.Name]; ok {
			return canonicalValue(val), true
		}
		return "", false
	case *ast.SelectorExpr:
		if id, ok := v.X.(*ast.Ident); ok {
			// 需要 import 映射；这里用全表扫描 importPath 后缀匹配
			for key, val := range goConstTable {
				i := strings.LastIndex(key, "#")
				if i < 0 || key[i+1:] != v.Sel.Name {
					continue
				}
				pkgDir := key[:i]
				if strings.HasSuffix(pkgDir, "/"+id.Name) || pkgDir == id.Name {
					return canonicalValue(val), true
				}
			}
		}
		return "", false
	}
	return "", false
}

func canonicalValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	}
	return fmt.Sprintf("%v", v)
}

// constBlockSet 取出指定文件中、名称满足前缀的包级 const 值集合。
func collectGoConsts(root, rel, prefix string) ([]string, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, abs, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	importPath, _ := goModules.importPathFor(dir)
	var out []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, s := range gd.Specs {
			vs, ok := s.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if !strings.HasPrefix(n.Name, prefix) {
					continue
				}
				key := importPath + "#" + n.Name
				if val, ok := goConstTable[key]; ok {
					out = append(out, canonicalValue(val))
					continue
				}
				if i < len(vs.Values) {
					if sv, ok := resolveMember(vs.Values[i], importPath); ok {
						out = append(out, sv)
					}
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 中没有前缀为 %s 的 const", rel, prefix)
	}
	return dedupeSorted(out), nil
}

// ---------------------------------------------------------------------------
// Go：引用图（第二遍解析）
// ---------------------------------------------------------------------------

func (ix *Index) collectGoRefs(root string) {
	// import path -> 该包内文件下标，避免每个文件重扫全仓
	byImportPath := map[string][]int{}
	for i, gf := range ix.goFiles {
		byImportPath[gf.importPath] = append(byImportPath[gf.importPath], i)
	}
	for _, gf := range ix.goFiles {
		// 同包可解析的导出符号（在别的文件里声明）
		samePkg := map[string]*Decl{}
		for _, idx := range byImportPath[gf.importPath] {
			other := ix.goFiles[idx]
			if other.rel == gf.rel {
				continue
			}
			for _, n := range other.declNames {
				if d, ok := ix.decls[gf.importPath+"#"+n]; ok {
					samePkg[n] = d
				}
			}
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, gf.abs, nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		v := &goRefVisitor{ix: ix, gf: gf, samePkg: samePkg, fset: fset}
		v.run(f)
	}
}

type goRefVisitor struct {
	ix         *Index
	f          *ast.File
	gf         goFile
	samePkg    map[string]*Decl
	fset       *token.FileSet
	structKeys map[token.Pos]bool
	enclosing  string
	locals     map[string]bool
}

func (v *goRefVisitor) run(f *ast.File) {
	v.f = f
	v.structKeys = map[token.Pos]bool{}
	// 结构体/切片字面量的 key 是字段名，不是符号引用；先把这些位置挑出来。
	// 显式 map 字面量的 key 是真实表达式（如 ChannelTypeNames 的键），保留。
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if _, isMap := cl.Type.(*ast.MapType); isMap {
			return true
		}
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					v.structKeys[id.Pos()] = true
				}
			}
		}
		return true
	})
	// 每个函数内的局部声明名，避免把局部变量当成包级符号引用
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if x.Body == nil {
				continue
			}
			v.enclosing = funcName(x)
			v.locals = map[string]bool{}
			collectLocalNames(x, v.locals)
			ast.Inspect(x.Body, v.visit)
		case *ast.GenDecl:
			v.enclosing = "(包级)"
			v.locals = nil
			ast.Inspect(x, v.visit)
		default:
			v.enclosing = "(包级)"
			v.locals = nil
			ast.Inspect(d, v.visit)
		}
	}
}

func funcName(fd *ast.FuncDecl) string {
	if fd.Name == nil {
		return "(匿名)"
	}
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		if recv := recvTypeName(fd.Recv.List[0].Type); recv != "" {
			return recv + "." + fd.Name.Name
		}
	}
	return fd.Name.Name
}

func (v *goRefVisitor) visit(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if imp, found := v.gf.imports[id.Name]; found {
				v.record(imp+"#"+x.Sel.Name, x.Sel.Pos())
				return false // 限定引用已记录，x.Sel 不再单独看
			}
		}
		// X 可能是包级变量/类型（要继续看），Sel 是字段或方法名（不是符号引用）
		ast.Inspect(x.X, v.visit)
		return false
	case *ast.Ident:
		if v.locals != nil && v.locals[x.Name] {
			return true
		}
		if v.structKeys[x.Pos()] {
			return true
		}
		if d, ok := v.samePkg[x.Name]; ok {
			v.record(d.Key, x.Pos())
		}
		return true
	}
	return true
}

func (v *goRefVisitor) record(key string, pos token.Pos) {
	d, ok := v.ix.decls[key]
	if !ok || d.File == v.gf.rel {
		return
	}
	v.ix.addRef(key, Ref{File: v.gf.rel, Line: v.fset.Position(pos).Line, Enclosing: v.enclosing, Test: v.gf.test})
}

func recvTypeName(e ast.Expr) string {
	switch t := ast.Unparen(e).(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	}
	return ""
}

func collectLocalNames(fd *ast.FuncDecl, out map[string]bool) {
	if fd.Type != nil {
		for _, fl := range []*ast.FieldList{fd.Type.Params, fd.Type.Results} {
			if fl == nil {
				continue
			}
			for _, p := range fl.List {
				for _, n := range p.Names {
					out[n.Name] = true
				}
			}
		}
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						out[id.Name] = true
					}
				}
			}
		case *ast.DeclStmt:
			if gd, ok := x.Decl.(*ast.GenDecl); ok {
				for _, s := range gd.Specs {
					switch sp := s.(type) {
					case *ast.ValueSpec:
						for _, n := range sp.Names {
							out[n.Name] = true
						}
					case *ast.TypeSpec:
						out[sp.Name.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				for _, e := range []ast.Expr{x.Key, x.Value} {
					if id, ok := e.(*ast.Ident); ok && id.Name != "_" {
						out[id.Name] = true
					}
				}
			}
		case *ast.TypeSwitchStmt:
			if as, ok := x.Assign.(*ast.AssignStmt); ok && as.Tok == token.DEFINE {
				for _, lhs := range as.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						out[id.Name] = true
					}
				}
			}
		case *ast.FuncLit:
			if x.Type != nil {
				for _, p := range x.Type.Params.List {
					for _, n := range p.Names {
						out[n.Name] = true
					}
				}
			}
		}
		return true
	})
}

// ---------------------------------------------------------------------------
// TS / JSON：确定性词法扫描
//
// 为什么不用 typescript 的 createSourceFile：本仓库的契约测试与提交钩子跑在
// CI 的 backend job（.github/workflows/ci.yml 里该 job 只有 setup-go，没有 node），
// 依赖 npm 安装与否会让同一份生成物在两台机器上不一致。这里用自带扫描器，
// 并在开发期用 node + typescript(6.0.3, web/default/node_modules) 对同一批事实做过
// 全量交叉校验（见 scripts/symbol-map.ts.mjs 与 docs/symbol-map.md 的「生成方式」一节）。
// ---------------------------------------------------------------------------

const (
	tkIdent = iota
	tkNum
	tkStr
	tkTpl
	tkPunct
)

type tsTok struct {
	kind int
	text string
	line int
}

func tokenizeTS(src string) []tsTok {
	var out []tsTok
	i, line := 0, 1
	isWS := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	isIdentStart := func(c byte) bool {
		return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
	}
	isIdentPart := func(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }
	prevSignificant := tsTok{kind: tkPunct, text: ";"}
	last := func() tsTok { return prevSignificant }
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case isWS(c):
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i += 2
		case c == '\'' || c == '"':
			q := c
			start := i
			i++
			for i < len(src) && src[i] != q {
				if src[i] == '\\' {
					i++
				} else if src[i] == '\n' {
					break
				}
				i++
			}
			text := src[start+1 : min(i, len(src))]
			out = append(out, tsTok{tkStr, text, line})
			prevSignificant = out[len(out)-1]
			if i < len(src) {
				i++
			}
		case c == '`':
			// 模板字符串：整体吞掉（含 ${...}），内部内容不参与符号提取
			i++
			for i < len(src) {
				if src[i] == '\n' {
					line++
					i++
					continue
				}
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == '`' {
					i++
					break
				}
				if src[i] == '$' && i+1 < len(src) && src[i+1] == '{' {
					depth := 1
					i += 2
					for i < len(src) && depth > 0 {
						switch src[i] {
						case '{':
							depth++
						case '}':
							depth--
						case '\n':
							line++
						}
						i++
					}
					continue
				}
				i++
			}
			out = append(out, tsTok{tkTpl, "", line})
			prevSignificant = out[len(out)-1]
		case isIdentStart(c):
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			text := src[start:i]
			out = append(out, tsTok{tkIdent, text, line})
			prevSignificant = out[len(out)-1]
		case c >= '0' && c <= '9':
			start := i
			for i < len(src) && (isIdentPart(src[i]) || src[i] == '.' || src[i] == '-' || src[i] == '+') {
				i++
			}
			out = append(out, tsTok{tkNum, src[start:i], line})
			prevSignificant = out[len(out)-1]
		case c == '/' && regexAllowed(last()):
			j := i + 1
			inClass := false
			ok := false
			for j < len(src) {
				if src[j] == '\\' {
					j += 2
					continue
				}
				if src[j] == '\n' {
					break
				}
				if src[j] == '[' {
					inClass = true
				} else if src[j] == ']' {
					inClass = false
				} else if src[j] == '/' && !inClass {
					ok = true
					j++
					break
				}
				j++
			}
			if ok {
				for j < len(src) && isIdentPart(src[j]) {
					j++
				}
				i = j
				continue // 正则字面量不产出 token
			}
			out = append(out, tsTok{tkPunct, string(c), line})
			prevSignificant = out[len(out)-1]
			i++
		default:
			out = append(out, tsTok{tkPunct, string(c), line})
			prevSignificant = out[len(out)-1]
			i++
		}
	}
	return out
}

// looksLikeTypeMember 保留给未来使用：连字符标识符不做合并，`a-b` 视为减号。

func regexAllowed(t tsTok) bool {
	if t.kind != tkPunct && t.kind != tkIdent {
		return false
	}
	switch t.text {
	case "(", ",", "=", ":", "[", "{", "}", ";", "&&", "||", "!", "&", "|", "?", "+", "-", "<", ">", "=>":
		return true
	case "return", "typeof", "instanceof", "in", "of", "new", "delete", "case", "do", "else", "void", "throw":
		return true
	}
	return false
}

// tsModuleResolver 把 import 说明符解析为仓库相对路径。
type tsModuleResolver struct {
	known map[string]bool // 所有已知 ts/tsx/json 文件（rel）
}

func (r *tsModuleResolver) resolve(spec, fromRel string) (string, bool) {
	var base string
	switch {
	case strings.HasPrefix(spec, "@/"):
		base = "web/default/src/" + strings.TrimPrefix(spec, "@/")
	case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
		base = path.Join(path.Dir(fromRel), spec)
	case strings.HasPrefix(spec, "i18next"), strings.HasPrefix(spec, "react"):
		return "", false
	default:
		return "", false
	}
	if base == "." || base == "" {
		return "", false
	}
	for _, cand := range []string{base, base + ".ts", base + ".tsx", base + ".d.ts",
		path.Join(base, "index.ts"), path.Join(base, "index.tsx")} {
		if r.known[cand] {
			return cand, true
		}
	}
	return "", false
}

func (ix *Index) indexTSFile(root, rel string, res *tsModuleResolver) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	src, err := os.ReadFile(abs)
	if err != nil {
		return
	}
	toks := tokenizeTS(string(src))
	tf := tsFile{rel: rel, abs: abs, test: strings.Contains(rel, "__tests__/") ||
		strings.HasSuffix(rel, ".test.ts") || strings.HasSuffix(rel, ".test.tsx") ||
		strings.HasSuffix(rel, ".spec.ts") || strings.HasSuffix(rel, ".spec.tsx")}
	ix.tsFiles = append(ix.tsFiles, tf)

	depth := 0
	i := 0
	bindingLocals := map[string]string{} // local name -> "targetRel#orig"
	for i < len(toks) {
		t := toks[i]
		switch t.text {
		case "{":
			depth++
			i++
			continue
		case "}":
			depth--
			i++
			continue
		}
		if depth == 0 && t.kind == tkIdent {
			switch t.text {
			case "import":
				used, imp := parseTSImport(toks, i, res, rel)
				if imp != nil && imp.target != "" {
					for _, n := range imp.names {
						bindingLocals[n.local] = imp.target + "#" + n.orig
					}
					tf.imports = append(tf.imports, *imp)
				}
				if used > i {
					i = used
					continue
				}
			case "export":
				used, names, kind, imp := parseTSExport(toks, i, res, rel)
				for _, n := range names {
					if n == "" {
						continue
					}
					key := rel + "#" + n
					line := toks[i].line
					for j := i; j < len(toks) && j <= i+8; j++ {
						if toks[j].kind == tkIdent && toks[j].text == n {
							line = toks[j].line
							break
						}
					}
					ix.addDecl(&Decl{Key: key, Name: n, Kind: kind, File: rel,
						Line: line, End: line, Lang: langTS})
				}
				if imp != nil && imp.target != "" {
					for _, n := range imp.names {
						bindingLocals[n.local] = imp.target + "#" + n.orig
					}
					tf.imports = append(tf.imports, *imp)
				}
				if used > i {
					i = used
					continue
				}
			}
		}
		i++
	}
	// 引用点：绑定名在 import 语句之外出现即算引用
	lineOfBinding := map[string]int{}
	for _, imp := range tf.imports {
		for _, n := range imp.names {
			if _, ok := lineOfBinding[n.local]; !ok {
				lineOfBinding[n.local] = imp.line
			}
		}
	}
	enclosing := "(模块)"
	type encFrame struct {
		depth int
		name  string
	}
	var encStack []encFrame
	seenInEnclosing := map[string]bool{}
	depth = 0 // 重新从文件头开始扫描，声明遍历可能残留非零深度
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tkIdent && (t.text == "function" || t.text == "const" || t.text == "let" || t.text == "class") &&
			i+1 < len(toks) && toks[i+1].kind == tkIdent && !isTSKernelWord(toks[i+1].text) {
			encStack = append(encStack, encFrame{depth, toks[i+1].text})
		}
		switch t.text {
		case "{":
			depth++
		case "}":
			depth--
			for len(encStack) > 0 && encStack[len(encStack)-1].depth >= depth {
				encStack = encStack[:len(encStack)-1]
			}
		}
		if len(encStack) > 0 {
			enclosing = encStack[len(encStack)-1].name
		} else {
			enclosing = "(模块)"
		}
		if t.kind != tkIdent {
			continue
		}
		key, ok := bindingLocals[t.text]
		if !ok {
			continue
		}
		if i > 0 && toks[i-1].text == "." {
			continue // obj.member 的成员名不是引用
		}
		if i+1 < len(toks) && toks[i+1].text == ":" {
			continue // 对象字面量的键位
		}
		if t.line == lineOfBinding[t.text] {
			continue // import 语句自身
		}
		sig := key + "|" + enclosing
		if seenInEnclosing[sig] {
			continue
		}
		seenInEnclosing[sig] = true
		ix.addRef(key, Ref{File: rel, Line: t.line, Enclosing: enclosing, Test: tf.test})
	}
}

// parseTSImport 解析 `import ... from 'spec'`，返回下一个 token 下标与解析结果。
func parseTSImport(toks []tsTok, start int, res *tsModuleResolver, fromRel string) (int, *tsImport) {
	i := start + 1
	if i < len(toks) && toks[i].text == "." {
		return start + 1, nil // import.meta
	}
	if i < len(toks) && toks[i].text == "(" {
		return start + 1, nil // 动态 import
	}
	if i < len(toks) && toks[i].text == "type" {
		i++ // import type { ... }
	}
	imp := &tsImport{}
	braceDepth := 0
	for ; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t.text == "{":
			braceDepth++
			// 收集 { A, B as C }
			i++
			for ; i < len(toks); i++ {
				if toks[i].text == "}" {
					braceDepth--
					break
				}
				if toks[i].kind != tkIdent {
					continue
				}
				orig := toks[i].text
				local := orig
				if i+1 < len(toks) && toks[i+1].text == "as" && i+2 < len(toks) {
					local = toks[i+2].text
					i += 2
				}
				imp.names = append(imp.names, tsImportName{local: local, orig: orig})
			}
		case t.text == "*":
			if i+2 < len(toks) && toks[i+1].text == "as" {
				imp.names = append(imp.names, tsImportName{local: toks[i+2].text, orig: "*"})
				i += 2
			}
		case t.kind == tkIdent:
			imp.names = append(imp.names, tsImportName{local: t.text, orig: "default"})
		case t.text == "from":
			if i+1 < len(toks) && toks[i+1].kind == tkStr {
				imp.line = toks[start].line
				imp.target, _ = res.resolve(toks[i+1].text, fromRel)
				return i + 2, imp
			}
			return start + 1, nil
		case t.text == ";", t.kind == tkStr:
			// 副作用导入 import './x.css'
			if t.kind == tkStr {
				imp.line = toks[start].line
				imp.target, _ = res.resolve(t.text, fromRel)
				return i + 1, imp
			}
			return start + 1, nil
		}
	}
	return start + 1, nil
}

// parseTSExport 解析顶层 export 声明，返回下一个下标、导出名列表、种类、以及 re-export 来源。
func parseTSExport(toks []tsTok, start int, res *tsModuleResolver, fromRel string) (int, []string, string, *tsImport) {
	i := start + 1
	if i >= len(toks) {
		return start + 1, nil, "", nil
	}
	t := toks[i]
	if t.kind == tkIdent {
		switch t.text {
		case "const", "let", "var", "function", "class", "type", "interface", "enum", "abstract", "async", "default", "namespace", "declare":
			names := collectExportedNames(toks, i)
			return i, names, exportKindOf(t.text), nil
		}
	}
	if t.text == "{" {
		var names []string
		i++
		for ; i < len(toks); i++ {
			if toks[i].text == "}" {
				i++
				break
			}
			if toks[i].kind != tkIdent {
				continue
			}
			orig := toks[i].text
			local := orig
			if i+1 < len(toks) && toks[i+1].text == "as" && i+2 < len(toks) {
				local = toks[i+2].text
				i += 2
			}
			names = append(names, local)
			_ = orig
		}
		// export { A } from './b'
		if i+1 < len(toks) && toks[i].text == "from" && toks[i+1].kind == tkStr {
			target, _ := res.resolve(toks[i+1].text, fromRel)
			imp := &tsImport{target: target, line: toks[start].line}
			for _, n := range names {
				imp.names = append(imp.names, tsImportName{local: n, orig: n})
			}
			return i + 2, nil, "", imp
		}
		return i, names, "reexport", nil
	}
	return start + 1, nil, "", nil
}

func exportKindOf(kw string) string {
	switch kw {
	case "function":
		return "function"
	case "class":
		return "class"
	case "type", "interface", "enum":
		return kw
	default:
		return "const"
	}
}

// collectExportedNames 从关键字位置往后收集被导出的标识符名。
func collectExportedNames(toks []tsTok, kwIdx int) []string {
	var names []string
	i := kwIdx
	for i < len(toks) && toks[i].kind == tkIdent {
		switch toks[i].text {
		case "const", "let", "var", "function", "class", "type", "interface", "enum", "abstract", "async", "default", "namespace", "declare":
			i++
			continue
		}
		break
	}
	if i >= len(toks) {
		return names
	}
	if toks[i].text == "*" {
		// export * from './x'：不逐一登记，交由 re-export 解析
		return names
	}
	// 逐个名字（支持 const A = 1, B = 2 形式，只在顶层逗号处继续）
	depth := 0
	for i < len(toks) {
		t := toks[i]
		switch t.text {
		case "{", "[", "(":
			if depth == 0 && t.text == "{" && len(names) > 0 {
				return names // 已进入对象字面量
			}
			depth++
		case "}", "]", ")":
			depth--
			if depth <= 0 {
				return names
			}
		}
		if depth == 0 {
			if t.kind == tkIdent && !isTSKernelWord(t.text) {
				names = append(names, t.text)
			}
			if t.text == ";" || (t.text == "=" && len(names) > 0 && depth == 0) {
				if t.text == ";" {
					return names
				}
			}
			if t.text == "," && len(names) > 0 {
				// 只有紧邻下一个 ident 是名字时才继续
				if i+1 < len(toks) && toks[i+1].kind == tkIdent && !isTSKernelWord(toks[i+1].text) {
					i++
					names = append(names, toks[i].text)
					i++
					continue
				}
				return names
			}
		}
		i++
		if len(names) > 0 && t.text == "=" {
			return names
		}
	}
	return names
}

func isTSModifier(s string) bool {
	switch s {
	case "readonly", "public", "private", "protected", "static", "abstract", "declare", "new", "get", "set", "async":
		return true
	}
	return false
}

func isTSKernelWord(s string) bool {
	switch s {
	case "as", "from", "of", "in", "new", "typeof", "extends", "implements", "readonly", "public",
		"private", "protected", "static", "export", "import", "return", "await", "yield":
		return true
	}
	return false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// tsLiteralRegion 返回 `const/let/var NAME = {…}` 的字面量 token 区间。
// 只接受紧跟声明关键字的名字，避免把同名引用处当成定义。
func tsLiteralRegion(toks []tsTok, name string) (int, int, bool) {
	for i := 1; i+1 < len(toks); i++ {
		if toks[i].kind != tkIdent || toks[i].text != name {
			continue
		}
		switch toks[i-1].text {
		case "const", "let", "var":
		default:
			continue
		}
		for j := i + 1; j < len(toks) && j-i < 24; j++ {
			if toks[j].text == "{" || toks[j].text == "[" {
				if close, ok := matchBracket(toks, j); ok {
					return j, close, true
				}
				break
			}
			if toks[j].text == ";" {
				break
			}
		}
	}
	return 0, 0, false
}

func matchBracket(toks []tsTok, open int) (int, bool) {
	pair := map[string]string{"{": "}", "[": "]", "(": ")"}
	want, ok := pair[toks[open].text]
	if !ok {
		return 0, false
	}
	depth := 0
	for i := open; i < len(toks); i++ {
		if toks[i].text == toks[open].text {
			depth++
		} else if toks[i].text == want {
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// tsObjectKeys 取出对象字面量顶层键（跳过注释掉的键，因为注释已被词法层丢弃）。
func tsObjectKeys(toks []tsTok, open, close int) []string {
	var out []string
	depth := 0
	for i := open; i <= close && i < len(toks); i++ {
		switch toks[i].text {
		case "{", "[", "(":
			depth++
			continue
		case "}", "]", ")":
			depth--
			continue
		}
		if depth != 1 {
			continue
		}
		// 键出现在 : 之前，或是简写属性
		if toks[i].kind == tkIdent || toks[i].kind == tkStr || toks[i].kind == tkNum {
			if i+1 < len(toks) && toks[i+1].text == ":" {
				out = append(out, strings.Trim(toks[i].text, "\"'"))
				continue
			}
			if toks[i].kind == tkIdent && (i+1 < len(toks) && (toks[i+1].text == "," || toks[i+1].text == "}")) {
				out = append(out, toks[i].text)
			}
		}
	}
	return out
}

// tsObjectValues 取出对象字面量顶层值中的字面量（字符串/数字）。
func tsObjectValues(toks []tsTok, open, close int) []string {
	var out []string
	depth := 0
	for i := open; i <= close && i < len(toks); i++ {
		switch toks[i].text {
		case "{", "[", "(":
			depth++
			continue
		case "}", "]", ")":
			depth--
			continue
		}
		if depth != 1 || toks[i].text != ":" {
			continue
		}
		if i+1 < len(toks) && (toks[i+1].kind == tkStr || toks[i+1].kind == tkNum) {
			out = append(out, toks[i+1].text)
		}
	}
	return out
}

// tsComputedKeys 取出 `[A.B]:` 形式计算键里引用的成员名，用于跨语言标签比对。
func tsComputedKeys(toks []tsTok, open, close int) []string {
	var out []string
	depth := 0
	for i := open; i <= close && i < len(toks); i++ {
		switch toks[i].text {
		case "{", "[", "(":
			depth++
			if depth == 2 && toks[i].text == "[" {
				// 记录 [ 后面的 ident/ident 链
				name := ""
				for j := i + 1; j < len(toks) && toks[j].text != "]"; j++ {
					if toks[j].kind == tkIdent && !isTSKernelWord(toks[j].text) {
						if name == "" {
							name = toks[j].text
						} else {
							name += "." + toks[j].text
						}
					}
				}
				if name != "" {
					out = append(out, name)
				}
			}
			continue
		case "}", "]", ")":
			depth--
			continue
		}
	}
	return out
}

// tsArrayLiterals 取出数组字面量中的字符串/数字元素。
func tsArrayLiterals(toks []tsTok, open, close int) []string {
	var out []string
	depth := 0
	for i := open; i <= close && i < len(toks); i++ {
		switch toks[i].text {
		case "{", "[", "(":
			depth++
			continue
		case "}", "]", ")":
			depth--
			continue
		}
		if depth == 1 && (toks[i].kind == tkStr || toks[i].kind == tkNum) {
			out = append(out, toks[i].text)
		}
	}
	return out
}

// tsArrayOfField 取出 [{ field: v }] 中每个元素的 field 值。
func tsArrayOfField(toks []tsTok, open, close int, field string) []string {
	var out []string
	depth := 0
	for i := open; i <= close && i < len(toks); i++ {
		switch toks[i].text {
		case "{", "[", "(":
			depth++
			continue
		case "}", "]", ")":
			depth--
			continue
		}
		if depth == 2 && toks[i].kind == tkIdent && toks[i].text == field &&
			i+1 < len(toks) && toks[i+1].text == ":" {
			if v := tsValueAfter(toks, i+1); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func tsValueAfter(toks []tsTok, idx int) string {
	if idx >= len(toks) {
		return ""
	}
	t := toks[idx]
	if t.kind == tkStr || t.kind == tkNum {
		return t.text
	}
	if t.kind == tkIdent {
		return t.text
	}
	return ""
}

func (ix *Index) tsTokens(rel string) ([]tsTok, error) {
	return readToks(ix.root, rel)
}

// ---------------------------------------------------------------------------
// JSON：键路径与顶层键
// ---------------------------------------------------------------------------

// jsonLeafPaths 递归收集对象叶子键路径（用 \x00 连接）。数组值整体算一个叶子。
func jsonLeafPaths(toks []tsTok, open, close int) []string {
	var out []string
	var stack []string // 每个通过键进入的容器对应的键名
	depth := 1         // open 即根容器
	pending := ""
	for i := open + 1; i <= close && i < len(toks); i++ {
		t := toks[i]
		switch t.text {
		case "{":
			if pending != "" {
				stack = append(stack[:depth-1], pending)
				pending = ""
			}
			depth++
			continue
		case "[":
			if pending != "" {
				out = append(out, joinPath(stack[:min(depth-1, len(stack))], pending))
				pending = ""
			}
			// 数组作为叶子值：整体跳过内部，depth 不变（数组不是键路径的一层）
			if c, ok := matchBracket(toks, i); ok {
				i = c
			}
			continue
		case "}", "]":
			depth--
			if keep := depth - 1; keep < 0 {
				keep = 0
			} else if len(stack) > keep {
				stack = stack[:keep]
			}
			continue
		case ",", ":":
			continue
		}
		if t.kind == tkStr || t.kind == tkNum {
			if pending == "" {
				pending = t.text
				continue
			}
			// 这是值：若值不是容器（已在上面处理），登记为叶子
			out = append(out, joinPath(stack[:min(depth-1, len(stack))], pending))
			pending = ""
		}
	}
	return dedupeSorted(out)
}

func joinPath(stack []string, key string) string {
	if len(stack) == 0 {
		return key
	}
	return strings.Join(stack, "\x00") + "\x00" + key
}

func dedupeSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// goAutoMigrateTypes 收集 `DB.AutoMigrate(&User{}, &Channel{}, ...)` 里的模型类型名。
func goAutoMigrateTypes(root, rel string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := ce.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "AutoMigrate" {
			return true
		}
		for _, a := range ce.Args {
			for _, t := range typeNamesIn(a) {
				out = append(out, t)
			}
		}
		return true
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 未找到 AutoMigrate 模型列表", rel)
	}
	return dedupeSorted(out), nil
}

func typeNamesIn(e ast.Expr) []string {
	var out []string
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.UnaryExpr: // &Type{}
			if cl, ok := x.X.(*ast.CompositeLit); ok {
				if id, ok := cl.Type.(*ast.Ident); ok {
					out = append(out, id.Name)
				}
			}
		case *ast.CompositeLit:
			if id, ok := x.Type.(*ast.Ident); ok {
				out = append(out, id.Name)
			}
		}
		return true
	})
	return out
}

// goOptionMapKeys 收集 `OptionMap["k"] = ...` 形式的字符串键。
func goOptionMapKeys(root, rel string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok || len(ce.Args) == 0 {
			return true
		}
		// common.SetOptionMap("k", v) 与 OptionMap["k"] = v 两种写法
		if sel, ok := ce.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetOptionMap" {
			if bl, ok := ce.Args[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if s, err := strconv.Unquote(bl.Value); err == nil {
					out = append(out, s)
				}
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != 1 {
			return true
		}
		ie, ok := as.Lhs[0].(*ast.IndexExpr)
		if !ok {
			return true
		}
		name := ""
		switch x := ie.X.(type) {
		case *ast.Ident:
			name = x.Name
		case *ast.SelectorExpr:
			name = x.Sel.Name
		}
		if name != "OptionMap" {
			return true
		}
		if bl, ok := ie.Index.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			if s, err := strconv.Unquote(bl.Value); err == nil {
				out = append(out, s)
			}
		}
		return true
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 未找到 option 键写入", rel)
	}
	return dedupeSorted(out), nil
}

// goConfigSections 收集 GlobalConfig.Register("段名", ...) 的段名。
func goConfigSections(root string, rels []string) ([]string, error) {
	set := map[string]bool{}
	for _, rel := range rels {
		calls, err := goCallStringArgs(root, rel, "Register")
		if err != nil {
			continue
		}
		for _, args := range calls {
			if len(args) >= 1 && args[0] != "?" && !strings.Contains(args[0], "/") {
				set[args[0]] = true
			}
		}
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未找到配置段注册")
	}
	return dedupeSorted(out), nil
}

// irregularPlurals 与 gorm.io/inflection 对本仓库实际模型名对齐的例外表。
var irregularPlurals = map[string]string{
	"Person": "people",
	"Code":   "codes",
}

// gormTableName 复刻 GORM NamingStrategy 对仓库内模型名的推导结果（仅用于表名比对）。
func gormTypeName(typeName string) string {
	var b strings.Builder
	runes := []rune(typeName)
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			if !unicode.IsUpper(prev) || (i+1 < len(runes) && unicode.IsLower(runes[i+1])) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	s := b.String()
	if p, ok := irregularPlurals[typeName]; ok {
		return p
	}
	// inflection 把以 data 结尾的词当不可数，表名保持原样（quota_data）
	if strings.HasSuffix(s, "data") {
		return s
	}
	switch {
	case strings.HasSuffix(s, "y") && len(s) > 1 && !isVowel(rune(s[len(s)-2])):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(s, "s"), strings.HasSuffix(s, "x"), strings.HasSuffix(s, "z"),
		strings.HasSuffix(s, "ch"), strings.HasSuffix(s, "sh"):
		return s + "es"
	default:
		return s + "s"
	}
}

func isVowel(r rune) bool {
	switch r {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	}
	return false
}

// knownTables = AutoMigrate 推导名 ∪ 显式 TableName() 字面量 ∪ 已核准的系统/第三方表。
func knownTables(c *runCtx) ([]string, error) {
	var models []string
	for _, rel := range c.modelFiles {
		got, err := goAutoMigrateTypes(c.root, rel)
		if err != nil {
			continue
		}
		models = append(models, got...)
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("model/ 未找到 AutoMigrate 模型列表")
	}
	set := map[string]bool{}
	for _, m := range models {
		set[gormTypeName(m)] = true
	}
	explicit, err := goTableNameLiterals(c.root, c.modelFiles)
	if err != nil {
		return nil, err
	}
	for _, t := range explicit {
		set[t] = true
	}
	// 已核准的非模型表：数据库系统视图与第三方库自建表（casbin_rule 由 casbin 建）
	for _, t := range []string{"information_schema", "pg_catalog", "casbin_rule", "dual"} {
		set[t] = true
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	return dedupeSorted(out), nil
}

// ---------------------------------------------------------------------------
// 镜像清单
// ---------------------------------------------------------------------------

const (
	goModule   = "github.com/QuantumNous/new-api"
	featLogs   = "web/default/src/features/usage-logs/constants.ts"
	featChans  = "web/default/src/features/channels/constants.ts"
	classicLog = "web/src/features/usage-logs/constants.ts"
)

func mirrorSpecs() []mirror {
	return []mirror{
		{
			id: "M1", title: "Midjourney 动作：前端 MJ_TASK_TYPES ↔ 后端 constant/midjourney.go",
			note: "前端下拉与状态映射直接取这里的动作串；后端新增动作而前端未补，绘图日志页会漏一类任务。",
			basis: side{label: "后端 constant.MjAction* 值", get: func(c *runCtx) ([]string, error) {
				return collectGoConsts(c.root, "constant/midjourney.go", "MjAction")
			}},
			targets: []side{{label: featLogs + "#MJ_TASK_TYPES 值", get: func(c *runCtx) ([]string, error) {
				return c.ix.tsSetOf(featLogs, "MJ_TASK_TYPES", "values")
			}}},
		},
		{
			id: "M2", title: "任务动作别名：前端 TASK_ACTIONS ↔ 后端 legacyTaskActionAliases",
			note: "前端镜像的是后端已标注 legacy 的驼峰别名；后端一旦删除别名而前端未同步，历史任务筛选会静默失配。",
			basis: side{label: "后端 legacyTaskActionAliases 键", get: func(c *runCtx) ([]string, error) {
				return collectGoSet(c.root, "constant/task.go", "legacyTaskActionAliases", "keys")
			}},
			targets: []side{{label: featLogs + "#TASK_ACTIONS 值", get: func(c *runCtx) ([]string, error) {
				got, err := c.ix.tsSetOf(featLogs, "TASK_ACTIONS", "values")
				if err != nil {
					return nil, err
				}
				// 只比对别名层（驼峰），MUSIC/LYRICS 属于 Suno 平台自有动作
				var out []string
				for _, v := range got {
					if v == strings.ToLower(v[:1])+v[1:] {
						out = append(out, v)
					}
				}
				return dedupeSorted(out), nil
			}}},
		},
		{
			id: "M3", title: "渠道类型：前端 CHANNEL_TYPES ↔ 后端 ChannelTypeNames",
			note:   "前端漏收新渠道号 → 渠道表单里选不到；前端出现后端没有的号 → 存了也用不了。基准取后端，前端必须是其子集。",
			subset: true,
			basis: side{label: "后端 constant/channel.go 渠道号", get: func(c *runCtx) ([]string, error) {
				vals, err := collectGoConsts(c.root, "constant/channel.go", "Channel")
				if err != nil {
					return nil, err
				}
				var out []string
				for _, v := range vals {
					if _, err := strconv.Atoi(v); err == nil {
						out = append(out, v)
					}
				}
				return dedupeSorted(out), nil
			}},
			targets: []side{{label: featChans + "#CHANNEL_TYPES 键", get: func(c *runCtx) ([]string, error) {
				return c.ix.tsSetOf(featChans, "CHANNEL_TYPES", "keys")
			}}},
		},
		{
			id: "M4", title: "后端消息 ID：i18n/keys.go ↔ i18n/locales/*.yaml",
			note: "yaml 缺键时 T() 回落成消息 ID 原文，用户会看到 common.invalid_params 这类裸键。",
			basis: side{label: "i18n/keys.go 常量值", get: func(c *runCtx) ([]string, error) {
				return collectGoConsts(c.root, "i18n/keys.go", "Msg")
			}},
			targets: []side{
				{label: "i18n/locales/en.yaml", get: func(c *runCtx) ([]string, error) {
					return yamlTopKeys(c.root, "i18n/locales/en.yaml")
				}},
				{label: "i18n/locales/zh-CN.yaml", get: func(c *runCtx) ([]string, error) {
					return yamlTopKeys(c.root, "i18n/locales/zh-CN.yaml")
				}},
				{label: "i18n/locales/zh-TW.yaml", get: func(c *runCtx) ([]string, error) {
					return yamlTopKeys(c.root, "i18n/locales/zh-TW.yaml")
				}},
			},
		},
		{
			id: "M5", title: "前端语言包：en.json ↔ zh/fr/ja/ru/vi.json",
			note: "缺键的语言直接回落中文或裸英文键名；新增文案必须六语同补，脚本会列出具体缺键。",
			basis: side{label: "en.json 叶子键", get: func(c *runCtx) ([]string, error) {
				return jsonLeafPathsOf(c.root, "web/default/src/i18n/locales/en.json")
			}},
			targets: mkLocaleSides("web/default/src/i18n/locales/", []string{"zh", "fr", "ja", "ru", "vi"}),
		},
		{
			id: "M6", title: "任务插件 manifest 字段：registry.go 白名单 ↔ v1.schema.json ↔ v1.d.ts",
			note: "白名单漏字段 → 上传插件直接报 unknown field；schema/d.ts 漏字段 → 插件作者按文档写却被拒。",
			basis: side{label: "pkg/jsplugin/registry.go decodeMeta 白名单", get: func(c *runCtx) ([]string, error) {
				return goSwitchCaseStrings(c.root, "pkg/jsplugin/registry.go", "decodeMeta")
			}},
			targets: []side{
				{label: "docs/plugin-api/v1.schema.json properties", get: func(c *runCtx) ([]string, error) {
					return jsonNestedKeys(c.root, "docs/plugin-api/v1.schema.json", "properties")
				}},
				{label: "docs/plugin-api/v1.d.ts interface Meta 成员", get: func(c *runCtx) ([]string, error) {
					return c.ix.tsInterfaceMembers("docs/plugin-api/v1.d.ts", "Meta")
				}},
			},
		},
		{
			id: "M7", title: "默认前端 ↔ 上游 classic 前端（web/default vs web）",
			note: "本地二开靠人工把 classic 的功能搬到 default；同名常量分叉即两端行为不一致，且不会有报错。",
			basis: side{label: featLogs + "#MJ_TASK_TYPES 键", get: func(c *runCtx) ([]string, error) {
				return c.ix.tsSetOf(featLogs, "MJ_TASK_TYPES", "keys")
			}},
			targets: []side{
				{label: classicLog + "#MJ_TASK_TYPES 键", get: func(c *runCtx) ([]string, error) {
					return c.ix.tsSetOfClassic(c.root, classicLog, "MJ_TASK_TYPES")
				}},
			},
		},
		{
			id: "M8", title: "数据库表名：AutoMigrate 模型 + 显式 TableName() ↔ 裸 SQL 里的表名",
			note:   "改模型名或加显式 TableName 后，裸 SQL 里写死的表名不会报错，只会在运行时找不到表。",
			subset: true,
			basis:  side{label: "已知表集合", get: func(c *runCtx) ([]string, error) { return knownTables(c) }},
			targets: []side{{label: "model/ 裸 SQL 表名", get: func(c *runCtx) ([]string, error) {
				return rawSQLTables(c.root, c.modelFiles)
			}}},
		},
		{
			id: "M9", title: "默认端口 3000：Go 默认值 ↔ Dockerfile ↔ docker-compose ↔ .env.example",
			note: "任一处单独改端口，容器能起但健康检查/回调地址会指向错口。",
			basis: side{label: "common/init.go 默认端口", get: func(c *runCtx) ([]string, error) {
				return fileLiterals(c.root, "common/init.go", regexp.MustCompile(`Int\("port",\s*(\d+)`))
			}},
			targets: []side{
				{label: "Dockerfile EXPOSE", get: func(c *runCtx) ([]string, error) {
					return fileLiterals(c.root, "Dockerfile", regexp.MustCompile(`(?i)(?m)^EXPOSE\s+(\d+)`))
				}},
				{label: "docker-compose.yml 宿主端口", get: func(c *runCtx) ([]string, error) {
					return fileLiterals(c.root, "docker-compose.yml", regexp.MustCompile(`"(\d+):3000"`))
				}},
				{label: ".env.example", get: func(c *runCtx) ([]string, error) {
					return fileLiterals(c.root, ".env.example", regexp.MustCompile(`(?m)^#?\s*PORT=(\d+)`))
				}},
			},
		},
		{
			id: "M10", title: "内置任务插件：taskPluginKeys 的 key ↔ plugins/tasks/ 目录",
			note:   "key 写错或目录改名 → 平台路由解析不到插件，任务直接失败。",
			subset: true,
			basis: side{label: "plugins/tasks 目录", get: func(c *runCtx) ([]string, error) {
				return dirEntries(c.root, "plugins/tasks")
			}},
			targets: []side{{label: "relay/relay_adaptor.go#taskPluginKeys 值", get: func(c *runCtx) ([]string, error) {
				return collectGoSet(c.root, "relay/relay_adaptor.go", "taskPluginKeys", "values")
			}}},
		},
		{
			id: "M11", title: "管理台路由前缀：Go router 分组 ↔ 前端 api.ts 里的 /api 路径",
			note:   "路由前缀改动不会编译报错，前端只会拿到 404。两侧都取 /api 下面第一段（channel、token、authz…）比对：注册式路由（表驱动、跨函数传参）拿不到完整前缀，段级比对仍然成立。",
			subset: true,
			basis: side{label: "router/ 分组与注册段", get: func(c *runCtx) ([]string, error) {
				return goRouteSegments(c.root, c.routerFiles)
			}},
			targets: []side{{label: "web/default/src 各 api.ts 的 /api 首段", get: func(c *runCtx) ([]string, error) {
				return frontendAPISegments(c.ix)
			}}},
		},
		{
			id: "M12", title: "对外接口文档：docs/openapi/api.json 的 paths ↔ router 实际前缀",
			note:   "api.json 是手写文档，与路由之间没有生成关系。文档里出现未注册的前缀，用户照着调用必 404；基准独有的数量就是文档缺口。",
			subset: true,
			basis: side{label: "router/ 分组与注册段", get: func(c *runCtx) ([]string, error) {
				return goRouteSegments(c.root, c.routerFiles)
			}},
			targets: []side{{label: "docs/openapi/api.json paths 首段", get: func(c *runCtx) ([]string, error) {
				paths, err := jsonNestedKeys(c.root, "docs/openapi/api.json", "paths")
				if err != nil {
					return nil, err
				}
				out := make([]string, 0, len(paths))
				for _, p := range paths {
					segs := strings.Split(strings.Trim(routePrefixSegments(p, 2), "/"), "/")
					if (segs[0] == "api" || segs[0] == "v1") && len(segs) > 1 {
						out = append(out, segs[1])
						continue
					}
					out = append(out, segs[0])
				}
				return dedupeSorted(out), nil
			}}},
		},
	}
}

func mkLocaleSides(dir string, langs []string) []side {
	var out []side
	for _, l := range langs {
		lang := l
		out = append(out, side{label: lang + ".json 叶子键", get: func(c *runCtx) ([]string, error) {
			return jsonLeafPathsOf(c.root, dir+lang+".json")
		}})
	}
	return out
}

// goRouteSegments 取 router/ 里所有分组与注册路径在 /api 或 /v1 之后的第一段。
func goRouteSegments(root string, rels []string) ([]string, error) {
	set := map[string]bool{}
	paths, err := goRoutePaths(root, rels)
	if err != nil {
		return nil, err
	}
	add := func(p string) {
		seg := routePrefixSegments(p, 2)
		parts := strings.Split(strings.Trim(seg, "/"), "/")
		if len(parts) == 0 {
			return
		}
		if parts[0] == "api" || parts[0] == "v1" {
			if len(parts) > 1 {
				set[parts[1]] = true
				return
			}
			set["api"] = true
			return
		}
		set[parts[0]] = true
	}
	for _, p := range paths {
		add(p)
	}
	// 表驱动注册（{method: ..., path: "/batch"}）与跨函数传参的分组，直接取 Group/相对路径段
	for _, rel := range rels {
		callArgs, err := goCallStringArgs(root, rel, "Group")
		if err != nil {
			continue
		}
		for _, args := range callArgs {
			if len(args) > 0 && args[0] != "?" {
				add(args[0])
				if segs := strings.Split(strings.Trim(args[0], "/"), "/"); len(segs) > 0 {
					set[segs[0]] = true
				}
			}
		}
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("router/ 未解析出任何路由段")
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	return dedupeSorted(out), nil
}

// frontendAPISegments 取各 feature 的 api.ts 里 /api/<seg> 的第一段。
func frontendAPISegments(ix *Index) ([]string, error) {
	re := regexp.MustCompile(`["'\x60]/api/([a-zA-Z0-9_\-]+)`)
	set := map[string]bool{}
	scanned := 0
	for _, tf := range ix.tsFiles {
		if tf.test || path.Base(tf.rel) != "api.ts" {
			continue
		}
		scanned++
		src, err := os.ReadFile(tf.abs)
		if err != nil {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			set[m[1]] = true
		}
	}
	if scanned == 0 {
		return nil, fmt.Errorf("前端未找到 api.ts 文件")
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	return dedupeSorted(out), nil
}

// tsSetOfClassic 读取未进索引的 classic 前端文件（web/src）。
func (ix *Index) tsSetOfClassic(root, rel, name string) ([]string, error) {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	toks := tokenizeTS(string(src))
	open, cl, ok := tsLiteralRegion(toks, name)
	if !ok {
		return nil, fmt.Errorf("%s 中未找到 %s", rel, name)
	}
	return dedupeSorted(tsObjectKeys(toks, open, cl)), nil
}

// ---------------------------------------------------------------------------
// 集合抽取（供镜像比对使用）
// ---------------------------------------------------------------------------

// runCtx 一次运行的上下文。
type runCtx struct {
	root        string
	ix          *Index
	modelFiles  []string // model/*.go 非测试文件
	routerFiles []string // router/*.go 非测试文件
}

func newRunCtx(root string, ix *Index) *runCtx {
	c := &runCtx{root: root, ix: ix}
	for _, gf := range ix.goFiles {
		if gf.test {
			continue
		}
		switch {
		case strings.HasPrefix(gf.rel, "model/"):
			c.modelFiles = append(c.modelFiles, gf.rel)
		case strings.HasPrefix(gf.rel, "router/"):
			c.routerFiles = append(c.routerFiles, gf.rel)
		}
	}
	return c
}

// goSwitchCaseStrings 抽取指定函数内 `switch x { case "a", "b": }` 的字符串 case 值。
func goSwitchCaseStrings(root, rel, funcName string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Name.Name != funcName {
			return true
		}
		ast.Inspect(fd.Body, func(inner ast.Node) bool {
			sw, ok := inner.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			for _, cc := range sw.Body.List {
				cl, ok := cc.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, e := range cl.List {
					if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil {
							out = append(out, s)
						}
					}
				}
			}
			return true
		})
		return true
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%s#%s 未找到字符串 case 列表", rel, funcName)
	}
	return out, nil
}

// goCallStringArgs 抽取名为 methodName 的调用实参（字符串实参解引号，其余记为 ?）。
func goCallStringArgs(root, rel, methodName string) ([][]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out [][]string
	ast.Inspect(f, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var name string
		switch fn := ce.Fun.(type) {
		case *ast.SelectorExpr:
			name = fn.Sel.Name
		case *ast.Ident:
			name = fn.Name
		}
		if name != methodName {
			return true
		}
		var args []string
		for _, a := range ce.Args {
			if bl, ok := a.(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if s, err := strconv.Unquote(bl.Value); err == nil {
					args = append(args, s)
					continue
				}
			}
			args = append(args, "?")
		}
		out = append(out, args)
		return true
	})
	return out, nil
}

// goRoutePaths 按 router 文件顺序拼接完整路径，支持 `g := e.Group("/api")` 与 Group 链。
// 同时把 Group 前缀本身计入结果（表驱动注册的文件只有前缀可用）。
func goRoutePaths(root string, rels []string) ([]string, error) {
	var paths []string
	for _, rel := range rels {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		prefixOf := map[string]string{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				if x.Tok != token.DEFINE || len(x.Lhs) != 1 || len(x.Rhs) != 1 {
					return true
				}
				id, ok := x.Lhs[0].(*ast.Ident)
				if !ok {
					return true
				}
				if p, ok := routePrefixOf(x.Rhs[0], prefixOf); ok {
					prefixOf[id.Name] = p
					paths = append(paths, p)
				}
			case *ast.DeclStmt:
				if gd, ok := x.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
					for _, s := range gd.Specs {
						vs, ok := s.(*ast.ValueSpec)
						if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
							continue
						}
						if p, ok := routePrefixOf(vs.Values[0], prefixOf); ok {
							prefixOf[vs.Names[0].Name] = p
							paths = append(paths, p)
						}
					}
				}
			case *ast.CallExpr:
				if p, ok := routeLeafOf(x, prefixOf); ok {
					paths = append(paths, p)
				}
			}
			return true
		})
	}
	return dedupeSorted(paths), nil
}

// routePrefixSegments 把路径截断到前 n 段，用于「前缀级」比对。
func routePrefixSegments(p string, n int) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return "/"
	}
	if len(parts) > n {
		parts = parts[:n]
	}
	return "/" + strings.Join(parts, "/")
}

func routePrefixOf(e ast.Expr, known map[string]string) (string, bool) {
	ce, ok := e.(*ast.CallExpr)
	if !ok {
		if id, ok := e.(*ast.Ident); ok {
			p, found := known[id.Name]
			return p, found
		}
		return "", false
	}
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Group" || len(ce.Args) == 0 {
		return "", false
	}
	base, _ := routePrefixOf(sel.X, known)
	lit, ok := ce.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	seg, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return joinRoute(base, seg), true
}

func routeLeafOf(e ast.Expr, known map[string]string) (string, bool) {
	ce, ok := e.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || !isRouteMethod(sel.Sel.Name) {
		return "", false
	}
	base, ok := routePrefixOf(sel.X, known)
	if !ok || len(ce.Args) == 0 {
		return "", false
	}
	lit, ok := ce.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	seg, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return joinRoute(base, seg), true
}

func isRouteMethod(name string) bool {
	switch name {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "Any":
		return true
	}
	return false
}

func joinRoute(base, seg string) string {
	if seg == "" || seg == "/" {
		if base == "" {
			return "/"
		}
		return base
	}
	if !strings.HasPrefix(seg, "/") {
		seg = "/" + seg
	}
	return base + seg
}

// goTableNameLiterals 抽取 `func (x T) TableName() string { return "lit" }` 的字面量。
func goTableNameLiterals(root string, rels []string) ([]string, error) {
	var out []string
	for _, rel := range rels {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "TableName" || fd.Body == nil {
				continue
			}
			for _, st := range fd.Body.List {
				rs, ok := st.(*ast.ReturnStmt)
				if !ok || len(rs.Results) != 1 {
					continue
				}
				if bl, ok := rs.Results[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
					if s, err := strconv.Unquote(bl.Value); err == nil {
						out = append(out, s)
					}
				}
			}
		}
	}
	return dedupeSorted(out), nil
}

var reSQLTable = regexp.MustCompile(`\b(?:FROM|JOIN|INTO|UPDATE|TABLE(?:\s+IF\s+(?:NOT\s+))?EXISTS)\s+([a-zA-Z_][a-zA-Z0-9_]*)`)

var reSQLStatement = regexp.MustCompile(`\b(SELECT|INSERT\s+INTO|UPDATE|DELETE\s+FROM|CREATE\s+TABLE|ALTER\s+TABLE|TRUNCATE)\b`)

// sqlWordStop 是会被 FROM/JOIN/UPDATE 正则误抓的关键字与函数名。
var sqlWordStop = map[string]bool{
	"select": true, "where": true, "set": true, "values": true, "if": true, "the": true,
	"and": true, "not": true, "exists": true, "into": true, "from": true, "join": true,
	"update": true, "insert": true, "delete": true, "count": true, "now": true, "gorm": true,
	"information_schema": true, "pg_catalog": true, "dual": true, "null": true, "case": true,
}

// cleanTableRef 去掉别名后缀并做形态校验（全小写下划线）。
func cleanTableRef(s string) string {
	if i := strings.IndexAny(s, " \t\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.Trim(s, "`\"'`")
	if s == "" || s != strings.ToLower(s) {
		return ""
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9_]{2,}$`).MatchString(s) {
		return ""
	}
	if sqlWordStop[s] {
		return ""
	}
	return s
}

// rawSQLTables 在 model 包的字符串字面量里找表名（Table("x") 与 SQL 片段中的 FROM/JOIN 等）。
// 只在「看起来是 SQL 语句」的字面量里做正则，避免把错误文案里的单词当成表名。
func rawSQLTables(root string, rels []string) ([]string, error) {
	set := map[string]bool{}
	for _, rel := range rels {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Table" && len(x.Args) == 1 {
					if bl, ok := x.Args[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil {
							if t := cleanTableRef(s); t != "" {
								set[t] = true
							}
						}
					}
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(x.Value)
				if err != nil || !reSQLStatement.MatchString(s) {
					return true
				}
				for _, m := range reSQLTable.FindAllStringSubmatch(s, -1) {
					if t := cleanTableRef(m[1]); t != "" {
						set[t] = true
					}
				}
			}
			return true
		})
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	return dedupeSorted(out), nil
}

// tsSetOf 取 TS 文件里某个导出常量的键集合、值集合或数组元素。
func (ix *Index) tsSetOf(rel, name, part string) ([]string, error) {
	toks, err := ix.tsTokens(rel)
	if err != nil {
		return nil, err
	}
	open, cl, ok := tsLiteralRegion(toks, name)
	if !ok {
		return nil, fmt.Errorf("%s 中未找到 %s 的字面量区间", rel, name)
	}
	var out []string
	switch part {
	case "keys":
		out = tsObjectKeys(toks, open, cl)
	case "values":
		out = tsObjectValues(toks, open, cl)
	case "array":
		out = tsArrayLiterals(toks, open, cl)
	default:
		return nil, fmt.Errorf("未知 part %q", part)
	}
	return dedupeSorted(out), nil
}

// tsInterfaceMembers 取 `export interface NAME { ... }` 的成员名。
func (ix *Index) tsInterfaceMembers(rel, name string) ([]string, error) {
	toks, err := ix.tsTokens(rel)
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(toks); i++ {
		if toks[i].kind != tkIdent || toks[i].text != name || toks[i-1].text != "interface" {
			continue
		}
		for j := i + 1; j < len(toks) && j-i < 40; j++ {
			if toks[j].text != "{" {
				continue
			}
			c, ok := matchBracket(toks, j)
			if !ok {
				break
			}
			var out []string
			depth := 0
			for k := j; k <= c; k++ {
				switch toks[k].text {
				case "{", "[", "(":
					depth++
					continue
				case "}", "]", ")":
					depth--
					continue
				}
				if depth == 1 && toks[k].kind == tkIdent && k+1 < len(toks) &&
					(toks[k+1].text == ":" || toks[k+1].text == "(" || toks[k+1].text == "?") &&
					!isTSModifier(toks[k].text) {
					out = append(out, toks[k].text)
				}
			}
			return dedupeSorted(out), nil
		}
	}
	return nil, fmt.Errorf("%s 中未找到 interface %s", rel, name)
}

func firstObjectRegion(toks []tsTok) (int, int, bool) {
	for i, t := range toks {
		if t.text == "{" {
			c, ok := matchBracket(toks, i)
			return i, c, ok
		}
	}
	return 0, 0, false
}

func readToks(root, rel string) ([]tsTok, error) {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	return tokenizeTS(string(src)), nil
}

// jsonTopKeys 取 JSON 顶层键。
func jsonTopKeys(root, rel string) ([]string, error) {
	toks, err := readToks(root, rel)
	if err != nil {
		return nil, err
	}
	open, cl, ok := firstObjectRegion(toks)
	if !ok {
		return nil, fmt.Errorf("%s 不是对象", rel)
	}
	return dedupeSorted(tsObjectKeys(toks, open, cl)), nil
}

// jsonLeafPathsOf 取 JSON 的完整叶子键路径（含命名空间前缀）。
func jsonLeafPathsOf(root, rel string) ([]string, error) {
	toks, err := readToks(root, rel)
	if err != nil {
		return nil, err
	}
	open, cl, ok := firstObjectRegion(toks)
	if !ok {
		return nil, fmt.Errorf("%s 不是对象", rel)
	}
	return jsonLeafPaths(toks, open, cl), nil
}

// jsonNestedKeys 取某个顶层键下面的对象键（openapi 的 paths、schema 的 properties）。
func jsonNestedKeys(root, rel, under string) ([]string, error) {
	toks, err := readToks(root, rel)
	if err != nil {
		return nil, err
	}
	open, cl, ok := firstObjectRegion(toks)
	if !ok {
		return nil, fmt.Errorf("%s 不是对象", rel)
	}
	for i := open; i <= cl && i < len(toks); i++ {
		if toks[i].kind != tkStr || toks[i].text != under {
			continue
		}
		if i+2 < len(toks) && toks[i+1].text == ":" && toks[i+2].text == "{" {
			c, ok := matchBracket(toks, i+2)
			if !ok {
				break
			}
			return dedupeSorted(tsObjectKeys(toks, i+2, c)), nil
		}
	}
	return nil, fmt.Errorf("%s 中未找到键 %s 的对象", rel, under)
}

// yamlTopKeys 取扁平 YAML 的顶层键（形如 `key: 'value'`）。
func yamlTopKeys(root, rel string) ([]string, error) {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		out = append(out, strings.Trim(strings.TrimSpace(key), `"'`))
	}
	return dedupeSorted(out), nil
}

// fileLiterals 用正则从文本文件抓取捕获组 1（端口、环境变量名等）。
func fileLiterals(root, rel string, re *regexp.Regexp) ([]string, error) {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		if len(m) > 1 {
			out = append(out, m[1])
		}
	}
	return dedupeSorted(out), nil
}

// dirEntries 列出目录下的子目录名。
func dirEntries(root, rel string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && !skipDirNames[e.Name()] {
			out = append(out, e.Name())
		}
	}
	return dedupeSorted(out), nil
}

// ---------------------------------------------------------------------------
// 镜像比对
// ---------------------------------------------------------------------------

type side struct {
	label string
	get   func(*runCtx) ([]string, error)
}

type mirror struct {
	id      string
	title   string
	note    string
	basis   side   // 基准集合
	targets []side // 与基准比对的各侧
	subset  bool   // true: 只要求 targets ⊆ basis（基准多出不算漂移）
	// accepted 是人工核准的已知差异登记（值 = 说明为什么要登记为已知）。
	// 新增漂移不在登记内 -> --verify 失败；登记项被修好 -> 文档提示清理登记。
	accepted map[string][]string
}

type sideResult struct {
	label      string
	err        string
	missing    []string
	extra      []string
	stale      []string // 已登记但本次不再缺失的项（说明差异被修掉了）
	same       bool
	registered int
	count      int
}

func (r sideResult) status() string {
	switch {
	case r.err != "":
		return "⚠ 无法比对"
	case r.same && r.registered == 0:
		return "✓ 一致"
	case r.same:
		return fmt.Sprintf("✓ 已登记差异 %d 项（见说明）", r.registered)
	default:
		return "⚠ 漂移"
	}
}

type verdict struct {
	mirror  mirror
	base    []string
	results []sideResult
}

func runMirror(c *runCtx, m mirror) verdict {
	v := verdict{mirror: m}
	base, err := m.basis.get(c)
	if err != nil {
		v.results = append(v.results, sideResult{label: m.basis.label, err: "基准侧取数失败: " + err.Error()})
		return v
	}
	v.base = base
	inBase := map[string]bool{}
	for _, x := range base {
		inBase[x] = true
	}
	for _, t := range m.targets {
		got, err := t.get(c)
		if err != nil {
			v.results = append(v.results, sideResult{label: t.label, err: err.Error()})
			continue
		}
		var extra, missing []string
		for _, x := range got {
			if !inBase[x] {
				extra = append(extra, x)
			}
		}
		if !m.subset {
			inGot := map[string]bool{}
			for _, x := range got {
				inGot[x] = true
			}
			for _, x := range base {
				if !inGot[x] {
					missing = append(missing, x)
				}
			}
		}
		// 登记台账按展示形式（ns/key）书写，比对时两侧都归一到展示形式
		accMissing := map[string]bool{}
		accExtra := map[string]bool{}
		for _, a := range m.accepted[t.label] {
			accMissing[displayKey(a)] = true
		}
		for _, a := range m.accepted[t.label+"/extra"] {
			accExtra[displayKey(a)] = true
		}
		var newMissing, newExtra, stale []string
		for _, x := range missing {
			if accMissing[displayKey(x)] {
				continue
			}
			newMissing = append(newMissing, x)
		}
		for _, x := range extra {
			if accExtra[displayKey(x)] {
				continue
			}
			newExtra = append(newExtra, x)
		}
		for _, a := range m.accepted[t.label] {
			found := false
			for _, x := range missing {
				if displayKey(x) == displayKey(a) {
					found = true
					break
				}
			}
			if !found {
				stale = append(stale, a)
			}
		}
		registered := len(missing) - len(newMissing) + len(extra) - len(newExtra)
		v.results = append(v.results, sideResult{label: t.label, missing: newMissing, extra: newExtra,
			stale: stale, same: len(newExtra) == 0 && len(newMissing) == 0,
			registered: registered, count: len(got)})
	}
	return v
}

// ---------------------------------------------------------------------------
// 人工判据：哪些条目进表、改了牵动谁
// ---------------------------------------------------------------------------

type row struct {
	name       string // 变量名（展示）
	key        string // 索引键：import/path#Name 或 rel/path#Name；空表示用 anchor
	anchor     string // 无符号键时，在 anchorFile 里定位首个命中行
	anchorFile string
	see        string // 仅用于「关联文件」列的键（锚点是未导出符号时，指向消费它的导出函数）
	purpose    string // 中文用途说明：改了它会牵动谁
}

// rowsForSection 前五~七节为人工判据条目；第八节由 --audit 同口径自动生成。
func curatedRows() map[string][]row {
	return map[string][]row{
		"1": {
			{
				name: "constant.ChannelType*", key: goModule + "/constant#ChannelTypeDummy",
				purpose: "渠道类型号的唯一枚举（0~64，Dummy 只做计数上界，其后禁止再加）。新增渠道若没同步 common.ChannelType2APIType、relay.GetAdaptor 和前端 CHANNEL_TYPES，渠道建得出来但请求走错协议或直接无适配器。",
			},
			{
				name: "constant.ChannelTypeNames", key: goModule + "/constant#ChannelTypeNames",
				see:     goModule + "/constant#GetChannelTypeName",
				purpose: "渠道类型号到展示名的单源，消费方一律走 GetChannelTypeName 读取；改某个名字会同时改变管理台文案、渠道亲和记录与任务日志里的展示。",
			},
			{
				name: "constant.ChannelBaseURLs", key: goModule + "/constant#ChannelBaseURLs",
				purpose: "按下标存放各渠道默认 Base URL，下标即渠道类型号。插入或重排元素会让整排渠道拿到别人的地址，且数组必须覆盖到 ChannelTypeDummy。",
			},
			{
				name: "common.ChannelType2APIType", key: goModule + "/common#ChannelType2APIType",
				purpose: "渠道类型号 -> APIType 的唯一映射。新渠道漏配会静默落到 OpenAI 兼容分支，表现为“能建渠道但协议不对”，不会报错。",
			},
			{
				name: "relay.GetAdaptor", key: goModule + "/relay#GetAdaptor",
				purpose: "APIType -> adaptor 实现的注册表，relay 各协议 handler 与 controller/model.go 都从这里取实现。漏一个 APIType 就等于该协议全线不可用。",
			},
			{
				name: "relay.taskPluginKeys", anchor: "var taskPluginKeys = map[constant.TaskPlatform]string{", anchorFile: "relay/relay_adaptor.go",
				see:     goModule + "/relay#ResolveTaskPluginForPlatform",
				purpose: "平台标识 -> 内置任务插件目录名。值必须能在 plugins/tasks/ 下找到同名目录（镜像组 M10），否则任务提交后解析不到插件。",
			},
			{
				name: "constant.TaskPlatform*", key: goModule + "/constant#TaskPlatformSuno",
				purpose: "任务平台字符串契约，同时是 taskPluginKeys 的键与 DB 里任务的 platform 列取值。改字符串会让历史任务记录与新记录分裂成两个平台。",
			},
			{
				name: "constant.MjAction*", key: goModule + "/constant#MjActionImagine",
				purpose: "Midjourney 动作单源（含 MidjourneyModel2Action 模型名映射）。前端绘图日志的下拉直接镜像它，见镜像组 M1。",
			},
			{
				name: "constant.legacyTaskActionAliases", anchor: "var legacyTaskActionAliases = map[string]string{", anchorFile: "constant/task.go",
				see:     goModule + "/constant#NormalizeTaskAction",
				purpose: "旧驼峰动作 -> 规范 snake_case 动作的归一表，NormalizeTaskAction 靠它读历史数据。前端 TASK_ACTIONS 镜像的是这张表的键（镜像组 M2），删别名前必须先迁移历史行。",
			},
			{
				name: "common.OptionMap", key: goModule + "/common#OptionMap",
				purpose: "全进程唯一的系统配置内存表（键数见第五节，由 InitOptionMap 播种）。写读都经它，复制一份就会让管理台保存的值与运行时变量脱节。",
			},
			{
				name: "model.IsKnownOptionKey", key: goModule + "/model#IsKnownOptionKey",
				purpose: "options 写入白名单：不在 OptionMap、也不在 config.GlobalConfig 前缀里的键一律拒绝。新增可调项没在这里登记，前端保存会静默失效。",
			},
			{
				name: "config.GlobalConfig", key: goModule + "/setting/config#GlobalConfig",
				purpose: "配置段注册中心（27 个 Register 段，清单见第五节）。段名或 json 标签变更后，DB 里的旧 option 值再也反序列化不回来。",
			},
			{
				name: "jsplugin.APIVersion1", key: goModule + "/pkg/jsplugin#APIVersion1",
				purpose: "任务插件 manifest 的协议版本；校验发生在同包的 decodeMeta 里，docs/plugin-api/v1.* 三份表示必须同步递增（镜像组 M6）。",
			},
			{
				name: "jsplugin.decodeMeta 字段白名单", anchor: `case "requiredCapabilities", "submitResponseTypes"`, anchorFile: "pkg/jsplugin/registry.go",
				purpose: "上传插件时 manifest 允许出现的字段清单。少一个字段 → 官方市场下发的插件直接被拒（unknown field），多一个字段 → 文档与实现脱节。",
			},
			{
				name: "plugins.taskPlugins (go:embed tasks)", anchor: "//go:embed tasks", anchorFile: "plugins/embed.go",
				purpose: "12 个内置任务插件以目录形式嵌入二进制；目录改名或新增都会改变可选平台集合，需与 taskPluginKeys 和前端平台下拉一起看。",
			},
			{
				name: "ratio_setting.defaultModelRatio", anchor: "var defaultModelRatio = map[string]float64{", anchorFile: "setting/ratio_setting/model_ratio.go",
				purpose: "约 240 条模型倍率内置默认，运行期可被 DB 覆盖（model/model_pricing_config.go）。改这里只影响“从未被管理员设置过”的模型，别指望它覆盖已有定价行。",
			},
			{
				name: "model.modelPricingOptionKeys", anchor: "modelPricingOptionKeys", anchorFile: "model/model_pricing_config.go",
				purpose: "DB 覆盖层认识的定价 option 键清单，和 ratio_setting 的默认表成对维护；漏一项会让该定价设置在重启后丢失。",
			},
			{
				name: "modelpricing: defaultVendorRules", anchor: "defaultVendorRules", anchorFile: "model/pricing_default.go",
				purpose: "模型名前缀 -> 厂商的 34 条规则，定价页按它归组。新增渠道模型若前缀不匹配会落到 Unknown 厂商，管理员看不到该模型的默认价。",
			},
			{
				name: "i18n.Msg* 常量", key: goModule + "/i18n#MsgInvalidParams",
				purpose: "后端面向用户的消息 ID 单源（267 个），值就是 locales/*.yaml 的顶层键（镜像组 M4）。新增消息只加常量不补 yaml，用户会看到裸键名。",
			},
			{
				name: "i18n.resources(前端) / INTERFACE_LANGUAGE_OPTIONS", key: "web/default/src/i18n/config.ts#resources",
				purpose: "六语包合并与语言清单的单源，supportedLngs 在同一个文件里重复出现一次；zh-TW 是本地有意删除的，不得从上游重新引入。",
			},
			{
				name: "usage-logs: MJ_TASK_TYPES / TASK_ACTIONS / TASK_STATUS", key: featLogs + "#MJ_TASK_TYPES",
				purpose: "绘图与任务日志页的动作/状态字典，是后端常量的手工镜像（M1、M2）；classic 前端还有一份同名副本（M7），两端都要改。",
			},
			{
				name: "channels: CHANNEL_TYPES / CHANNEL_TYPE_CONFIGS", key: featChans + "#CHANNEL_TYPES",
				purpose: "渠道管理表单的渠道字典与图标/字段配置，手工镜像 constant/channel.go（M3）。后端加渠道号但这里没加，下拉里就选不到。",
			},
			{
				name: "lib/currency.ts 金额格式化", key: "web/default/src/lib/currency.ts#formatCurrencyFromUSD",
				purpose: "金额展示的单源封装（引用面见「关联文件」列与 --audit）。绕过它自己拼 Intl 会丢币种切换与 locale 转换约定，见 web/default/AGENTS.md 的 Intl 规则。",
			},
			{
				name: "lib/format.ts 数字格式化", key: "web/default/src/lib/format.ts#formatNumber",
				purpose: "普通/紧凑数字展示的单源；AGENTS.md 禁止在业务组件里重复实现，改动会波及看板与用量页所有数字。",
			},
			{
				name: "router/api-router.go 的 /api 分组", anchor: `apiRouter :=`, anchorFile: "router/api-router.go",
				purpose: "管理台路由前缀单源；前端各 feature 的 api.ts 手写同一批路径（M11），改前缀必须两端同改，否则只有 404。",
			},
		},
		"2": {
			{
				name: "dto.NotifyType*", key: "github.com/QuantumNous/new-api/relaykit/dto#NotifyTypeEmail",
				purpose: "通知渠道字符串契约（email/webhook/bark/gotify），controller/user.go 与 service/notify-limit.go 按值分支。改值会让用户设置里的通知方式失效。",
			},
			{
				name: "wsmanager.redisChannel", anchor: `redisChannel       = "new-api:wsmanager:channel-close"`, anchorFile: "pkg/wsmanager/wsmanager.go",
				purpose: "跨实例广播频道前缀，实际主题由 channelCloseTopic 拼上 :db:<序号> 以防不同库的部署互相关闭渠道。多节点部署时若只改一侧，禁用渠道不会通知到其他节点的活跃 WebSocket。",
			},
			{
				name: "constant.TokenField*", key: goModule + "/constant#TokenFieldGroup",
				purpose: "令牌上下文透传的字段名（RemainQuota/Group）。索引显示当前没有任何生产代码跨文件引用它们，与下面的 *KeyFmt 一样属于疑似失效的登记，改名前先确认调用方是否早已内联。",
			},
			{
				name: "constant.*KeyFmt 缓存键格式", key: goModule + "/constant#UserGroupKeyFmt",
				purpose: "命名最像单源，但索引显示没有任何生产代码引用它（真实缓存在 model/user_cache.go、pkg/cachex 里内联拼键）。改动无外部影响，也说明它已经与实现脱节。",
			},
			{
				name: "context key 常量组", key: goModule + "/constant#ContextKeyUserId",
				purpose: "gin Context 键名单源（54 个），middleware 写、relay/service 读。字符串键散落会让读写两侧对不上且不报错。",
			},
			{
				name: "relaykit/types.RelayFormat*", key: "github.com/QuantumNous/new-api/relaykit/types#RelayFormatClaude",
				purpose: "中继协议格式标识，跨 root 与 relaykit 两个 module 使用；改值要同时看 relaykit 的转换器与 host 的分派。",
			},
			{
				name: "relaykit/types.ErrorCode*", key: "github.com/QuantumNous/new-api/relaykit/types#ErrorCodeInvalidRequest",
				purpose: "统一错误码字符串，前端按码做分支提示。新增/改名错误码未同步前端，会把可操作错误显示成通用失败。",
			},
			{
				name: "ADMIN_PERMISSION_RESOURCES / ACTIONS", key: "web/default/src/lib/admin-permissions.ts#ADMIN_PERMISSION_RESOURCES",
				purpose: "管理员权限资源与动作清单，前端按它渲染按钮与路由守卫，后端 casbin 策略用同名资源/动作；两侧各写一遍，不一致就是“看得到按钮但 403”。",
			},
		},
		"3": {
			{
				name: "默认端口 3000", anchor: `Int("port",`, anchorFile: "common/init.go",
				purpose: "Go 侧默认监听端口，与 Dockerfile EXPOSE、docker-compose 端口映射、.env.example 手工保持一致（M9）；OAuth 回调与部署文档里也写死了它。",
			},
			{
				name: "前端开发端口 5173", anchor: "DEV_WEB_PORT ?= 5173", anchorFile: "makefile",
				purpose: "makefile 变量与 rsbuild 的代理目标成对出现，只改一侧会让 dev 工作流指向错误后端。",
			},
			{
				name: "SQL_DSN / REDIS_CONN_STRING 等环境变量", anchor: "SQL_DSN", anchorFile: "docker-compose.yml",
				purpose: "环境变量名没有集中声明表（common/init.go 里 50+ 处直接 GetEnvOrDefault），compose、.env.example 与部署文档各写一遍；改名只表现为“配置没生效”，不会有报错。",
			},
			{
				name: "constant.ChannelBaseURLs 的上游地址", key: goModule + "/constant#GetChannelBaseURL",
				purpose: "各渠道内置默认上游地址的读取入口（数组本体见第一节），经 /api/channel/default_base_urls 下发到前端表单占位；厂商换域名只改这里，不影响已保存渠道。",
			},
			{
				name: "vertex.DefaultAPIVersion / OpenSourceAPIVersion", key: goModule + "/relay/channel/vertex#DefaultAPIVersion",
				purpose: "上游 REST 版本串写在 URL 构造里，属于外部服务契约；升级版本要同时确认请求体 schema 是否兼容，不能只改常量。",
			},
		},
		"4": {
			{
				name: "model.DB", key: goModule + "/model#DB",
				purpose: "主库唯一 *gorm.DB（引用面见关联列与 --audit）。再开一个全局 DB 或把它缓存下来，会让事务、连接池与 AutoMigrate 的状态分裂。",
			},
			{
				name: "model.LOG_DB", key: goModule + "/model#LOG_DB",
				purpose: "独立日志库句柄，可与主库异引擎（含 ClickHouse）。所有日志读写分叉于它，换方言必须同时看 model/main.go 的建表 DDL。",
			},
			{
				name: "common.RDB", key: goModule + "/common#RDB",
				purpose: "Redis 客户端单例，配合 RedisEnabled 决定是否走缓存。业务里 new 第二个客户端会让连接数与 NOSCRIPT 重试行为分叉。",
			},
			{
				name: "common.OptionMap", key: goModule + "/common#OptionMap",
				purpose: "配置内存表单例（见第一节）：任何“复制一份 OptionMap”的写法都会让管理台保存的值和运行时读到的值不一致。",
			},
			{
				name: "cachex 混合缓存实例", anchor: "memOnce sync.Once", anchorFile: "pkg/cachex/hybrid_cache.go",
				purpose: "进程内 + Redis 的混合缓存由 sync.Once 建单例并带命名空间。多建实例会让失效广播与本地副本失去一致性。",
			},
			{
				name: "service 系统实例上报器", anchor: "systemInstanceReporterOnce", anchorFile: "service/system_instance.go",
				purpose: "系统实例身份（含 SchemaVersion）单例，多节点上报靠它区分；重复生成会让任务归属与历史清理判错。",
			},
			{
				name: "tokenkit 分词器句柄", anchor: "sync.OnceValue", anchorFile: "tokenkit/tokenizer.go",
				purpose: "codec 只初始化一次（relaykit 之外的独立 module），重复加载会翻倍内存并让 token 计数口径漂移。",
			},
			{
				name: "i18n.GetLocalizer / T()", key: goModule + "/i18n#GetLocalizer",
				see:     goModule + "/i18n#T",
				purpose: "go-i18n Localizer 由 //go:embed locales/*.yaml 构建并按语言缓存；另建一份 localizer 会让运行期翻译包与嵌入目录不一致。对外消费入口是同包的 T()。",
			},
			{
				name: "Responses WebSocket 引擎", anchor: "responsesWSRequestEngine", anchorFile: "controller/responses_websocket.go",
				purpose: "sync.OnceValue 建立的 gin.Engine 单例；再起一份会让同一频道出现两套心跳与关闭广播。",
			},
		},
		"5": {},
		"6": {
			{
				name: "model/main.go 的 AutoMigrate 列表", anchor: "func migrateDB", anchorFile: "model/main.go",
				purpose: "主库表、日志库表与 ClickHouse DDL 的唯一注册处：这里是 AutoMigrate 的全部模型清单（表名集合规模见 M8 基准侧）。新模型漏登记只在全新库上缺表；改列必须按 AGENTS.md 跑 SQLite/MySQL/PG 三库升级验证。",
			},
			{
				name: "显式 TableName() 覆盖", anchor: "func (AuthFlow) TableName() string", anchorFile: "model/auth_flow.go",
				purpose: "全仓 27 个显式表名方法，其余模型靠 GORM 复数化推导；裸 SQL（Table(\"abilities\")、FROM quota_data）写死字符串，只改结构体名或只改 TableName 不会报错，运行期才炸（M8）。",
			},
			{
				name: "userCacheSchemaVersion", anchor: "userCacheSchemaVersion", anchorFile: "model/user_cache.go",
				purpose: "用户缓存结构版本号（当前 2），写入在 user_cache.go、比对在 user_auth_cache.go。加字段不递增，跨版本缓存会静默缺少新字段。",
			},
			{
				name: "AccessTokenSessionVersion / session.Version", anchor: "AccessTokenSessionVersion", anchorFile: "model/user_access_token.go",
				purpose: "访问令牌与会话的结构版本，登录态兼容判断依赖它。改语义不递增会把旧会话误判成合法。",
			},
			{
				name: "desktopgrant SchemaVersion", anchor: "desktop-ai-grant/v1", anchorFile: "desktopgrant/grant.go",
				purpose: "桌面授权凭据的格式版本，签发与校验两侧都比对它；只改一侧会让已签发的 grant 全部失效。",
			},
			{
				name: "billingexpr.DefaultExprVersion", key: "github.com/QuantumNous/new-api/pkg/billingexpr#DefaultExprVersion",
				purpose: "计费表达式编译版本；已入库表达式带版本，改语法却不递增会让历史快照按新语义重算，直接算错钱。",
			},
			{
				name: "payment CurrentComplianceTermsVersion", anchor: "CurrentComplianceTermsVersion", anchorFile: "setting/operation_setting/payment_setting.go",
				purpose: "支付合规条款版本，用户同意记录按版本判定是否需重签；改文案不递增会让旧同意继续生效。",
			},
			{
				name: "taskArtifactAccessVersion", anchor: "taskArtifactAccessVersion", anchorFile: "service/task_artifact_access.go",
				purpose: "任务产物访问凭证的格式版本，签发与校验共用；只改一侧会让已签发链接集体 403。",
			},
		},
		"7": {
			{
				name: "web/default/src/i18n/locales/{en,zh,fr,ja,ru,vi}.json", anchor: "en.json", anchorFile: "web/default/src/i18n/config.ts",
				purpose: "前端文案六语包，键集必须对齐（M5）。少键的语言直接回落，不报错、只是界面变英文。",
			},
			{
				name: "i18n/locales/{en,zh-CN,zh-TW}.yaml", anchor: "//go:embed locales/*.yaml", anchorFile: "i18n/i18n.go",
				purpose: "后端消息目录，键来自 i18n/keys.go 常量值（M4）。zh-TW 在这里仍然是受支持语言，与前端有意删除 zh-TW 的口径不同。",
			},
			{
				name: "docs/plugin-api/v1.md + v1.schema.json + v1.d.ts", anchor: "apiVersion", anchorFile: "docs/plugin-api/v1.schema.json",
				purpose: "同一份插件契约的三份手工表示（文档/JSON Schema/TS 类型），加上 registry.go 白名单共四处；任一处漏字段都会让插件作者被拒或写出无效 manifest（M6）。",
			},
			{
				name: "docs/openapi/api.json", anchor: `"paths"`, anchorFile: "docs/openapi/api.json",
				purpose: "对外接口文档，与 router 注册无生成关系、纯手写；文档只覆盖一部分路由前缀（缺口规模见 M12），改路由后要单独同步。",
			},
			{
				name: "plugins/tasks/<plugin>/plugin.js", anchor: "entries, err := fs.ReadDir(taskPlugins, \"tasks\")", anchorFile: "plugins/embed.go",
				purpose: "内置插件目录本身即注册表，meta.key 必须与 relay 的 taskPluginKeys 值一致（M10），usageSchema 的数字字段同时是计费单价入口。",
			},
			{
				name: "VERSION", anchor: "VERSION", anchorFile: "makefile",
				purpose: "仓库里是刻意的空文件（上游 f4450040b 只放了空壳），真实版本号靠构建注入：makefile 的 VITE_REACT_APP_VERSION 与 Go 侧 env VERSION。两条注入链路口径不一致时，前端关于页与 /api/status 显示的版本会分叉。",
			},
			{
				name: "web/default/src/i18n/locales/_reports/_sync-report.json", anchor: "_sync-report.json", anchorFile: "web/default/scripts/sync-i18n.mjs",
				purpose: "i18n 同步脚本自己产出的报告，是生成物而不是事实源；判断翻译缺口要以 M5 的实测键集为准，不要相信这份报告里的 0。",
			},
		},
	}
}

// sectionTitles 文档分节标题（顺序即输出顺序）。
var sectionTitles = []struct{ id, title string }{
	{"1", "一、单一事实源"},
	{"2", "二、跨模块字符串契约（服务名/事件名/键名）"},
	{"3", "三、端口与外部服务"},
	{"4", "四、运行时单例"},
	{"5", "五、配置段的顶层键"},
	{"6", "六、数据库表与 schema 版本"},
	{"7", "七、数据文件（非代码单源）"},
	{"8", "八、高引用导出符号索引"},
}

// ---------------------------------------------------------------------------
// 渲染
// ---------------------------------------------------------------------------

const docPath = "docs/symbol-map.md"

func (ix *Index) lineOf(key string) (string, string, error) {
	d, ok := ix.decls[key]
	if !ok {
		return "", "", fmt.Errorf("符号不存在于索引: %s", key)
	}
	loc := fmt.Sprintf("L%d", d.Line)
	if d.End > d.Line {
		loc = fmt.Sprintf("L%d-L%d", d.Line, d.End)
	}
	return d.File, loc, nil
}

func firstLineContaining(root, rel, needle string) (int, error) {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return 0, err
	}
	for i, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, needle) {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("%s 中未找到锚点文本 %q", rel, needle)
}

func escCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}

func (ix *Index) consumersCell(key string) string {
	if key == "" {
		return "—"
	}
	list := ix.importerList(key, true)
	if len(list) == 0 {
		if ix.Importers(key, false) > 0 {
			return "仅测试引用"
		}
		return "（无生产引用）"
	}
	var parts []string
	for i, r := range list {
		if i == 6 {
			parts = append(parts, fmt.Sprintf("…(+%d)", len(list)-6))
			break
		}
		where := r.File
		if r.Enclosing != "" && r.Enclosing != "(模块)" && r.Enclosing != "(包级)" {
			where = fmt.Sprintf("%s#%s", r.File, r.Enclosing)
		}
		parts = append(parts, fmt.Sprintf("%s:%d", where, r.Line))
	}
	return escCell(strings.Join(parts, "；"))
}

func renderRowTable(c *runCtx, rows []row, missing *[]string) string {
	var b strings.Builder
	b.WriteString("| 变量名 | 出处文件 | 行号/位置 | 关联文件 | 用途说明 |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, r := range rows {
		file, loc := r.anchorFile, ""
		if r.key != "" {
			f, l, err := c.ix.lineOf(r.key)
			if err != nil {
				*missing = append(*missing, err.Error())
				file = "（未解析）"
				loc = "—"
			} else {
				file, loc = f, l
			}
		} else if r.anchorFile != "" {
			n, err := firstLineContaining(c.root, r.anchorFile, r.anchor)
			if err != nil {
				*missing = append(*missing, err.Error())
				loc = "—"
			} else {
				loc = fmt.Sprintf("L%d", n)
			}
		}
		consumers := "—"
		switch {
		case r.see != "":
			consumers = c.ix.consumersCell(r.see)
		case r.key != "":
			consumers = c.ix.consumersCell(r.key)
		}
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n",
			escCell(r.name), escCell(file), loc, consumers, escCell(r.purpose)))
	}
	return b.String()
}

func renderMirrorTables(verdicts []verdict) string {
	var b strings.Builder
	b.WriteString("| 镜像组 | 基准侧（事实源） | 对照侧 | 条数 | 结论 | 差异明细 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, v := range verdicts {
		for j, r := range v.results {
			basis := v.mirror.basis.label
			if j > 0 {
				basis = "〃"
			}
			detail := "—"
			switch {
			case r.err != "":
				detail = escCell(r.err)
			case r.same && len(r.stale) == 0 && r.registered > 0:
				detail = escCell(fmt.Sprintf("仅登记内的 %d 项差异，见台账 %s", r.registered, acceptedLedgerPath))
			case r.same && v.mirror.subset:
				detail = escCell(fmt.Sprintf("基准 %d 项 / 对照侧 %d 项，子集校验通过（基准独有 %d 项不算漂移）",
					len(v.base), r.count, len(v.base)-r.count))
			case r.same:
				detail = escCell(fmt.Sprintf("两侧各 %d 项，完全相同", r.count))
			default:
				detail = escCell(diffCell(r.missing, r.extra))
				if len(r.stale) > 0 {
					detail += escCell(fmt.Sprintf("；登记项里有 %d 个已不再缺失（可清理台账）", len(r.stale)))
				}
			}
			b.WriteString(fmt.Sprintf("| %s %s | %s | %s | %d | %s | %s |\n",
				v.mirror.id, escCell(v.mirror.title), escCell(basis), escCell(r.label), r.count, r.status(), detail))
		}
	}
	return b.String()
}

func diffCell(missing, extra []string) string {
	var segs []string
	if len(missing) > 0 {
		segs = append(segs, fmt.Sprintf("对照侧缺 %d 项: %s", len(missing), joinCapped(missing, 8)))
	}
	if len(extra) > 0 {
		segs = append(segs, fmt.Sprintf("对照侧多 %d 项: %s", len(extra), joinCapped(extra, 8)))
	}
	return strings.Join(segs, "；")
}

func joinCapped(items []string, n int) string {
	shown := make([]string, 0, len(items))
	for _, it := range items {
		shown = append(shown, displayKey(it))
	}
	if len(shown) <= n {
		return strings.Join(shown, ", ")
	}
	return strings.Join(shown[:n], ", ") + fmt.Sprintf(" …(+%d)", len(shown)-n)
}

// displayKey 把内部路径分隔符还原成可读形式（JSON 叶子键用 \x00 连接）。
func displayKey(s string) string {
	if i := strings.Index(s, "\x00"); i >= 0 {
		return strings.ReplaceAll(s, "\x00", "/")
	}
	return s
}

func renderDoc(c *runCtx, stats runStats) (string, []string) {
	var missing []string
	verdicts := collectVerdicts(c)
	curated := curatedRows()
	var b strings.Builder
	b.WriteString("<!-- 本文件由 scripts/symbol-map.go 生成，请勿手改：任何人工修改都会在下次 --write 时被覆盖。 -->\n")
	b.WriteString("<!-- 人工判据（哪些条目进表、用途说明）写在 scripts/symbol-map.go 的 curatedRows() 里；出处、行号与关联文件全部来自 AST 索引。 -->\n")
	b.WriteString("\n# 符号地图（变量出处与关联文件对照表）\n")
	b.WriteString("\n查「某个常量/服务名/表/端口定义在哪、改了会牵动谁」先看本表，再按表里的文件去读代码，不要全仓 grep。\n")
	b.WriteString("\n## 生成方式与口径\n")
	// 统计行随全仓文件数变化，放在 HTML 注释里并从比对中剔除：
	// 否则别人新增一个无关文件就会让 --check 判红（假警报）。
	b.WriteString(fmt.Sprintf("<!-- 生成时统计（不参与 --check/--verify 比对）：Go 生产文件 %d、TS/TSX 生产文件 %d、导出符号 %d（Go %d / TS %d）、引用点 %d -->\n",
		stats.goFiles, stats.tsFiles, stats.decls, stats.goDecls, stats.tsDecls, stats.refs))
	b.WriteString("- 覆盖全仓 Go 生产文件与 `web/default/src` 下的 TS/TSX；具体数量见本节的生成时统计注释\n")
	b.WriteString("- 行号与关联文件均为生成物；「用途说明」是人工判据，写在生成器里\n")
	b.WriteString("- 同名符号以 `文件#符号` 为唯一锚点，表中「出处文件」列即所取的那一处\n")
	b.WriteString("- 关联文件只列真实引用（Go 用 go/ast 限定名与同包跨文件引用，TS 用 import 绑定），每格最多 6 条，超出记 `…(+N)`\n")
	b.WriteString("- 已排除：node_modules、vendor、dist、构建产物、素材与备份目录、`*.gen.ts` 生成代码、上游 classic 前端源码（web/src）\n")
	b.WriteString("- 测试文件的引用不计入「进口方」；只被测试引用时标为「仅测试引用」\n")
	b.WriteString("\n## 怎么保证它不烂\n")
	b.WriteString("- 提交前钩子 `.githooks/pre-commit`：先跑 `--write`，再自动暂存本文；摘要块被改写时拦住提交、要求人工 `git add AGENTS.md`\n")
	b.WriteString("- 每台机器启用一次：`git config core.hooksPath .githooks`\n")
	b.WriteString("- 契约测试 `scripts/symbol-map_test.go` 跑 `--verify`，由 `make test` 与 CI 的 backend job 覆盖\n")
	b.WriteString("- 四种模式：`--write` 生成 / `--check` 严格比对（行号漂移判红）/ `--verify` 语义比对（行号漂移只警告）/ `--audit` 候选符号扇入排名\n")
	b.WriteString(fmt.Sprintf("- 已知但暂未修的漂移登记在 %s（台账是数据，不是事实源；修好后 --verify 会提示清理登记）\n", acceptedLedgerPath))
	b.WriteString("\n## 1.1 手工镜像清单（每次改动都要核对；结论由脚本重算）\n")
	b.WriteString("\n> 判据：同一份数据在两个文件各写一遍。这类问题**不会报错**，只会静默少一个选项、少一个键或让两端行为分叉。\n")
	b.WriteString("\n")
	b.WriteString(renderMirrorTables(verdicts))
	b.WriteString("\n### 镜像组说明\n\n")
	for _, v := range verdicts {
		b.WriteString(fmt.Sprintf("- **%s** %s —— %s\n", v.mirror.id, v.mirror.title, v.mirror.note))
	}
	for _, sec := range sectionTitles {
		b.WriteString("\n## " + sec.title + "\n\n")
		if sec.id == "1.1" {
			continue
		}
		if sec.id == "5" {
			b.WriteString(renderSection5(c, &missing))
			continue
		}
		if sec.id == "8" {
			b.WriteString(renderSection8(c))
			continue
		}
		rows := curated[sec.id]
		if sec.id == "1" {
			// 第一节末尾补一行：渠道数组长度镜像
			b.WriteString(renderRowTable(c, rows, &missing))
			continue
		}
		b.WriteString(renderRowTable(c, rows, &missing))
	}
	b.WriteString("\n## 未解析条目\n\n")
	if len(missing) == 0 {
		b.WriteString("无。所有人工登记的符号与锚点都能在仓库里定位到。\n")
	} else {
		for _, m := range dedupeSorted(missing) {
			b.WriteString("- " + m + "\n")
		}
	}
	return b.String(), missing
}

func renderSection5(c *runCtx, missing *[]string) string {
	var b strings.Builder
	b.WriteString("| 变量名 | 出处文件 | 行号/位置 | 关联文件 | 用途说明 |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	sections, err := goConfigSections(c.root, settingFiles(c))
	if err != nil {
		*missing = append(*missing, err.Error())
		sections = nil
	}
	b.WriteString(fmt.Sprintf("| config.GlobalConfig 注册的配置段 | setting/** | 各段的 Register 调用 | 见 model/option.go 的 handleConfigUpdate | 共 %d 段：%s。段名是 options 表里的键前缀，改段名等于让已保存的配置失效。 |\n",
		len(sections), escCell(strings.Join(sections, ", "))))
	keys, err := goOptionMapKeys(c.root, "model/option.go")
	if err != nil {
		*missing = append(*missing, err.Error())
		keys = nil
	}
	b.WriteString(fmt.Sprintf("| common.OptionMap 播种的键 | model/option.go | InitOptionMap | model.IsKnownOptionKey | 共 %d 个键；写入白名单由 OptionMap ∪ 配置段前缀 ∪ 少量硬编码键组成，新增可调项两处都要登记。 |\n", len(keys)))
	b.WriteString("\n<details><summary>配置段清单与 option 键数量（点开核对）</summary>\n\n")
	b.WriteString("配置段：" + escCell(strings.Join(sections, "、")) + "\n\n")
	b.WriteString("option 键样例（按字典序前 12 个）：" + escCell(strings.Join(capList(keys, 12), "、")) + "\n\n")
	b.WriteString("</details>\n")
	return b.String()
}

func capList(in []string, n int) []string {
	if len(in) <= n {
		return in
	}
	return in[:n]
}

func settingFiles(c *runCtx) []string {
	var out []string
	for _, gf := range c.ix.goFiles {
		if gf.test || !strings.HasPrefix(gf.rel, "setting/") {
			continue
		}
		out = append(out, gf.rel)
	}
	return out
}

const autoImportersFloor = 2 // 收录下限（任务判据）
const autoImportersCut = 20  // 本表实际门槛：高于下限，避免把全仓导出塞进表
const autoRowCap = 80

func renderSection8(c *runCtx) string {
	type cand struct {
		key       string
		importers int
		decl      *Decl
	}
	var list []cand
	for key, d := range c.ix.decls {
		if d.Kind == "reexport" {
			continue // 纯再导出（shadcn 组件转发）不构成需要同步的事实源
		}
		imp := c.ix.Importers(key, true)
		if imp < autoImportersCut {
			continue
		}
		list = append(list, cand{key: key, importers: imp, decl: d})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].importers != list[j].importers {
			return list[i].importers > list[j].importers
		}
		return list[i].key < list[j].key
	})
	total := len(list)
	if len(list) > autoRowCap {
		list = list[:autoRowCap]
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("自动口径：生产代码进口方 >= %d（任务下限为 %d，此处按高引用截断），并排除纯再导出条目。"+
		"符合 >= %d 的候选共 %d 条，本表收录前 %d 条；完整排名用 `go run scripts/symbol-map.go --audit --top 400` 现场取。\n\n",
		autoImportersCut, autoImportersFloor, autoImportersCut, total, len(list)))
	b.WriteString("| 变量名 | 出处文件 | 行号/位置 | 关联文件 | 用途说明 |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, cd := range list {
		loc := fmt.Sprintf("L%d", cd.decl.Line)
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %d 个文件引用（%s） |\n",
			escCell(cd.decl.Name), escCell(cd.decl.File), loc, c.ix.consumersCell(cd.key),
			cd.importers, kindLabel(cd.decl.Kind)))
	}
	return b.String()
}

func kindLabel(k string) string {
	switch k {
	case "const":
		return "包级常量"
	case "var":
		return "包级变量"
	case "func":
		return "导出函数"
	case "method":
		return "类型方法"
	case "struct", "interface", "type":
		return "类型定义"
	case "function":
		return "导出函数"
	case "class":
		return "导出类"
	default:
		return k
	}
}

// ---------------------------------------------------------------------------
// AGENTS.md 摘要块
// ---------------------------------------------------------------------------

const blockBegin = "<!-- SYMBOL-MAP:BEGIN 由 scripts/symbol-map.go 生成，勿手改 -->"
const blockEnd = "<!-- SYMBOL-MAP:END -->"

func agentsBlockText(verdicts []verdict) string {
	driftSet := map[string]bool{}
	var drift []string
	for _, v := range verdicts {
		if driftSet[v.mirror.id] {
			continue
		}
		for _, r := range v.results {
			if r.err != "" || !r.same {
				driftSet[v.mirror.id] = true
				drift = append(drift, v.mirror.id+" "+v.mirror.title)
				break
			}
		}
	}
	syncLine := "全部一致（仍以 --verify 为准）"
	if len(drift) > 0 {
		syncLine = fmt.Sprintf("当前有 %d 组不一致：%s", len(drift), strings.Join(capList(drift, 3), "；"))
	}
	lines := []string{
		blockBegin,
		"## 符号地图（先查表，再 grep）",
		"",
		"出处、行号、关联文件由 `scripts/symbol-map.go` 生成到 `docs/symbol-map.md`；人工判据在生成器的 `curatedRows()` 里。",
		"- 单源：`constant/channel.go`（渠道号+名字+BaseURL）、`common/api_type.go#ChannelType2APIType`、`relay/relay_adaptor.go#GetAdaptor`、`common/constants.go#OptionMap` + `model/option.go#IsKnownOptionKey`、`setting/config#GlobalConfig`、`pkg/jsplugin/registry.go`（插件 manifest 白名单）、`model/main.go`（AutoMigrate 表清单）、`i18n/keys.go` + `i18n/locales/*.yaml`",
		"- 前端单源：`web/default/src/features/channels/constants.ts#CHANNEL_TYPES`、`web/default/src/features/usage-logs/constants.ts#MJ_TASK_TYPES`、`web/default/src/i18n/config.ts#resources`、`web/default/src/lib/{format,currency}.ts`",
		"- 手工镜像（改动必须同批同步，漂移不报错）：前后端渠道字典 / MJ·任务动作 / 六语语言包 / 插件契约 v1.md·schema·d.ts·registry / 表名 vs 裸 SQL / 端口 3000 / classic↔default 常量副本 / 前端 api 路径 vs router 注册",
		"- 当前镜像一致性：" + syncLine,
		"- 命令：`go run scripts/symbol-map.go --write | --check | --verify | --audit`（钩子跑 --write，测试跑 --verify）",
		"- 钩子需每台机器执行一次：`git config core.hooksPath .githooks`",
		blockEnd,
	}
	return strings.Join(lines, "\n")
}

func patchBlock(path, block string) (changed bool, err error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	text := string(src)
	start := strings.Index(text, blockBegin)
	if start < 0 {
		// 追加到文件末尾，保持既有内容不动
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return true, os.WriteFile(path, []byte(text+"\n"+block+"\n"), 0o644)
	}
	end := strings.Index(text, blockEnd)
	if end < 0 || end < start {
		return false, fmt.Errorf("%s 的 SYMBOL-MAP 块缺少结束标记", path)
	}
	replaced := text[:start] + block + text[end+len(blockEnd):]
	if replaced == text {
		return false, nil
	}
	return true, os.WriteFile(path, []byte(replaced), 0o644)
}

// ---------------------------------------------------------------------------
// 模式
// ---------------------------------------------------------------------------

type runStats struct {
	goFiles, tsFiles, decls, goDecls, tsDecls, refs int
}

// acceptedLedgerPath 是「已核准差异」登记文件：数据而非代码，便于逐条 review。
const acceptedLedgerPath = "docs/symbol-map.accepted.json"

type acceptedEntry struct {
	Reason  string   `json:"reason"`
	Missing []string `json:"missing"`
	Extra   []string `json:"extra"`
}

// loadAccepted 读取登记文件（不存在则视为无登记）。
func loadAccepted(root string) map[string]acceptedEntry {
	out := map[string]acceptedEntry{}
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(acceptedLedgerPath)))
	if err != nil {
		return out
	}
	parsed := map[string]acceptedEntry{}
	toks := tokenizeTS(string(src))
	open, cl, ok := firstObjectRegion(toks)
	if !ok {
		return out
	}
	// 手工解析两层结构，避免依赖 encoding/json（仓库规定 JSON 走 common.*，
	// 而本脚本是 //go:build ignore 的独立工具，不参与模块构建，这里按最小面解析）。
	for i := open; i <= cl; i++ {
		if toks[i].kind != tkStr || i+2 > cl || toks[i+1].text != ":" || toks[i+2].text != "{" {
			continue
		}
		mirrorID := toks[i].text
		j := i + 2
		end, ok := matchBracket(toks, j)
		if !ok {
			break
		}
		for k := j; k <= end; k++ {
			if toks[k].kind != tkStr {
				continue
			}
			switch toks[k].text {
			case "reason":
				if v := jsonStringAfter(toks, k, end); v != "" {
					e := parsed[mirrorID]
					e.Reason = v
					parsed[mirrorID] = e
				}
			case "missing", "extra":
				field := toks[k].text
				for m := k; m <= end; m++ {
					if toks[m].text == "[" {
						c2, ok := matchBracket(toks, m)
						if !ok {
							break
						}
						var items []string
						for q := m + 1; q < c2; q++ {
							if toks[q].kind == tkStr {
								items = append(items, toks[q].text)
							}
						}
						e := parsed[mirrorID]
						if field == "missing" {
							e.Missing = items
						} else {
							e.Extra = items
						}
						parsed[mirrorID] = e
						k = c2
						break
					}
				}
			}
		}
		i = end
	}
	return parsed
}

func jsonStringAfter(toks []tsTok, idx, limit int) string {
	for j := idx + 1; j <= limit; j++ {
		if toks[j].text == ":" {
			if j+1 <= limit && toks[j+1].kind == tkStr {
				return toks[j+1].text
			}
			return ""
		}
	}
	return ""
}

// applyAccepted 把登记文件里的条目并入镜像的 accepted 映射（对所有对照侧生效）。
func applyAccepted(m *mirror, ledger map[string]acceptedEntry) {
	entry, ok := ledger[m.id]
	if !ok {
		return
	}
	if m.accepted == nil {
		m.accepted = map[string][]string{}
	}
	for _, t := range m.targets {
		m.accepted[t.label] = append(m.accepted[t.label], entry.Missing...)
		m.accepted[t.label+"/extra"] = append(m.accepted[t.label+"/extra"], entry.Extra...)
	}
	m.note = m.note + "（已登记差异：" + entry.Reason + "）"
}

func collectVerdicts(c *runCtx) []verdict {
	ledger := loadAccepted(c.root)
	specs := mirrorSpecs()
	var out []verdict
	for _, m := range specs {
		applyAccepted(&m, ledger)
		out = append(out, runMirror(c, m))
	}
	return out
}

func gatherStats(root string, ix *Index) runStats {
	s := runStats{}
	for _, gf := range ix.goFiles {
		if !gf.test {
			s.goFiles++
		}
	}
	for _, tf := range ix.tsFiles {
		if !tf.test {
			s.tsFiles++
		}
	}
	s.decls = len(ix.decls)
	s.goDecls = ix.countLang(langGo)
	s.tsDecls = ix.countLang(langTS)
	s.refs = ix.totalRefs()
	_ = root
	return s
}

func modeWrite(root string, ix *Index) int {
	c := newRunCtx(root, ix)
	doc, missing := renderDoc(c, gatherStats(root, ix))
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(docPath)), []byte(doc), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	block := agentsBlockText(collectVerdicts(c))
	changed, err := patchBlock(filepath.Join(root, "AGENTS.md"), block)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("已生成 %s（未解析条目 %d 个）\n", docPath, len(missing))
	if changed {
		fmt.Println("AGENTS.md 摘要块有变化（需要人工过目后 git add）")
	} else {
		fmt.Println("AGENTS.md 摘要块无变化")
	}
	if len(missing) > 0 {
		for _, m := range dedupeSorted(missing) {
			fmt.Println("  未解析:", m)
		}
		return 1
	}
	return 0
}

// stripVolatile 去掉不随代码语义变化的生成时统计行（两种比对模式都用）。
func stripVolatile(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		if strings.HasPrefix(l, "<!-- 生成时统计") {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// stripLines 抹掉行号与引用行号，得到「语义投影」：并行开发时行号天天变，不该判红。
func stripLines(s string) string {
	re1 := regexp.MustCompile(`L\d+(?:-L\d+)?`)
	s = re1.ReplaceAllString(s, "L?")
	re2 := regexp.MustCompile(`:[0-9]{1,6}`)
	s = re2.ReplaceAllString(s, ":?")
	return stripVolatile(s)
}

func modeCheck(root string, ix *Index) int {
	c := newRunCtx(root, ix)
	want, _ := renderDoc(c, gatherStats(root, ix))
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(docPath)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s 不存在，先跑 --write\n", docPath)
		return 1
	}
	bad := 0
	if stripVolatile(string(got)) != stripVolatile(want) {
		reportDocDiff(stripVolatile(string(got)), stripVolatile(want))
		bad = 1
	}
	blockWant := agentsBlockText(collectVerdicts(c))
	gotBlock, err := extractBlock(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if gotBlock != blockWant {
		fmt.Println("AGENTS.md 摘要块与生成结果不一致：")
		reportBlockDiff(gotBlock, blockWant)
		bad = 1
	}
	if bad == 0 {
		fmt.Println("--check 通过：文档与摘要块都是最新生成物")
	}
	return bad
}

func extractBlock(path string) (string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := string(src)
	i := strings.Index(text, blockBegin)
	j := strings.Index(text, blockEnd)
	if i < 0 || j < 0 || j < i {
		return "", fmt.Errorf("%s 里找不到完整的 SYMBOL-MAP 块", path)
	}
	return text[i : j+len(blockEnd)], nil
}

func reportDocDiff(got, want string) {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	n := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		a, bb := "", ""
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			bb = w[i]
		}
		if a == bb {
			continue
		}
		n++
		if n <= 20 {
			fmt.Printf("行 %d\n  文档: %s\n  现算: %s\n", i+1, trunc(a, 160), trunc(bb, 160))
		}
	}
	fmt.Printf("共 %d 行不一致（行号漂移/符号增删/说明变化都会落在这里）\n", n)
}

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func modeVerify(root string, ix *Index) int {
	c := newRunCtx(root, ix)
	doc, missing := renderDoc(c, gatherStats(root, ix))
	fails := 0
	for _, m := range dedupeSorted(missing) {
		fmt.Println("FAIL 符号/锚点未解析:", m)
		fails++
	}
	verdicts := collectVerdicts(c)
	var drifted []string
	for _, v := range verdicts {
		for _, r := range v.results {
			if r.err != "" {
				fmt.Printf("FAIL 镜像组 %s 无法比对（%s）: %s\n", v.mirror.id, r.label, r.err)
				fails++
				continue
			}
			if !r.same {
				fmt.Printf("FAIL 镜像组 %s 漂移（%s）: %s\n", v.mirror.id, r.label, diffCell(r.missing, r.extra))
				fails++
				drifted = append(drifted, v.mirror.id)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(docPath))); err != nil {
		fmt.Println("FAIL 生成物缺失:", docPath)
		fails++
	} else {
		onDisk, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(docPath)))
		if err != nil {
			fmt.Println("FAIL 读取生成物:", err)
			fails++
		} else if stripLines(string(onDisk)) != stripLines(doc) {
			fmt.Println("FAIL 文档语义与当前代码不一致（符号增删或说明过期）：")
			diffSemanticLines(string(onDisk), doc)
			fails++
		} else {
			if stripVolatile(string(onDisk)) != stripVolatile(doc) {
				fmt.Println("WARN 仅行号/引用位置漂移（不影响结论）：跑 --write 刷新")
			}
			fmt.Println("OK 文档语义与代码一致")
		}
	}
	block, err := extractBlock(filepath.Join(root, "AGENTS.md"))
	switch {
	case err != nil:
		fmt.Println("FAIL AGENTS.md 摘要块缺失或不完整:", err)
		fails++
	case stripLines(block) != stripLines(agentsBlockText(verdicts)):
		fmt.Println("FAIL AGENTS.md 摘要块内容与镜像结论不一致")
		fails++
	default:
		fmt.Println("OK AGENTS.md 摘要块在位")
	}
	if fails == 0 {
		fmt.Printf("--verify 通过：%d 组镜像一致\n", len(verdicts))
		return 0
	}
	fmt.Printf("--verify 失败：%d 项\n", fails)
	return 1
}

func diffSemanticLines(got, want string) {
	g := strings.Split(stripLines(got), "\n")
	w := strings.Split(stripLines(want), "\n")
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		a, bb := "", ""
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			bb = w[i]
		}
		if a == bb {
			continue
		}
		shown++
		if shown <= 15 {
			fmt.Printf("  行 %d\n    文档: %s\n    现算: %s\n", i+1, trunc(a, 150), trunc(bb, 150))
		}
	}
}

func reportBlockDiff(got, want string) {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		a, b := "", ""
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			fmt.Printf("  块行 %d\n    现有: %s\n    应为: %s\n", i+1, trunc(a, 150), trunc(b, 150))
		}
	}
}

// ---------------------------------------------------------------------------
// 入口
// ---------------------------------------------------------------------------

var goModules *moduleSet

func main() {
	repoFlag := flag.String("repo", "", "仓库根目录（默认自动定位）")
	writeMode := flag.Bool("write", false, "重新生成文档与摘要块")
	checkMode := flag.Bool("check", false, "严格比对")
	verifyMode := flag.Bool("verify", false, "语义比对")
	auditMode := flag.Bool("audit", false, "候选符号扇入排名")
	top := flag.Int("top", 40, "--audit 显示条数")
	flag.Parse()

	if n := flag.NArg(); n > 0 {
		fmt.Fprintf(os.Stderr, "多余参数: %v\n", flag.Args())
		os.Exit(2)
	}

	modes := map[string]bool{"--write": *writeMode, "--check": *checkMode, "--verify": *verifyMode, "--audit": *auditMode}
	count := 0
	for _, on := range modes {
		if on {
			count++
		}
	}
	if count != 1 {
		fmt.Fprintln(os.Stderr, "必须且只能指定一种模式: --write | --check | --verify | --audit")
		os.Exit(2)
	}

	root := *repoFlag
	if root == "" {
		r, err := findRepoRoot()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		root = r
	}
	ms, err := loadModules(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	goModules = ms

	ix := newIndex()
	if err := ix.walk(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ix.buildConstTable(root)
	ix.collectGoRefs(root)
	fmt.Fprintf(os.Stderr, "索引: %d 个导出符号（Go %d / TS %d）, %d 个引用点\n",
		len(ix.decls), ix.countLang(langGo), ix.countLang(langTS), ix.totalRefs())

	if *auditMode {
		runAudit(ix, root, *top)
		return
	}
	if *writeMode {
		os.Exit(modeWrite(root, ix))
	}
	if *checkMode {
		os.Exit(modeCheck(root, ix))
	}
	os.Exit(modeVerify(root, ix))
}

func (ix *Index) countLang(l lang) int {
	n := 0
	for _, d := range ix.decls {
		if d.Lang == l {
			n++
		}
	}
	return n
}

func (ix *Index) totalRefs() int {
	n := 0
	for _, rs := range ix.refs {
		n += len(rs)
	}
	return n
}

func runAudit(ix *Index, root string, topN int) {
	type row struct {
		key       string
		decl      *Decl
		importers int
		mentions  int
		funcs     int
	}
	var rows []row
	for key, d := range ix.decls {
		imp := ix.Importers(key, true)
		if imp < 2 {
			continue
		}
		rows = append(rows, row{key: key, decl: d, importers: imp, mentions: ix.mentions(key), funcs: ix.enclosingFuncs(key)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].importers != rows[j].importers {
			return rows[i].importers > rows[j].importers
		}
		if rows[i].mentions != rows[j].mentions {
			return rows[i].mentions > rows[j].mentions
		}
		return rows[i].key < rows[j].key
	})
	fmt.Printf("候选导出符号（生产代码进口方 >= 2）: %d 个\n\n", len(rows))
	fmt.Printf("%-6s %-8s %-6s %-8s %s\n", "进口方", "引用点", "函数", "类型", "符号")
	for i, r := range rows {
		if i >= topN {
			break
		}
		fmt.Printf("%-6d %-8d %-6d %-8s %s  (%s:%d)\n", r.importers, r.mentions, r.funcs, r.decl.Kind, r.key, r.decl.File, r.decl.Line)
	}
}
