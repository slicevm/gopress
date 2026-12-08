package codegen

import (
	"fmt"
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func (e *Emitter) emitStmt(n astbridge.Node) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "Stmt_InlineHTML":
		val := asString(n["value"])
		if val != "" {
			e.line("$ctx.echo(%s);", jsStr(val))
		}

	case "Stmt_Echo":
		exprs := asNodeSlice(n["exprs"])
		parts := make([]string, 0, len(exprs))
		for _, ex := range exprs {
			parts = append(parts, e.emitExpr(ex))
		}
		if len(parts) > 0 {
			e.line("$ctx.echo(%s);", strings.Join(parts, ", "))
		}

	case "Stmt_Expression":
		expr := asNode(n["expr"])
		if expr != nil {
			e.line("%s;", e.emitExpr(expr))
		}

	case "Stmt_Return":
		expr := asNode(n["expr"])
		if e.curScope().isGenerator {
			if expr == nil {
				e.line("return;")
			} else {
				e.line("return %s;", e.emitExpr(expr))
			}
		} else if expr == nil {
			e.line("return null;")
		} else if e.curScope().byRef {
			e.line("return %s;", e.emitRefExpr(expr))
		} else {
			e.line("return %s;", e.emitExpr(expr))
		}

	case "Stmt_If":
		e.emitIf(n)

	case "Stmt_While":
		cond := e.emitExpr(asNode(n["cond"]))
		e.line("while (phpBool(%s)) {", cond)
		e.indent++
		e.emitStmtList(asNodeSlice(n["stmts"]))
		e.indent--
		e.line("}")

	case "Stmt_Do":
		e.line("do {")
		e.indent++
		e.emitStmtList(asNodeSlice(n["stmts"]))
		e.indent--
		cond := e.emitExpr(asNode(n["cond"]))
		e.line("} while (phpBool(%s));", cond)

	case "Stmt_For":
		e.emitFor(n)

	case "Stmt_Foreach":
		e.emitForeach(n)

	case "Stmt_Switch":
		e.emitSwitch(n)

	case "Stmt_Break":
		e.line("break;")

	case "Stmt_Continue":
		e.line("continue;")

	case "Stmt_TryCatch":
		e.emitTryCatch(n)

	case "Stmt_Throw":
		e.line("throw %s;", e.emitExpr(asNode(n["expr"])))

	case "Stmt_Function":
		e.emitFunction(n)

	case "Stmt_Class":
		e.emitClass(n)

	case "Stmt_Trait":
		e.emitTrait(n)

	case "Stmt_Interface":
		name := e.resolveDeclName(n)
		if name != "" {
			e.line("$ctx.defineClass(%s, class {});", jsStr(name))
		}

	case "Stmt_Enum":
		e.emitEnum(n)

	case "Stmt_Global":
		vars := asNodeSlice(n["vars"])
		sc := e.curScope()
		for _, v := range vars {
			if name, ok := v["name"].(string); ok && name != "" {
				// Hoisted once at scope top in writeHoistedVars to prevent duplicate const declarations
				sc.globals[name] = true
			}
		}

	case "Stmt_Static":
		vars := asNodeSlice(n["vars"])
		sc := e.curScope()
		for _, sv := range vars {
			vNode := asNode(sv["var"])
			name := asString(vNode["name"])
			if name == "" {
				continue
			}
			sc.statics[name] = true
			defExpr := "null"
			if def := asNode(sv["default"]); def != nil {
				defExpr = e.emitExpr(def)
			}
			e.line("if (%s.value === null) { %s.value = %s; }", phpVarIdent(name), phpVarIdent(name), defExpr)
		}

	case "Stmt_Const":
		for _, c := range asNodeSlice(n["consts"]) {
			cname := e.resolveDeclName(c)
			val := e.emitExpr(asNode(c["value"]))
			e.line("$ctx.constants.set(%s, %s);", jsStr(cname), val)
		}

	case "Stmt_Namespace":
		prevNS := e.curNamespace
		e.curNamespace = strings.TrimLeft(extractName(n["name"]), `\`)
		e.emitStmtList(asNodeSlice(n["stmts"]))
		e.curNamespace = prevNS

	case "Stmt_Block":
		e.emitStmtList(asNodeSlice(n["stmts"]))

	case "Stmt_Use", "Stmt_GroupUse", "Stmt_Nop", "Stmt_Label", "Stmt_HaltCompiler":
		// Names already resolved by nikic NameResolver; no runtime code needed.

	case "Stmt_Declare":
		if stmts := asNodeSlice(n["stmts"]); len(stmts) > 0 {
			e.emitStmtList(stmts)
		}

	case "Stmt_Unset":
		for _, v := range asNodeSlice(n["vars"]) {
			e.emitUnsetVar(v)
		}

	default:
		e.recordUnsupported(n.Type())
		e.line("/* unsupported stmt: %s */", n.Type())
	}
}

func (e *Emitter) emitStmtList(stmts []astbridge.Node) {
	for _, s := range stmts {
		e.emitStmt(s)
	}
}

func (e *Emitter) emitIf(n astbridge.Node) {
	cond := e.emitExpr(asNode(n["cond"]))
	e.line("if (phpBool(%s)) {", cond)
	e.indent++
	e.emitStmtList(asNodeSlice(n["stmts"]))
	e.indent--

	for _, ei := range asNodeSlice(n["elseifs"]) {
		ec := e.emitExpr(asNode(ei["cond"]))
		e.line("} else if (phpBool(%s)) {", ec)
		e.indent++
		e.emitStmtList(asNodeSlice(ei["stmts"]))
		e.indent--
	}

	if el := asNode(n["else"]); el != nil {
		e.line("} else {")
		e.indent++
		e.emitStmtList(asNodeSlice(el["stmts"]))
		e.indent--
	}
	e.line("}")
}

func (e *Emitter) emitFor(n astbridge.Node) {
	initParts := e.emitExprList(asNodeSlice(n["init"]))
	condNodes := asNodeSlice(n["cond"])
	loopParts := e.emitExprList(asNodeSlice(n["loop"]))

	condStr := "true"
	if len(condNodes) > 0 {
		condExprs := e.emitExprList(condNodes)
		condStr = fmt.Sprintf("phpBool((%s))", strings.Join(condExprs, ", "))
	}
	e.line("for (%s; %s; %s) {", strings.Join(initParts, ", "), condStr, strings.Join(loopParts, ", "))
	e.indent++
	e.emitStmtList(asNodeSlice(n["stmts"]))
	e.indent--
	e.line("}")
}

func (e *Emitter) emitForeach(n astbridge.Node) {
	iterNode := asNode(n["expr"])
	iterExpr := e.emitExpr(iterNode)
	keyVar := asNode(n["keyVar"])
	valVar := asNode(n["valueVar"])
	byRef := asBool(n["byRef"])

	tmpRaw := e.nextTmp("raw")
	tmpIter := e.nextTmp("iter")
	tmpK := e.nextTmp("k")
	tmpV := e.nextTmp("v")

	e.line("const %s = deref(%s);", tmpRaw, iterExpr)
	e.line("const %s = PhpArray.from(%s);", tmpIter, tmpRaw)
	e.line("for (const [%s, %s] of %s.entries()) {", tmpK, tmpV, tmpIter)
	e.indent++
	if keyVar != nil {
		e.emitAssignStmt(keyVar, tmpK)
	}
	if valVar != nil {
		e.emitAssignStmt(valVar, tmpV)
	}
	e.emitStmtList(asNodeSlice(n["stmts"]))
	if byRef && valVar != nil {
		e.line("if (%s instanceof PhpArray) { %s.set(%s, %s); }", tmpRaw, tmpRaw, tmpK, e.emitExpr(valVar))
	}
	e.indent--
	e.line("}")
}

func (e *Emitter) emitSwitch(n astbridge.Node) {
	tmp := e.nextTmp("sw")
	e.line("const %s = %s;", tmp, e.emitExpr(asNode(n["cond"])))
	e.line("switch (true) {")
	e.indent++
	for _, c := range asNodeSlice(n["cases"]) {
		if cond := asNode(c["cond"]); cond != nil {
			e.line("case phpEq(%s, %s):", tmp, e.emitExpr(cond))
		} else {
			e.line("default:")
		}
		e.indent++
		e.emitStmtList(asNodeSlice(c["stmts"]))
		e.indent--
	}
	e.indent--
	e.line("}")
}

func (e *Emitter) emitTryCatch(n astbridge.Node) {
	e.line("try {")
	e.indent++
	e.emitStmtList(asNodeSlice(n["stmts"]))
	e.indent--
	catches := asNodeSlice(n["catches"])
	if len(catches) > 0 {
		errTmp := e.nextTmp("err")
		e.line("} catch (%s: any) {", errTmp)
		e.indent++
		for i, c := range catches {
			varNode := asNode(c["var"])
			if i == 0 {
				if varNode != nil {
					e.emitAssignStmt(varNode, errTmp)
				}
				e.emitStmtList(asNodeSlice(c["stmts"]))
			}
		}
		e.indent--
	}
	if fin := asNode(n["finally"]); fin != nil {
		e.line("} finally {")
		e.indent++
		e.emitStmtList(asNodeSlice(fin["stmts"]))
		e.indent--
	}
	e.line("}")
}

func (e *Emitter) emitFunction(n astbridge.Node) {
	fnName := e.resolveDeclName(n)
	if fnName == "" {
		return
	}
	e.fileRep.FunctionsDefined = append(e.fileRep.FunctionsDefined, strings.ToLower(fnName))

	fnScope := newScope()
	fnScope.inFunction = fnName
	fnScope.byRef = asBool(n["byRef"])
	paramsSig, paramSetup := e.buildParams(asNodeSlice(n["params"]), fnScope)
	stmts := asNodeSlice(n["stmts"])
	collectRefVars(stmts, fnScope)

	e.pushScope(fnScope)
	body := e.captureStmts(stmts)
	e.popScope()

	var hoisted strings.Builder
	e.writeHoistedVars(&hoisted, fnScope, e.indent+1)

	e.line("$ctx.defineFn(%s, (%s): any => {", jsStr(fnName), paramsSig)
	if fnScope.isGenerator {
		e.line("  return new PhpGenerator(function*(): Generator<[any, any], any, any> {")
	}
	e.buf.WriteString(paramSetup)
	e.buf.WriteString(hoisted.String())
	e.buf.WriteString(body)
	if fnScope.isGenerator {
		e.line("  });")
	}
	e.line("});")
}

func (e *Emitter) buildParams(params []astbridge.Node, sc *scope) (string, string) {
	var sigParts []string
	var setup strings.Builder
	pad := strings.Repeat("  ", e.indent+1)

	for _, p := range params {
		vNode := asNode(p["var"])
		name := asString(vNode["name"])
		if name == "" {
			continue
		}
		sc.params[name] = true
		ident := phpVarIdent(name)
		variadic := asBool(p["variadic"])
		if variadic {
			rawIdent := "__rest_" + name
			sigParts = append(sigParts, fmt.Sprintf("...%s: any[]", rawIdent))
			fmt.Fprintf(&setup, "%slet %s: any = PhpArray.from(%s);\n", pad, ident, rawIdent)
		} else {
			sigParts = append(sigParts, fmt.Sprintf("%s: any = undefined", ident))
			defNode := asNode(p["default"])
			if defNode != nil {
				defExpr := e.emitExpr(defNode)
				fmt.Fprintf(&setup, "%sif (%s === undefined) { %s = %s; }\n", pad, ident, ident, defExpr)
			} else {
				fmt.Fprintf(&setup, "%sif (%s === undefined) { %s = null; }\n", pad, ident, ident)
			}
		}
	}
	return strings.Join(sigParts, ", "), setup.String()
}

func (e *Emitter) emitUnsetVar(v astbridge.Node) {
	if v == nil {
		return
	}
	switch v.Type() {
	case "Expr_ArrayDimFetch":
		target := e.emitExpr(asNode(v["var"]))
		if dim := asNode(v["dim"]); dim != nil {
			e.line("if (deref(%s) instanceof PhpArray) { deref(%s).unset(%s); }", target, target, e.emitExpr(dim))
		}
	case "Expr_PropertyFetch":
		obj := e.emitExpr(asNode(v["var"]))
		prop := e.emitPropName(v["name"])
		e.line("if (%s && typeof %s === 'object') { delete %s[%s]; }", obj, obj, obj, prop)
	case "Expr_Variable":
		e.emitAssignStmt(v, "null")
	}
}

func (e *Emitter) emitAssignStmt(lhs astbridge.Node, rhsCode string) {
	if lhs == nil {
		return
	}
	switch lhs.Type() {
	case "Expr_Variable":
		if name, ok := lhs["name"].(string); ok {
			sc := e.curScope()
			if isSuperglobal(name) {
				e.line("$ctx.setGlobal(%s, %s);", jsStr(name), rhsCode)
				return
			}
			if sc.globals[name] || sc.statics[name] || sc.refs[name] {
				e.line("%s.value = deref(%s);", phpVarIdent(name), rhsCode)
				return
			}
			sc.locals[name] = true
			e.line("%s = deref(%s);", phpVarIdent(name), rhsCode)
			return
		}
		// Dynamic variable-variable assignment: $$key = $val
		e.line("$ctx.setGlobal(phpStr(%s), %s);", e.emitExpr(asNode(lhs["name"])), rhsCode)
		return
	case "Expr_ArrayDimFetch":
		target := e.emitExpr(asNode(lhs["var"]))
		dim := "null"
		if d := asNode(lhs["dim"]); d != nil {
			dim = e.emitExpr(d)
		}
		e.line("phpSet(%s, %s, %s);", target, dim, rhsCode)
		return
	case "Expr_List", "Expr_Array":
		tmp := e.nextTmp("lst")
		e.line("const %s = PhpArray.from(deref(%s));", tmp, rhsCode)
		for i, item := range asNodeSlice(lhs["items"]) {
			if item == nil {
				continue
			}
			valTarget := asNode(item["value"])
			keyCode := fmt.Sprintf("%d", i)
			if k := asNode(item["key"]); k != nil {
				keyCode = e.emitExpr(k)
			}
			e.emitAssignStmt(valTarget, fmt.Sprintf("%s.get(%s)", tmp, keyCode))
		}
		return
	}
	e.line("%s = %s;", e.emitExpr(lhs), rhsCode)
}

func (e *Emitter) resolveDeclName(n astbridge.Node) string {
	if ns := extractName(n["namespacedName"]); ns != "" {
		return strings.TrimLeft(ns, `\`)
	}
	return strings.TrimLeft(extractName(n["name"]), `\`)
}
