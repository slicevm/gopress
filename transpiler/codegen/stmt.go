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
			e.line("%s;", e.emitVoidExpr(expr))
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
		bodyStmts := asNodeSlice(n["stmts"])
		lbl := e.pushLoopLabel(bodyStmts)
		cond := e.emitBoolCond(asNode(n["cond"]))
		e.line("%swhile (%s) {", lblPrefix(lbl), cond)
		e.indent++
		e.emitStmtList(bodyStmts)
		e.indent--
		e.line("}")
		e.popLoopLabel()

	case "Stmt_Do":
		bodyStmts := asNodeSlice(n["stmts"])
		lbl := e.pushLoopLabel(bodyStmts)
		e.line("%sdo {", lblPrefix(lbl))
		e.indent++
		e.emitStmtList(bodyStmts)
		e.indent--
		cond := e.emitBoolCond(asNode(n["cond"]))
		e.line("} while (%s);", cond)
		e.popLoopLabel()

	case "Stmt_For":
		e.emitFor(n)

	case "Stmt_Foreach":
		e.emitForeach(n)

	case "Stmt_Switch":
		e.emitSwitch(n)

	case "Stmt_Break":
		e.emitJump("break", asNode(n["num"]))

	case "Stmt_Continue":
		e.emitJump("continue", asNode(n["num"]))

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
			e.line("$ctx.defineClass(%s, class { static __php_meta = {n:%s,p:\"\",i:[],f:0,isIface:1,file:__FILE__,m:{},pr:{}}; });", jsStr(name), jsStr(name))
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
	cond := e.emitBoolCond(asNode(n["cond"]))
	e.line("if (%s) {", cond)
	e.indent++
	e.emitStmtList(asNodeSlice(n["stmts"]))
	e.indent--

	for _, ei := range asNodeSlice(n["elseifs"]) {
		ec := e.emitBoolCond(asNode(ei["cond"]))
		e.line("} else if (%s) {", ec)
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

func lblPrefix(lbl string) string {
	if lbl == "" {
		return ""
	}
	return lbl + ": "
}

func (e *Emitter) pushLoopLabel(bodyStmts []astbridge.Node) string {
	lbl := ""
	if hasMultiLevelJump(bodyStmts) {
		lbl = e.nextTmp("L")
	}
	sc := e.curScope()
	sc.loopLabels = append(sc.loopLabels, lbl)
	return lbl
}

func (e *Emitter) popLoopLabel() {
	sc := e.curScope()
	if len(sc.loopLabels) > 0 {
		sc.loopLabels = sc.loopLabels[:len(sc.loopLabels)-1]
	}
}

func (e *Emitter) emitJump(kw string, numNode astbridge.Node) {
	level := 1
	if numNode != nil {
		if n := asInt(numNode["value"]); n > 1 {
			level = n
		}
	}
	if level > 1 {
		labels := e.curScope().loopLabels
		idx := len(labels) - level
		if idx >= 0 && idx < len(labels) && labels[idx] != "" {
			e.line("%s %s;", kw, labels[idx])
			return
		}
	}
	e.line("%s;", kw)
}

func (e *Emitter) emitFor(n astbridge.Node) {
	initParts := e.emitVoidExprList(asNodeSlice(n["init"]))
	condNodes := asNodeSlice(n["cond"])
	loopParts := e.emitVoidExprList(asNodeSlice(n["loop"]))
	bodyStmts := asNodeSlice(n["stmts"])
	lbl := e.pushLoopLabel(bodyStmts)

	condStr := "true"
	if len(condNodes) == 1 {
		condStr = e.emitBoolCond(condNodes[0])
	} else if len(condNodes) > 1 {
		condExprs := e.emitExprList(condNodes)
		condStr = fmt.Sprintf("phpBool((%s))", strings.Join(condExprs, ", "))
	}
	e.line("%sfor (%s; %s; %s) {", lblPrefix(lbl), strings.Join(initParts, ", "), condStr, strings.Join(loopParts, ", "))
	e.indent++
	e.emitStmtList(bodyStmts)
	e.indent--
	e.line("}")
	e.popLoopLabel()
}

func (e *Emitter) emitForeach(n astbridge.Node) {
	iterNode := asNode(n["expr"])
	keyVar := asNode(n["keyVar"])
	valVar := asNode(n["valueVar"])
	byRef := asBool(n["byRef"])
	bodyStmts := asNodeSlice(n["stmts"])

	tmpIter := e.nextTmp("it")
	tmpIdx := e.nextTmp("i")
	lbl := e.pushLoopLabel(bodyStmts)

	if keyVar == nil && !byRef {
		e.line("const %s = phpIterVals(%s);", tmpIter, e.emitDeref(iterNode))
		e.line("%sfor (let %s = 0; %s < %s.length; %s++) {", lblPrefix(lbl), tmpIdx, tmpIdx, tmpIter, tmpIdx)
		e.indent++
		if valVar != nil {
			e.emitAssignStmtMode(valVar, fmt.Sprintf("%s[%s]", tmpIter, tmpIdx), false, true)
		}
		e.emitStmtList(bodyStmts)
		e.indent--
		e.line("}")
		e.popLoopLabel()
		return
	}

	var tmpRaw string
	if byRef {
		tmpRaw = e.nextTmp("raw")
		e.line("const %s = %s;", tmpRaw, e.emitDeref(iterNode))
		e.line("const %s = phpIterKV(%s);", tmpIter, tmpRaw)
	} else {
		e.line("const %s = phpIterKV(%s);", tmpIter, e.emitDeref(iterNode))
	}
	e.line("%sfor (let %s = 0; %s < %s.length; %s += 2) {", lblPrefix(lbl), tmpIdx, tmpIdx, tmpIter, tmpIdx)
	e.indent++
	if keyVar != nil {
		e.emitAssignStmtMode(keyVar, fmt.Sprintf("%s[%s]", tmpIter, tmpIdx), true, true)
	}
	if valVar != nil {
		e.emitAssignStmtMode(valVar, fmt.Sprintf("%s[%s + 1]", tmpIter, tmpIdx), false, true)
	}
	e.emitStmtList(bodyStmts)
	if byRef && valVar != nil {
		e.line("if (%s instanceof PhpArray) { %s.set(%s[%s], %s); }", tmpRaw, tmpRaw, tmpIter, tmpIdx, e.emitExpr(valVar))
	}
	e.indent--
	e.line("}")
	e.popLoopLabel()
}

func (e *Emitter) emitSwitch(n astbridge.Node) {
	cases := asNodeSlice(n["cases"])
	var allCaseStmts []astbridge.Node
	for _, c := range cases {
		allCaseStmts = append(allCaseStmts, asNodeSlice(c["stmts"])...)
	}
	lbl := e.pushLoopLabel(allCaseStmts)
	tmp := e.nextTmp("sw")
	e.line("const %s = %s;", tmp, e.emitExpr(asNode(n["cond"])))
	e.line("%sswitch (true) {", lblPrefix(lbl))
	e.indent++
	for _, c := range cases {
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
	e.popLoopLabel()
}

func (e *Emitter) emitTryCatch(n astbridge.Node) {
	e.line("try {")
	e.indent++
	e.emitStmtList(asNodeSlice(n["stmts"]))
	e.indent--
	catches := asNodeSlice(n["catches"])
	if len(catches) > 0 {
		errTmp := e.nextTmp("err")
		e.line("} catch (%s) {", errTmp)
		e.indent++
		e.line("if (%s instanceof PhpExitSignal) { throw %s; }", errTmp, errTmp)
		hasCatchAll := false
		for i, c := range catches {
			types := asNodeSlice(c["types"])
			var condParts []string
			for _, tn := range types {
				clsName := strings.TrimLeft(extractName(tn), `\`)
				if clsName != "" {
					condParts = append(condParts, fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", errTmp, jsStr(clsName)))
				}
			}
			prefix := "if"
			if i > 0 {
				prefix = "} else if"
			}
			if len(condParts) == 0 {
				hasCatchAll = true
				if i == 0 {
					e.line("if (true) {")
				} else {
					e.line("} else {")
				}
			} else {
				e.line("%s (%s) {", prefix, strings.Join(condParts, " || "))
			}
			e.indent++
			if varNode := asNode(c["var"]); varNode != nil {
				e.emitAssignStmt(varNode, errTmp)
			}
			e.emitStmtList(asNodeSlice(c["stmts"]))
			e.indent--
		}
		if !hasCatchAll {
			e.line("} else {")
			e.indent++
			e.line("throw %s;", errTmp)
			e.indent--
		}
		e.line("}")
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

func formatIntList(nums []int) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("%d", n)
	}
	return strings.Join(parts, ", ")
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
	stmts := asNodeSlice(n["stmts"])
	fnScope.usesFuncArgs = detectUsesFuncArgs(stmts)
	collectMutatedArrayVars(stmts, fnScope)
	e.pushScope(fnScope)
	paramsSig, paramSetup, byRefIdxs := e.buildParams(asNodeSlice(n["params"]), fnScope, fnScope.usesFuncArgs)
	collectRefVars(stmts, fnScope)
	body := e.captureStmts(stmts)
	e.popScope()

	var hoisted strings.Builder
	e.writeHoistedVars(&hoisted, fnScope, e.indent+1)

	if len(byRefIdxs) > 0 {
		e.line("$ctx.defineFn(%s, phpMarkByRef((%s) => {", jsStr(fnName), paramsSig)
	} else {
		e.line("$ctx.defineFn(%s, (%s) => {", jsStr(fnName), paramsSig)
	}
	if fnScope.isGenerator {
		e.line("  return new PhpGenerator(function*() {")
	}
	e.buf.WriteString(hoisted.String())
	e.buf.WriteString(paramSetup)
	e.buf.WriteString(body)
	if fnScope.isGenerator {
		e.line("  });")
	}
	if len(byRefIdxs) > 0 {
		e.line("}, [%s]));", formatIntList(byRefIdxs))
	} else {
		e.line("});")
	}
}

func (e *Emitter) buildParams(params []astbridge.Node, sc *scope, captureAll bool) (string, string, []int) {
	var sigParts []string
	var setup strings.Builder
	var byRefIdxs []int
	pad := strings.Repeat("  ", e.indent+1)

	if captureAll {
		sigParts = append(sigParts, "...__php_args")
	}

	for idx, p := range params {
		vNode := asNode(p["var"])
		name := asString(vNode["name"])
		if name == "" {
			continue
		}
		sc.params[name] = true
		ident := phpVarIdent(name)
		variadic := asBool(p["variadic"])
		isByRef := asBool(p["byRef"])
		if isByRef && !variadic {
			sc.refs[name] = true
			byRefIdxs = append(byRefIdxs, idx)
		}

		if captureAll {
			if variadic {
				fmt.Fprintf(&setup, "%slet %s = PhpArray.from(__php_args.slice(%d));\n", pad, ident, idx)
			} else {
				defExpr := "null"
				if defNode := asNode(p["default"]); defNode != nil {
					defExpr = e.emitExpr(defNode)
				}
				if isByRef {
					fmt.Fprintf(&setup, "%slet %s = __php_args[%d];\n", pad, ident, idx)
					fmt.Fprintf(&setup, "%sif (!isRef(%s)) { %s = new Ref(%s === undefined ? %s : %s); }\n", pad, ident, ident, ident, defExpr, ident)
				} else {
					fmt.Fprintf(&setup, "%slet %s = __php_args[%d] !== undefined ? __php_args[%d] : %s;\n", pad, ident, idx, idx, defExpr)
					if sc.mutatedArr[name] {
						fmt.Fprintf(&setup, "%sif (%s instanceof PhpArray) { %s = %s.clone(); }\n", pad, ident, ident, ident)
					}
				}
			}
			continue
		}

		if variadic {
			rawIdent := "__rest_" + name
			sigParts = append(sigParts, fmt.Sprintf("...%s", rawIdent))
			fmt.Fprintf(&setup, "%slet %s = PhpArray.from(%s);\n", pad, ident, rawIdent)
		} else {
			sigParts = append(sigParts, fmt.Sprintf("%s = undefined", ident))
			defNode := asNode(p["default"])
			defExpr := "null"
			if defNode != nil {
				defExpr = e.emitExpr(defNode)
			}
			if isByRef {
				fmt.Fprintf(&setup, "%sif (!isRef(%s)) { %s = new Ref(%s === undefined ? %s : %s); }\n", pad, ident, ident, ident, defExpr, ident)
			} else {
				fmt.Fprintf(&setup, "%sif (%s === undefined) { %s = %s; }\n", pad, ident, ident, defExpr)
				if sc.mutatedArr[name] {
					fmt.Fprintf(&setup, "%sif (%s instanceof PhpArray) { %s = %s.clone(); }\n", pad, ident, ident, ident)
				}
			}
		}
	}
	return strings.Join(sigParts, ", "), setup.String(), byRefIdxs
}

func (e *Emitter) emitUnsetVar(v astbridge.Node) {
	if v == nil {
		return
	}
	switch v.Type() {
	case "Expr_ArrayDimFetch":
		target := e.emitExpr(asNode(v["var"]))
		if dim := asNode(v["dim"]); dim != nil {
			e.line("phpArrayUnset(%s, %s);", target, e.emitExpr(dim))
		}
	case "Expr_PropertyFetch":
		obj := e.emitExpr(asNode(v["var"]))
		prop := e.emitPropName(v["name"])
		e.line("phpPropUnset(%s, %s);", obj, prop)
	case "Expr_Variable":
		e.emitAssignStmt(v, "null")
	}
}

func (e *Emitter) emitAssignStmt(lhs astbridge.Node, rhsCode string) {
	e.emitAssignStmtMode(lhs, rhsCode, false, false)
}

func (e *Emitter) emitAssignStmtMode(lhs astbridge.Node, rhsCode string, fresh, nonRef bool) {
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
				if sc.mutatedArr[name] && !fresh {
					e.line("%s.value = phpVal(%s);", phpVarIdent(name), rhsCode)
				} else if fresh || nonRef {
					e.line("%s.value = %s;", phpVarIdent(name), rhsCode)
				} else {
					e.line("%s.value = deref(%s);", phpVarIdent(name), rhsCode)
				}
				return
			}
			sc.locals[name] = true
			if sc.mutatedArr[name] && !fresh {
				e.line("%s = phpVal(%s);", phpVarIdent(name), rhsCode)
			} else if fresh || nonRef {
				e.line("%s = %s;", phpVarIdent(name), rhsCode)
			} else {
				e.line("%s = deref(%s);", phpVarIdent(name), rhsCode)
			}
			return
		}
		// Dynamic variable-variable assignment: $$key = $val
		if sc := e.curScope(); !sc.isTopLevel {
			sc.hasExtract = true
			e.line("__ext[phpStr(%s)] = %s;", e.emitExpr(asNode(lhs["name"])), rhsCode)
		} else {
			e.line("$ctx.setGlobal(phpStr(%s), %s);", e.emitExpr(asNode(lhs["name"])), rhsCode)
		}
		return
	case "Expr_ArrayDimFetch":
		e.line("%s;", e.emitArrayDimAssign(lhs, rhsCode))
		return
	case "Expr_PropertyFetch":
		obj := e.emitExpr(asNode(lhs["var"]))
		prop := e.emitPropName(lhs["name"])
		e.line("phpPropSet(%s, %s, %s);", obj, prop, rhsCode)
		return
	case "Expr_StaticPropertyFetch":
		cls := e.emitClassRef(asNode(lhs["class"]))
		prop := e.emitPropName(lhs["name"])
		e.line("(%s)[%s] = %s;", cls, prop, rhsCode)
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
