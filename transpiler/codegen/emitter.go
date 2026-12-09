package codegen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
	"github.com/gopress/gopress/transpiler/report"
)

// scope tracks PHP function-level variable declarations, global refs, and current class context.
type scope struct {
	locals       map[string]bool
	params       map[string]bool
	globals      map[string]bool
	statics      map[string]bool
	refs         map[string]bool
	mutatedArr   map[string]bool
	loopLabels   []string
	inClass      string
	parentCls    string
	inFunction   string
	inMethod     string
	isStatic     bool
	inTrait      bool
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
	vfsPath      string
	rtImport     string
	buf          strings.Builder
	indent       int
	scopes       []*scope
	curNamespace string
	fileRep      report.FileReport
	seenCalls    map[string]bool
	seenUnsup    map[string]bool
	tmpCounter   int
}

// EmitFile transpiles a single FileAST into a self-contained TypeScript module string plus a FileReport.
func EmitFile(file astbridge.FileAST, vfsPath, rtImport string) (string, report.FileReport) {
	e := &Emitter{
		vfsPath:   vfsPath,
		rtImport:  rtImport,
		seenCalls: make(map[string]bool),
		seenUnsup: make(map[string]bool),
		fileRep: report.FileReport{
			Path:        vfsPath,
			ParseErrors: file.Errors,
		},
	}

	if len(file.Errors) > 0 {
		out := fmt.Sprintf(
			"import { PhpContext } from %s;\nexport function register($ctx: PhpContext): void {\n  $ctx.registerModule(%s, () => null);\n}\n",
			jsStr(rtImport), jsStr(vfsPath),
		)
		e.fileRep.EmittedBytes = len(out)
		return out, e.fileRep
	}

	// Emit body into temporary buffer first so we can hoist function-scoped PHP local declarations cleanly.
	topSc := newScope()
	topSc.isTopLevel = true
	collectRefVars(file.Stmts, topSc)
	collectMutatedArrayVars(file.Stmts, topSc)
	e.pushScope(topSc)
	bodyBuf := e.captureStmts(file.Stmts)
	topScope := e.popScope()

	var out strings.Builder
	fmt.Fprintf(&out, "/* Auto-generated by GoPress Transpiler from %s */\n", vfsPath)
	fmt.Fprintf(&out, "import { PhpArray, PhpContext, PhpExitSignal, PhpGenerator, Ref, SlotRef, VarRef, deref, isRef, phpAdd, phpArrayIsset, phpArrayUnset, phpBool, phpClassOf, phpClone, phpConcat, phpEmpty, phpEq, phpFloat, phpGet, phpInt, phpIsset, phpMarkByRef, phpMethod, phpMethodHasByRef, phpNum, phpParentCall, phpPropEnsureArr, phpPropGet, phpPropIsset, phpPropSet, phpPropUnset, phpSet, phpSetPath, phpStr, phpVal } from %s;\n\n", jsStr(rtImport))
	out.WriteString("export function register($ctx: PhpContext): void {\n")
	fmt.Fprintf(&out, "  $ctx.registerModule(%s, ($ctx: PhpContext, __FILE__: string, __DIR__: string, __inc?: Record<string, any>): any => {\n", jsStr(vfsPath))
	e.writeHoistedVars(&out, topScope, 2)
	out.WriteString(bodyBuf)
	out.WriteString("  });\n")
	out.WriteString("}\n")

	code := out.String()
	e.fileRep.EmittedBytes = len(code)
	return code, e.fileRep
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

func (e *Emitter) captureStmts(stmts []astbridge.Node) string {
	savedBuf := e.buf
	savedIndent := e.indent
	e.buf = strings.Builder{}
	e.indent = 2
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
		fmt.Fprintf(dst, "%sconst __ext: Record<string, any> = {};\n", pad)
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
				fmt.Fprintf(dst, "%slet %s: any = new Ref(__inc?.[%s] ?? null);\n", pad, phpVarIdent(n), jsStr(n))
			} else {
				fmt.Fprintf(dst, "%slet %s: any = new Ref(null);\n", pad, phpVarIdent(n))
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
			fmt.Fprintf(dst, "%slet %s: any = __inc?.[%s] ?? null;\n", pad, phpVarIdent(n), jsStr(n))
		} else {
			fmt.Fprintf(dst, "%slet %s: any = null;\n", pad, phpVarIdent(n))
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
