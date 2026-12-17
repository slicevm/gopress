package codegen

import (
	"fmt"
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func (e *Emitter) emitClass(n astbridge.Node) {
	fullName := e.resolveDeclName(n)
	isAnon := fullName == ""
	if isAnon {
		fullName = e.nextTmp("AnonClass")
	} else {
		e.fileRep.ClassesDefined = append(e.fileRep.ClassesDefined, fullName)
	}
	jsCls := phpClassIdent(fullName)

	parentName := strings.TrimLeft(extractName(n["extends"]), `\`)
	extendsClause := ""
	if parentName != "" {
		extendsClause = fmt.Sprintf(" extends ($ctx.getClass(%s) || class {})", jsStr(parentName))
	}
	var ifaceNames []string
	for _, im := range asNodeSlice(n["implements"]) {
		if nm := strings.TrimLeft(extractName(im), `\`); nm != "" {
			ifaceNames = append(ifaceNames, jsStr(nm))
		}
	}
	classFlags := asInt(n["flags"])

	type propDefault struct {
		name string
		expr string
	}
	var propNames []string
	var propMetaParts []string
	var propDefaults []propDefault
	var staticProps []string
	var constDefs []string
	var traitUses []string
	var methods []astbridge.Node

	clsScope := newScope()
	clsScope.inClass = fullName
	clsScope.parentCls = parentName
	e.pushScope(clsScope)

	for _, st := range asNodeSlice(n["stmts"]) {
		switch st.Type() {
		case "Stmt_Property":
			flags := asInt(st["flags"])
			isStatic := (flags & 8) != 0 // nikic Modifiers::STATIC = 8
			for _, p := range asNodeSlice(st["props"]) {
				pname := extractName(p["name"])
				propNames = append(propNames, jsStr(pname))
				propMetaParts = append(propMetaParts, fmt.Sprintf("%s:%d", jsStr(pname), flags))
				defExpr := "null"
				if d := asNode(p["default"]); d != nil {
					defExpr = e.emitExpr(d)
				}
				if isStatic {
					staticProps = append(staticProps, fmt.Sprintf("  static %s = %s;", safePropIdent(pname), defExpr))
				} else {
					// All instance property defaults are applied in __php_init_props() parent-first,
					// child-last so subclass defaults override parent defaults before __construct() runs!
					propDefaults = append(propDefaults, propDefault{name: pname, expr: defExpr})
				}
			}
		case "Stmt_ClassConst":
			for _, c := range asNodeSlice(st["consts"]) {
				cname := extractName(c["name"])
				val := e.emitExpr(asNode(c["value"]))
				constDefs = append(constDefs, fmt.Sprintf("  static %s = %s;", safePropIdent(cname), val))
			}
		case "Stmt_TraitUse":
			for _, tr := range asNodeSlice(st["traits"]) {
				tname := strings.TrimLeft(extractName(tr), `\`)
				if tname != "" {
					traitUses = append(traitUses, tname)
				}
			}
		case "Stmt_ClassMethod":
			methods = append(methods, st)
		}
	}
	e.popScope()

	// Build compact compile-time __php_meta for ReflectionClass/ReflectionMethod/ReflectionParameter
	var methodMetaParts []string
	for _, m := range methods {
		mName := extractName(m["name"])
		if mName == "" {
			continue
		}
		mFlags := asInt(m["flags"])
		var pTuples []string
		for _, p := range asNodeSlice(m["params"]) {
			vNode := asNode(p["var"])
			pName := asString(vNode["name"])
			pType := extractParamTypeStr(asNode(p["type"]))
			hasDef := asNode(p["default"]) != nil
			isOpt := 0
			if hasDef {
				isOpt = 1
			}
			isRef := 0
			if asBool(p["byRef"]) {
				isRef = 1
			}
			isVar := 0
			if asBool(p["variadic"]) {
				isVar = 1
			}
			if lit, ok := literalDefaultJS(asNode(p["default"])); ok {
				pTuples = append(pTuples, fmt.Sprintf("[%s,%s,%d,%d,%d,%s]", jsStr(pName), jsStr(pType), isOpt, isRef, isVar, lit))
			} else {
				pTuples = append(pTuples, fmt.Sprintf("[%s,%s,%d,%d,%d]", jsStr(pName), jsStr(pType), isOpt, isRef, isVar))
			}
		}
		methodMetaParts = append(methodMetaParts, fmt.Sprintf("%s:[%d,[%s]]", jsStr(mName), mFlags, strings.Join(pTuples, ",")))
	}

	if len(clsScope.temps) > 0 {
		e.line("let %s;", strings.Join(clsScope.temps, ", "))
	}
	e.line("class %s%s {", jsCls, extendsClause)
	e.indent++
	if len(propNames) > 0 {
		e.line("static __php_props = [%s];", strings.Join(propNames, ", "))
	}
	e.line("static __php_meta = {n:%s,p:%s,i:[%s],f:%d,file:__FILE__,m:{%s},pr:{%s}};",
		jsStr(fullName), jsStr(parentName), strings.Join(ifaceNames, ","), classFlags,
		strings.Join(methodMetaParts, ","), strings.Join(propMetaParts, ","))
	for _, c := range constDefs {
		e.buf.WriteString(strings.Repeat("  ", e.indent-1) + c + "\n")
	}
	for _, sp := range staticProps {
		e.buf.WriteString(strings.Repeat("  ", e.indent-1) + sp + "\n")
	}

	// PHP exact property default inheritance: parent defaults run first, subclass overrides them unconditionally,
	// BEFORE the leaf class's __construct() runs!
	e.line("__php_init_props() {")
	if parentName != "" {
		e.line("  super[\"__php_init_props\"]?.();")
	}
	for _, pd := range propDefaults {
		e.line("  this[%s] = %s;", jsStr(pd.name), pd.expr)
	}
	e.line("}")

	hasCtor := false
	type methodByRef struct {
		name     string
		isStatic bool
		idxs     []int
	}
	var methodRefs []methodByRef
	for _, m := range methods {
		mName := extractName(m["name"])
		if strings.EqualFold(mName, "__construct") {
			hasCtor = true
		}
		if idxs := e.emitClassMethod(m, fullName, parentName); len(idxs) > 0 {
			isStatic := (asInt(m["flags"]) & 8) != 0
			methodRefs = append(methodRefs, methodByRef{name: mName, isStatic: isStatic, idxs: idxs})
		}
	}
	// Exact PHP constructor dispatch: ONLY the instantiated leaf class (`new.target === jsCls`) runs
	// __php_init_props() and __m___construct(...__args) once! Parent constructors never auto-run unless
	// explicitly called via parent::__construct().
	e.line("constructor(...__args) {")
	if parentName != "" {
		if hasCtor {
			e.line("  super();")
		} else {
			e.line("  super(...__args);")
		}
	}
	e.line("  if (new.target === %s) {", jsCls)
	e.line("    this.__php_init_props();")
	e.line("    if (typeof this.__m___construct === \"function\") { this.__m___construct(...__args); }")
	e.line("  }")
	e.line("}")

	e.indent--
	e.line("}")

	for _, mr := range methodRefs {
		if mr.isStatic {
			e.line("if (%s[%s]) { %s[%s].__php_byref = new Set([%s]); }", jsCls, jsStr("__m_"+mr.name), jsCls, jsStr("__m_"+mr.name), formatIntList(mr.idxs))
		} else {
			e.line("if (%s.prototype[%s]) { %s.prototype[%s].__php_byref = new Set([%s]); }", jsCls, jsStr("__m_"+mr.name), jsCls, jsStr("__m_"+mr.name), formatIntList(mr.idxs))
		}
	}

	// Apply any traits used by this class (PHP precedence: own class methods override trait methods,
	// while trait methods override inherited parent class methods).
	for _, tr := range traitUses {
		e.line("{ const __tr = $ctx.getClass(%s); if (__tr) { for (const __k of Object.keys(__tr)) { if (!Object.prototype.hasOwnProperty.call(%s.prototype, __k)) %s.prototype[__k] = __tr[__k]; if (!Object.prototype.hasOwnProperty.call(%s, __k)) %s[__k] = __tr[__k]; } } }", jsStr(tr), jsCls, jsCls, jsCls, jsCls)
	}

	if !isAnon {
		e.line("$ctx.defineClass(%s, %s);", jsStr(fullName), jsCls)
		// Also register short class name if namespaced for compatibility
		if idx := strings.LastIndex(fullName, `\`); idx >= 0 {
			short := fullName[idx+1:]
			e.line("if (!$ctx.getClass(%s)) { $ctx.defineClass(%s, %s); }", jsStr(short), jsStr(short), jsCls)
		}
	}
}

func (e *Emitter) emitClassMethod(m astbridge.Node, className, parentName string) []int {
	mName := extractName(m["name"])
	if mName == "" {
		return nil
	}
	flags := asInt(m["flags"])
	isStatic := (flags & 8) != 0
	isAbstract := (flags & 16) != 0
	if isAbstract || m["stmts"] == nil {
		return nil
	}

	mScope := newScope()
	mScope.inClass = className
	mScope.parentCls = parentName
	mScope.inMethod = mName
	mScope.isStatic = isStatic
	mScope.byRef = asBool(m["byRef"])

	stmts := asNodeSlice(m["stmts"])
	mScope.usesFuncArgs = detectUsesFuncArgs(stmts)
	collectMutatedArrayVars(stmts, mScope)
	e.pushScope(mScope)
	paramsSig, paramSetup, byRefIdxs := e.buildParams(asNodeSlice(m["params"]), mScope, mScope.usesFuncArgs)
	collectRefVars(stmts, mScope)
	body := e.captureStmts(stmts)
	e.popScope()

	var hoisted strings.Builder
	e.writeHoistedVars(&hoisted, mScope, e.indent+1)

	isCtor := strings.EqualFold(mName, "__construct")
	if isCtor {
		e.line("\"__m___construct\"(%s) {", paramsSig)
		e.line("  const __this = this;")
		e.buf.WriteString(hoisted.String())
		e.buf.WriteString(paramSetup)
		e.buf.WriteString(body)
		e.line("}")
		return byRefIdxs
	}

	prefix := ""
	if isStatic {
		prefix = "static "
	}
	e.line("%s%s(%s) {", prefix, safeMethodIdent(mName), paramsSig)
	e.line("  const __this = this;")
	if mScope.isGenerator {
		e.line("  return new PhpGenerator((function*() {")
	}
	e.buf.WriteString(hoisted.String())
	e.buf.WriteString(paramSetup)
	e.buf.WriteString(body)
	if mScope.isGenerator {
		e.line("  }).bind(__this));")
	}
	e.line("}")
	return byRefIdxs
}

func (e *Emitter) emitTrait(n astbridge.Node) {
	fullName := e.resolveDeclName(n)
	if fullName == "" {
		return
	}
	e.line("$ctx.defineClass(%s, {", jsStr(fullName))
	e.indent++
	for _, st := range asNodeSlice(n["stmts"]) {
		if st.Type() != "Stmt_ClassMethod" || st["stmts"] == nil {
			continue
		}
		mName := extractName(st["name"])
		mScope := newScope()
		mScope.inClass = fullName
		mScope.inMethod = mName
		mScope.inTrait = true
		stmts := asNodeSlice(st["stmts"])
		mScope.usesFuncArgs = detectUsesFuncArgs(stmts)
		collectMutatedArrayVars(stmts, mScope)
		e.pushScope(mScope)
		paramsSig, paramSetup, _ := e.buildParams(asNodeSlice(st["params"]), mScope, mScope.usesFuncArgs)
		collectRefVars(stmts, mScope)
		body := e.captureStmts(stmts)
		e.popScope()
		var hoisted strings.Builder
		e.writeHoistedVars(&hoisted, mScope, e.indent+1)
		e.line("%s(%s) {", safeMethodIdent(mName), paramsSig)
		e.line("  const __this = this;")
		e.buf.WriteString(hoisted.String())
		e.buf.WriteString(paramSetup)
		e.buf.WriteString(body)
		e.line("},")
	}
	e.indent--
	e.line("});")
}

func (e *Emitter) emitEnum(n astbridge.Node) {
	fullName := e.resolveDeclName(n)
	if fullName == "" {
		return
	}
	e.line("$ctx.defineClass(%s, {", jsStr(fullName))
	e.indent++
	for _, st := range asNodeSlice(n["stmts"]) {
		if st.Type() == "Stmt_EnumCase" {
			cname := extractName(st["name"])
			val := jsStr(cname)
			if ex := asNode(st["expr"]); ex != nil {
				val = e.emitExpr(ex)
			}
			e.line("%s: { name: %s, value: %s },", safePropIdent(cname), jsStr(cname), val)
		}
	}
	e.indent--
	e.line("});")
}

func safePropIdent(name string) string {
	return jsStr(name)
}

func safeMethodIdent(name string) string {
	// Prefix all PHP class methods with __m_ so PHP's dual property/method namespaces never collide in JS!
	return jsStr("__m_" + name)
}

func extractParamTypeStr(t astbridge.Node) string {
	if t == nil {
		return ""
	}
	switch t.Type() {
	case "Identifier":
		return extractName(t)
	case "Name", "Name_FullyQualified", "Name_Relative":
		return strings.TrimLeft(extractName(t), `\`)
	case "NullableType":
		inner := extractParamTypeStr(asNode(t["type"]))
		if inner == "" {
			return ""
		}
		return "?" + inner
	case "UnionType", "IntersectionType":
		var parts []string
		for _, sub := range asNodeSlice(t["types"]) {
			if s := extractParamTypeStr(sub); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "|")
	}
	return ""
}

func literalDefaultJS(n astbridge.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	switch n.Type() {
	case "Scalar_String":
		return jsStr(asString(n["value"])), true
	case "Scalar_Int", "Scalar_LNumber":
		return fmt.Sprintf("%d", asInt(n["value"])), true
	case "Scalar_Float", "Scalar_DNumber":
		return fmt.Sprintf("%v", n["value"]), true
	case "Expr_ConstFetch":
		switch strings.ToLower(extractName(n["name"])) {
		case "null":
			return "null", true
		case "true":
			return "true", true
		case "false":
			return "false", true
		}
	case "Expr_Array":
		if len(asNodeSlice(n["items"])) == 0 {
			return "[]", true
		}
	}
	return "", false
}
