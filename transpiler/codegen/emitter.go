package codegen

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/gopress/gopress/transpiler/analyze"
	"github.com/gopress/gopress/transpiler/astbridge"
	"github.com/gopress/gopress/transpiler/report"
)

// TranspileOptEnabled reports whether Plan 02 static type/escape/devirtualization optimizations are enabled.
// Controlled by `GOPRESS_TRANSPILE_OPT` (default enabled; set `GOPRESS_TRANSPILE_OPT=0` for A/B diff & benchmarking).
func TranspileOptEnabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("GOPRESS_TRANSPILE_OPT")))
	return v != "0" && v != "false" && v != "off"
}

// scope tracks PHP function-level variable declarations, global refs, static types, and current class context.
type scope struct {
	locals       map[string]bool
	params       map[string]bool
	globals      map[string]bool
	statics      map[string]bool
	refs         map[string]bool
	mutatedArr   map[string]bool
	unsafeVars   map[string]bool
	nonEscMaps   map[string]bool
	typeEnv      *analyze.TypeEnv
	unsafeScope  bool
	temps        []string
	loopLabels   []string
	gotoTargets  map[string]string // PHP goto label -> JS jump stmt ("break __php_goto_..." or "continue __php_goto_...")
	inClass      string
	parentCls    string
	inFunction   string
	inMethod     string
	isStatic     bool
	inTrait      bool
	inClosure    bool
	isGenerator  bool
	byRef        bool
	usesFuncArgs bool
	hasExtract   bool
	isTopLevel   bool
}

func newScope() *scope {
	return &scope{
		locals:     make(map[string]bool),
		params:     make(map[string]bool),
		globals:    make(map[string]bool),
		statics:    make(map[string]bool),
		refs:       make(map[string]bool),
		mutatedArr: make(map[string]bool),
	}
}

var arrayMutatingBuiltins = map[string]bool{
	"sort": true, "rsort": true, "asort": true, "arsort": true, "ksort": true, "krsort": true,
	"usort": true, "uasort": true, "uksort": true, "natsort": true, "natcasesort": true,
	"shuffle": true, "array_push": true, "array_pop": true, "array_shift": true,
	"array_unshift": true, "array_splice": true, "array_walk": true, "array_walk_recursive": true,
	"array_multisort": true,
}

func rootArrayVarName(n astbridge.Node) string {
	cur := n
	for cur != nil && cur.Type() == "Expr_ArrayDimFetch" {
		cur = asNode(cur["var"])
	}
	if cur != nil && cur.Type() == "Expr_Variable" {
		if name, ok := cur["name"].(string); ok && name != "" && name != "this" && !isSuperglobal(name) {
			return name
		}
	}
	return ""
}

// collectMutatedArrayVars pre-scans a scope's AST (without entering nested functions/closures/classes)
// for local variables whose array contents are mutated in place (e.g. $a[$k] = ..., unset($a[$k]), sort($a)),
// so PHP copy-by-value array semantics are preserved cleanly without cloning read-only arrays.
func collectMutatedArrayVars(stmts []astbridge.Node, sc *scope) {
	var walk func(n astbridge.Node)
	walk = func(n astbridge.Node) {
		if n == nil {
			return
		}
		t := n.Type()
		if t == "Stmt_Function" || t == "Stmt_Class" || t == "Stmt_ClassMethod" || t == "Expr_Closure" || t == "Expr_ArrowFunction" {
			return
		}
		switch {
		case t == "Expr_Assign" || t == "Expr_AssignRef" || strings.HasPrefix(t, "Expr_AssignOp_") ||
			t == "Expr_PreInc" || t == "Expr_PostInc" || t == "Expr_PreDec" || t == "Expr_PostDec":
			if lhs := asNode(n["var"]); lhs != nil && lhs.Type() == "Expr_ArrayDimFetch" {
				if name := rootArrayVarName(lhs); name != "" {
					sc.mutatedArr[name] = true
				}
			}
		case t == "Stmt_Unset":
			for _, uv := range asNodeSlice(n["vars"]) {
				if uv != nil && uv.Type() == "Expr_ArrayDimFetch" {
					if name := rootArrayVarName(uv); name != "" {
						sc.mutatedArr[name] = true
					}
				}
			}
		case t == "Expr_FuncCall":
			if nameNode := asNode(n["name"]); nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
				fn := strings.ToLower(strings.TrimLeft(extractName(nameNode), `\`))
				if arrayMutatingBuiltins[fn] {
					if args := asNodeSlice(n["args"]); len(args) > 0 {
						if v := asNode(args[0]["value"]); v != nil {
							if name := rootArrayVarName(v); name != "" {
								sc.mutatedArr[name] = true
							}
						}
					}
				}
			}
		}
		for _, v := range n {
			switch x := v.(type) {
			case astbridge.Node:
				walk(x)
			case map[string]any:
				walk(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := asNode(item); child != nil {
						walk(child)
					}
				}
			}
		}
	}
	for _, st := range stmts {
		walk(st)
	}
}

// collectRefVars pre-scans a scope's AST (without entering nested functions/closures/classes)
// for local variables bound via `$x = &$rhs` so all reads and writes in the scope use `.value`.
func collectRefVars(stmts []astbridge.Node, sc *scope) {
	var walk func(n astbridge.Node)
	walk = func(n astbridge.Node) {
		if n == nil {
			return
		}
		t := n.Type()
		if t == "Stmt_Function" || t == "Stmt_Class" || t == "Stmt_ClassMethod" || t == "Expr_Closure" || t == "Expr_ArrowFunction" {
			return
		}
		if t == "Stmt_Global" {
			for _, gv := range asNodeSlice(n["vars"]) {
				if name, ok := gv["name"].(string); ok && name != "" && name != "this" && !isSuperglobal(name) && sc.params[name] {
					sc.globals[name] = true
				}
			}
		}
		if t == "Expr_AssignRef" {
			if lhs := asNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
				if name, ok := lhs["name"].(string); ok && name != "" && name != "this" && !isSuperglobal(name) && !sc.params[name] {
					sc.refs[name] = true
				}
			}
		}
		for _, v := range n {
			switch x := v.(type) {
			case astbridge.Node:
				walk(x)
			case map[string]any:
				walk(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := asNode(item); child != nil {
						walk(child)
					}
				}
			}
		}
	}
	for _, st := range stmts {
		walk(st)
	}
}

// detectUsesFuncArgs checks if a function/method/closure body calls func_get_args(), func_num_args(), or func_get_arg().
func detectUsesFuncArgs(stmts []astbridge.Node) bool {
	found := false
	var walk func(n astbridge.Node)
	walk = func(n astbridge.Node) {
		if n == nil || found {
			return
		}
		t := n.Type()
		if t == "Stmt_Function" || t == "Stmt_Class" || t == "Stmt_ClassMethod" || t == "Expr_Closure" || t == "Expr_ArrowFunction" {
			return
		}
		if t == "Expr_FuncCall" {
			if nameNode := asNode(n["name"]); nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
				fn := strings.ToLower(strings.TrimLeft(extractName(nameNode), `\`))
				if fn == "func_get_args" || fn == "func_num_args" || fn == "func_get_arg" {
					found = true
					return
				}
			}
		}
		for _, v := range n {
			switch x := v.(type) {
			case astbridge.Node:
				walk(x)
			case map[string]any:
				walk(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := asNode(item); child != nil {
						walk(child)
					}
				}
			}
		}
	}
	for _, st := range stmts {
		walk(st)
	}
	return found
}

// hasMultiLevelJump returns true if stmts contains any break/continue with level > 1 (without crossing function boundaries).
func hasMultiLevelJump(stmts []astbridge.Node) bool {
	found := false
	var walk func(n astbridge.Node)
	walk = func(n astbridge.Node) {
		if n == nil || found {
			return
		}
		t := n.Type()
		if t == "Stmt_Function" || t == "Stmt_Class" || t == "Stmt_ClassMethod" || t == "Expr_Closure" || t == "Expr_ArrowFunction" {
			return
		}
		if t == "Stmt_Break" || t == "Stmt_Continue" {
			if numNode := asNode(n["num"]); numNode != nil {
				if asInt(numNode["value"]) > 1 {
					found = true
					return
				}
			}
		}
		for _, v := range n {
			switch x := v.(type) {
			case astbridge.Node:
				walk(x)
			case map[string]any:
				walk(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := asNode(item); child != nil {
						walk(child)
					}
				}
			}
		}
	}
	for _, st := range stmts {
		walk(st)
	}
	return found
}

// Emitter translates a parsed nikic/PHP-Parser v5 FileAST into clean, SliceVM-compatible TypeScript.
type Emitter struct {
	vfsPath         string
	rtImport        string
	buf             strings.Builder
	indent          int
	scopes          []*scope
	curNamespace    string
	fileRep         report.FileReport
	seenCalls       map[string]bool
	seenUnsup       map[string]bool
	seenBlocked     map[string]bool
	tmpCounter      int
	byRefKnown      bool
	byRefFns        map[string]bool
	byRefMethods    map[string]bool
	modIdx          *analyze.ModuleIndex
	optEnabled      bool
	classCache      map[string]string
	classCacheOrder []string
}

// phpBuiltinByRefFns lists every PHP & WordPress core function that accepts any pass-by-reference argument.
var phpBuiltinByRefFns = map[string]bool{
	"sort": true, "rsort": true, "asort": true, "arsort": true, "ksort": true, "krsort": true,
	"usort": true, "uasort": true, "uksort": true, "natsort": true, "natcasesort": true,
	"shuffle": true, "array_push": true, "array_pop": true, "array_shift": true,
	"array_unshift": true, "array_splice": true, "array_walk": true, "array_walk_recursive": true,
	"array_multisort": true, "next": true, "prev": true, "reset": true, "end": true,
	"current": true, "key": true, "each": true,
	"preg_match": true, "preg_match_all": true, "preg_replace": true, "preg_replace_callback": true,
	"preg_replace_callback_array": true, "preg_filter": true,
	"str_replace": true, "str_ireplace": true, "parse_str": true, "mb_parse_str": true,
	"wp_parse_str": true, "similar_text": true, "exec": true, "system": true, "passthru": true,
	"fsockopen": true, "pfsockopen": true, "stream_select": true, "socket_select": true,
	"openssl_sign": true, "openssl_encrypt": true, "openssl_decrypt": true,
	"xml_parse_into_struct": true, "extract": true,
}

// CollectByRefTargets scans all AST files in a plugin/theme module and returns the exact sets of
// lowercase function names and method names that declare at least one pass-by-reference parameter.
func CollectByRefTargets(files []astbridge.FileAST) (fns map[string]bool, methods map[string]bool) {
	fns = make(map[string]bool, len(phpBuiltinByRefFns)+16)
	for k := range phpBuiltinByRefFns {
		fns[k] = true
	}
	methods = make(map[string]bool, 16)
	hasRefParam := func(params []astbridge.Node) bool {
		for _, p := range params {
			if p != nil && asBool(p["byRef"]) {
				return true
			}
		}
		return false
	}
	var walk func(n astbridge.Node)
	walk = func(n astbridge.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "Stmt_Function":
			if hasRefParam(asNodeSlice(n["params"])) {
				if nm := strings.ToLower(extractName(n["name"])); nm != "" {
					fns[nm] = true
				}
			}
		case "Stmt_ClassMethod":
			if hasRefParam(asNodeSlice(n["params"])) {
				if nm := strings.ToLower(extractName(n["name"])); nm != "" {
					methods[nm] = true
				}
			}
		}
		for _, v := range n {
			switch x := v.(type) {
			case astbridge.Node:
				walk(x)
			case map[string]any:
				walk(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := asNode(item); child != nil {
						walk(child)
					}
				}
			}
		}
	}
	for _, f := range files {
		for _, st := range f.Stmts {
			walk(st)
		}
	}
	return fns, methods
}

func (e *Emitter) fnMayBeByRef(lowFn string) bool {
	if pureValueBuiltins[lowFn] {
		return false
	}
	if !e.byRefKnown {
		return true
	}
	// Strip namespace prefix if present (e.g. "ns\foo" -> "foo")
	if idx := strings.LastIndexByte(lowFn, '\\'); idx >= 0 {
		if e.byRefFns[lowFn[idx+1:]] {
			return true
		}
	}
	return e.byRefFns[lowFn]
}

func (e *Emitter) methodMayBeByRef(nameNode any) bool {
	if !e.byRefKnown {
		return true
	}
	// Dynamic method name ($obj->$m($a)) could invoke any method — stay conservative
	if n := asNode(nameNode); n != nil && n.Type() != "Identifier" {
		return true
	}
	low := strings.ToLower(extractName(nameNode))
	if low == "" {
		return true
	}
	return e.byRefMethods[low]
}

// RuntimeImportLine returns the canonical @gopress/php-rt import header used by emitted TS modules and chunks.
func RuntimeImportLine(rtImport string) string {
	return fmt.Sprintf("import { PhpArray, PhpContext, PhpExitSignal, PhpGenerator, Ref, SlotRef, VarRef, arrGetStr, arrIssetStr, arrSetStr, arrSetStrFresh, deref, isRef, phpAdd, phpArrKV, phpArrayIsset, phpArrayUnset, phpBool, phpCastObject, phpClassOf, phpClone, phpConcat, phpCount, phpEmpty, phpEq, phpFloat, phpGet, phpInt, phpIsArray, phpIsBool, phpIsInt, phpIsNull, phpIsObject, phpIsString, phpIsset, phpIterKV, phpIterVals, phpKeyExists, phpList, phpMarkByRef, phpMethod, phpMethodFn, phpMethodHasByRef, phpNum, phpObj, phpParentCall, phpPropEnsureArr, phpPropGet, phpPropIsset, phpPropSet, phpPropUnset, phpSet, phpSet2, phpSet3, phpSetPath, phpSetPropOwn, phpSetPropScalar, phpStr, phpStrictEq, phpVal } from %s;\n", jsStr(rtImport))
}

// EmitModuleStmt transpiles a single FileAST into a standalone `$ctx.registerModule(...)` statement
// suitable for merging many PHP files into a single chunked TypeScript module (eliminating per-file
// SliceVM BOACAS_PRECOMP overhead for 5x-10x smaller .cas bundles and faster cold boots).
func EmitModuleStmt(file astbridge.FileAST, vfsPath string) (string, report.FileReport) {
	return EmitModuleStmtWithByRef(file, vfsPath, nil, nil)
}

// EmitModuleBodyJS transpiles a single FileAST into a pure ES2022 JS function body
// (compatible with both static TS chunks AND on-demand lazy compilation via `new Function`).
func EmitModuleBodyJS(file astbridge.FileAST, vfsPath string, byRefFns, byRefMethods map[string]bool) (string, report.FileReport) {
	var modIdx *analyze.ModuleIndex
	if TranspileOptEnabled() {
		modIdx = analyze.BuildModuleIndex([]astbridge.FileAST{file})
	}
	return EmitModuleBodyJSWithIndex(file, vfsPath, byRefFns, byRefMethods, modIdx)
}

// EmitModuleBodyJSWithIndex behaves like EmitModuleBodyJS using a prebuilt whole-module ClassInfo
// graph for cross-file method/property devirtualization and static type/escape inference.
func EmitModuleBodyJSWithIndex(file astbridge.FileAST, vfsPath string, byRefFns, byRefMethods map[string]bool, modIdx *analyze.ModuleIndex) (string, report.FileReport) {
	opt := TranspileOptEnabled()
	if !opt {
		modIdx = nil
	}
	e := &Emitter{
		vfsPath:      vfsPath,
		seenCalls:    make(map[string]bool),
		seenUnsup:    make(map[string]bool),
		seenBlocked:  make(map[string]bool),
		byRefKnown:   byRefFns != nil && byRefMethods != nil,
		byRefFns:     byRefFns,
		byRefMethods: byRefMethods,
		modIdx:       modIdx,
		optEnabled:   opt,
		classCache:   make(map[string]string),
		fileRep: report.FileReport{
			Path:        vfsPath,
			ParseErrors: file.Errors,
		},
	}

	if len(file.Errors) > 0 {
		body := "return null;\n"
		e.fileRep.EmittedBytes = len(body)
		return body, e.fileRep
	}

	topSc := newScope()
	topSc.isTopLevel = true
	collectRefVars(file.Stmts, topSc)
	collectMutatedArrayVars(file.Stmts, topSc)
	e.pushScope(topSc)
	bodyBuf := e.captureStmts(file.Stmts)
	topScope := e.popScope()

	var out strings.Builder
	if len(e.classCacheOrder) > 0 {
		out.WriteString("    let ")
		for i, v := range e.classCacheOrder {
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(v)
			out.WriteString(" = null")
		}
		out.WriteString(";\n")
	}
	e.writeHoistedVars(&out, topScope, 2)
	out.WriteString(bodyBuf)

	body := out.String()
	e.fileRep.EmittedBytes = len(body)
	return body, e.fileRep
}

// EmitModuleStmtWithByRef behaves like EmitModuleStmt but uses whole-module by-ref analysis to
// eliminate redundant IIFE + VarRef wrappers on the ~99% of calls that never take reference params.
func EmitModuleStmtWithByRef(file astbridge.FileAST, vfsPath string, byRefFns, byRefMethods map[string]bool) (string, report.FileReport) {
	body, rep := EmitModuleBodyJS(file, vfsPath, byRefFns, byRefMethods)
	if len(file.Errors) > 0 {
		stmt := fmt.Sprintf("  $ctx.registerModule(%s, () => null);\n", jsStr(vfsPath))
		rep.EmittedBytes = len(stmt)
		return stmt, rep
	}
	var out strings.Builder
	fmt.Fprintf(&out, "  $ctx.registerModule(%s, ($ctx, __FILE__, __DIR__, __inc) => {\n", jsStr(vfsPath))
	out.WriteString(body)
	out.WriteString("  });\n")

	stmt := out.String()
	rep.EmittedBytes = len(stmt)
	return stmt, rep
}

// EmitFile transpiles a single FileAST into a self-contained TypeScript module string plus a FileReport.
func EmitFile(file astbridge.FileAST, vfsPath, rtImport string) (string, report.FileReport) {
	stmt, rep := EmitModuleStmt(file, vfsPath)
	var out strings.Builder
	fmt.Fprintf(&out, "/* Auto-generated by GoPress Transpiler from %s */\n", vfsPath)
	out.WriteString(RuntimeImportLine(rtImport))
	out.WriteString("\nexport function register($ctx: PhpContext): void {\n")
	out.WriteString(stmt)
	out.WriteString("}\n")
	code := out.String()
	rep.EmittedBytes = len(code)
	return code, rep
}

func (e *Emitter) curScope() *scope {
	return e.scopes[len(e.scopes)-1]
}

func (e *Emitter) inTraitScope() bool {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		if e.scopes[i].inTrait {
			return true
		}
		if e.scopes[i].inClass != "" {
			return false
		}
	}
	return false
}

func (e *Emitter) pushScope(s *scope) {
	e.scopes = append(e.scopes, s)
}

func (e *Emitter) popScope() *scope {
	s := e.scopes[len(e.scopes)-1]
	e.scopes = e.scopes[:len(e.scopes)-1]
	return s
}

func (e *Emitter) nextTmp(prefix string) string {
	e.tmpCounter++
	return fmt.Sprintf("__%s_%d", prefix, e.tmpCounter)
}

func (e *Emitter) allocScopeTemp(prefix string) string {
	name := e.nextTmp(prefix)
	sc := e.curScope()
	sc.temps = append(sc.temps, name)
	return name
}

func (e *Emitter) cachedClassRef(raw string) (string, string) {
	if e.classCache == nil {
		e.classCache = make(map[string]string)
	}
	low := strings.ToLower(raw)
	v, ok := e.classCache[low]
	if !ok {
		v = fmt.Sprintf("__cc_%d", len(e.classCacheOrder))
		e.classCache[low] = v
		e.classCacheOrder = append(e.classCacheOrder, v)
	}
	return v, fmt.Sprintf("(%s || (%s = $ctx.getClass(%s)))", v, v, jsStr(raw))
}

func (e *Emitter) captureStmts(stmts []astbridge.Node) string {
	savedBuf := e.buf
	savedIndent := e.indent
	e.buf = strings.Builder{}
	e.indent = 2
	// Parameters that are conditionally rebound via `global $param;` inside the body start as a local
	// Ref wrapping the argument value so both pre-global and post-global accesses use `.value` uniformly.
	sc := e.curScope()
	if len(sc.globals) > 0 && len(sc.params) > 0 {
		var gp []string
		for k := range sc.globals {
			if sc.params[k] {
				gp = append(gp, k)
			}
		}
		sort.Strings(gp)
		for _, k := range gp {
			id := phpVarIdent(k)
			e.line("%s = isRef(%s) ? %s : new Ref(%s);", id, id, id, id)
		}
	}
	for _, st := range stmts {
		e.emitStmt(st)
	}
	res := e.buf.String()
	e.buf = savedBuf
	e.indent = savedIndent
	return res
}

func (e *Emitter) writeHoistedVars(dst *strings.Builder, s *scope, indentLevel int) {
	pad := strings.Repeat("  ", indentLevel)
	if len(s.temps) > 0 {
		fmt.Fprintf(dst, "%slet %s;\n", pad, strings.Join(s.temps, ", "))
	}
	if len(s.globals) > 0 {
		gNames := make([]string, 0, len(s.globals))
		for k := range s.globals {
			if !s.params[k] {
				gNames = append(gNames, k)
			}
		}
		sort.Strings(gNames)
		for _, n := range gNames {
			fmt.Fprintf(dst, "%sconst %s = $ctx.globalRef(%s);\n", pad, phpVarIdent(n), jsStr(n))
		}
	}
	if len(s.statics) > 0 {
		sNames := make([]string, 0, len(s.statics))
		for k := range s.statics {
			if !s.globals[k] && !s.params[k] {
				sNames = append(sNames, k)
			}
		}
		sort.Strings(sNames)
		for _, n := range sNames {
			key := fmt.Sprintf("__static_%s_%s_%s", e.vfsPath, s.inFunction+s.inMethod, n)
			fmt.Fprintf(dst, "%sconst %s = $ctx.globalRef(%s);\n", pad, phpVarIdent(n), jsStr(key))
		}
	}
	if s.hasExtract {
		fmt.Fprintf(dst, "%sconst __ext = {};\n", pad)
	}
	if len(s.refs) > 0 {
		rNames := make([]string, 0, len(s.refs))
		for k := range s.refs {
			if !s.globals[k] && !s.statics[k] && !s.params[k] {
				rNames = append(rNames, k)
			}
		}
		sort.Strings(rNames)
		for _, n := range rNames {
			if s.isTopLevel {
				fmt.Fprintf(dst, "%slet %s = new Ref(__inc?.[%s] ?? null);\n", pad, phpVarIdent(n), jsStr(n))
			} else {
				fmt.Fprintf(dst, "%slet %s = new Ref(null);\n", pad, phpVarIdent(n))
			}
		}
	}
	if len(s.locals) == 0 {
		return
	}
	names := make([]string, 0, len(s.locals))
	for k := range s.locals {
		if !s.params[k] && !s.globals[k] && !s.statics[k] && !s.refs[k] && !isSuperglobal(k) && k != "this" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		if s.isTopLevel {
			fmt.Fprintf(dst, "%slet %s = __inc?.[%s] ?? null;\n", pad, phpVarIdent(n), jsStr(n))
		} else {
			fmt.Fprintf(dst, "%slet %s = null;\n", pad, phpVarIdent(n))
		}
	}
}

func (e *Emitter) emitIncludeScope(s *scope) string {
	var parts []string
	if s.isTopLevel {
		parts = append(parts, "...(__inc ?? {})")
	}
	seen := make(map[string]bool)
	addVar := func(name, expr string) {
		if seen[name] || name == "this" || isSuperglobal(name) {
			return
		}
		seen[name] = true
		parts = append(parts, fmt.Sprintf("%s: %s", jsStr(name), expr))
	}
	collect := func(m map[string]bool, derefRef bool) {
		if len(m) == 0 {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ident := phpVarIdent(k)
			if derefRef {
				addVar(k, ident+".value")
			} else {
				addVar(k, ident)
			}
		}
	}
	collect(s.refs, true)
	collect(s.globals, true)
	collect(s.statics, true)
	collect(s.params, false)
	collect(s.locals, false)
	if s.hasExtract {
		parts = append(parts, "...__ext")
	}
	if len(parts) == 0 {
		return "undefined"
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func (e *Emitter) line(format string, args ...any) {
	e.buf.WriteString(strings.Repeat("  ", e.indent))
	if len(args) > 0 {
		fmt.Fprintf(&e.buf, format, args...)
	} else {
		e.buf.WriteString(format)
	}
	e.buf.WriteByte('\n')
}

func (e *Emitter) recordCall(name string) {
	low := strings.ToLower(name)
	if !e.seenCalls[low] {
		e.seenCalls[low] = true
		e.fileRep.CallsObserved = append(e.fileRep.CallsObserved, low)
	}
}

func (e *Emitter) recordUnsupported(nodeType string) {
	if !e.seenUnsup[nodeType] {
		e.seenUnsup[nodeType] = true
		e.fileRep.UnsupportedNodes = append(e.fileRep.UnsupportedNodes, nodeType)
	}
}

func (e *Emitter) recordSecurityBlocked(nodeType string) {
	if !e.seenBlocked[nodeType] {
		e.seenBlocked[nodeType] = true
		e.fileRep.SecurityBlockedNodes = append(e.fileRep.SecurityBlockedNodes, nodeType)
	}
}

// --- AST JSON helpers ---

func asNode(v any) astbridge.Node {
	if v == nil {
		return nil
	}
	switch m := v.(type) {
	case astbridge.Node:
		return m
	case map[string]any:
		return astbridge.Node(m)
	default:
		return nil
	}
}

func asNodeSlice(v any) []astbridge.Node {
	raw, ok := v.([]any)
	if !ok {
		if direct, ok2 := v.([]astbridge.Node); ok2 {
			return direct
		}
		return nil
	}
	out := make([]astbridge.Node, 0, len(raw))
	for _, item := range raw {
		if n := asNode(item); n != nil {
			out = append(out, n)
		}
	}
	return out
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	default:
		return 0
	}
}

// extractName handles nikic Name, Name_FullyQualified, Identifier, and raw string nodes.
func extractName(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	n := asNode(v)
	if n == nil {
		return ""
	}
	if nameStr, ok := n["name"].(string); ok {
		return nameStr
	}
	if parts, ok := n["parts"].([]any); ok {
		ps := make([]string, 0, len(parts))
		for _, p := range parts {
			ps = append(ps, asString(p))
		}
		return strings.Join(ps, `\`)
	}
	return ""
}

// phpVarIdent produces a guaranteed-valid JS/TS identifier for any PHP variable name.
func phpVarIdent(name string) string {
	var b strings.Builder
	b.WriteString("$_")
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// phpClassIdent produces a guaranteed-valid JS/TS class identifier for a possibly namespaced PHP class.
func phpClassIdent(name string) string {
	clean := strings.TrimLeft(name, `\`)
	var b strings.Builder
	b.WriteString("__cls_")
	for _, r := range clean {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// jsStr encodes any Go string into a 100% valid JS/TS string literal (handling \u2028/\u2029 too).
func jsStr(s string) string {
	b, _ := json.Marshal(s)
	out := string(b)
	out = strings.ReplaceAll(out, "\u2028", `\u2028`)
	out = strings.ReplaceAll(out, "\u2029", `\u2029`)
	return out
}

func isSuperglobal(name string) bool {
	switch name {
	case "_GET", "_POST", "_COOKIE", "_SERVER", "_REQUEST", "_FILES", "_ENV", "_SESSION", "GLOBALS":
		return true
	}
	return false
}
