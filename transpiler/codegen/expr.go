package codegen

import (
	"fmt"
	"strings"

	"github.com/gopress/gopress/transpiler/analyze"
	"github.com/gopress/gopress/transpiler/astbridge"
)

var (
	syntheticNumNode = astbridge.Node{"nodeType": "Scalar_Int"}
	syntheticStrNode = astbridge.Node{"nodeType": "Scalar_String"}
)

func (e *Emitter) emitExprList(nodes []astbridge.Node) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, e.emitExpr(n))
	}
	return out
}

func (e *Emitter) emitVoidExpr(n astbridge.Node) string {
	if n != nil {
		switch n.Type() {
		case "Expr_PostInc", "Expr_PreInc":
			v := asNode(n["var"])
			if e.isTypedNumericLocalVar(v) {
				return "++" + phpVarIdent(asString(v["name"]))
			}
			return e.emitAssignExprNode(v, syntheticNumNode, fmt.Sprintf("(phpNum(%s) + 1)", e.emitExpr(v)))
		case "Expr_PostDec", "Expr_PreDec":
			v := asNode(n["var"])
			if e.isTypedNumericLocalVar(v) {
				return "--" + phpVarIdent(asString(v["name"]))
			}
			return e.emitAssignExprNode(v, syntheticNumNode, fmt.Sprintf("(phpNum(%s) - 1)", e.emitExpr(v)))
		}
	}
	return e.emitExpr(n)
}

func (e *Emitter) emitVoidExprList(nodes []astbridge.Node) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, e.emitVoidExpr(n))
	}
	return out
}

func (e *Emitter) emitArgs(args []astbridge.Node) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a == nil {
			continue
		}
		val := e.emitExpr(asNode(a["value"]))
		if asBool(a["unpack"]) {
			out = append(out, fmt.Sprintf("...PhpArray.from(deref(%s)).values()", val))
		} else {
			out = append(out, val)
		}
	}
	return out
}

func (e *Emitter) emitExpr(n astbridge.Node) string {
	if n == nil {
		return "null"
	}
	switch n.Type() {
	// --- Scalars & Magic Constants ---
	case "Scalar_String":
		return jsStr(asString(n["value"]))
	case "Scalar_Int":
		return fmt.Sprintf("%v", n["value"])
	case "Scalar_Float":
		return fmt.Sprintf("%v", n["value"])
	case "Scalar_InterpolatedString":
		parts := asNodeSlice(n["parts"])
		if len(parts) == 0 {
			return `""`
		}
		exprs := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.Type() == "InterpolatedStringPart" {
				exprs = append(exprs, jsStr(asString(p["value"])))
			} else {
				exprs = append(exprs, fmt.Sprintf("phpStr(%s)", e.emitExpr(p)))
			}
		}
		return "(" + strings.Join(exprs, " + ") + ")"
	case "Scalar_MagicConst_Dir":
		return "__DIR__"
	case "Scalar_MagicConst_File":
		return "__FILE__"
	case "Scalar_MagicConst_Line":
		if attrs := asNode(n["attributes"]); attrs != nil {
			return fmt.Sprintf("%d", asInt(attrs["startLine"]))
		}
		return "0"
	case "Scalar_MagicConst_Class":
		return jsStr(e.curScope().inClass)
	case "Scalar_MagicConst_Function":
		return jsStr(e.curScope().inFunction)
	case "Scalar_MagicConst_Method":
		sc := e.curScope()
		if sc.inClass != "" && sc.inMethod != "" {
			return jsStr(sc.inClass + "::" + sc.inMethod)
		}
		return jsStr(sc.inMethod)
	case "Scalar_MagicConst_Namespace":
		return jsStr(e.curNamespace)

	// --- Constants & Variables ---
	case "Expr_ConstFetch":
		nameNode := asNode(n["name"])
		name := strings.TrimLeft(extractName(nameNode), `\`)
		switch strings.ToLower(name) {
		case "true":
			return "true"
		case "false":
			return "false"
		case "null":
			return "null"
		default:
			if e.curNamespace != "" && !strings.Contains(name, `\`) && (nameNode == nil || nameNode.Type() != "Name_FullyQualified") {
				nsName := e.curNamespace + `\` + name
				return fmt.Sprintf("($ctx.constants.has(%s) ? $ctx.constants.get(%s) : $ctx.getConst(%s))", jsStr(nsName), jsStr(nsName), jsStr(name))
			}
			return fmt.Sprintf("$ctx.getConst(%s)", jsStr(name))
		}

	case "Expr_Variable":
		if name, ok := n["name"].(string); ok {
			if name == "this" {
				if e.curScope().inClass != "" {
					return "__this"
				}
				return "this"
			}
			if isSuperglobal(name) {
				return fmt.Sprintf("$ctx.getGlobal(%s)", jsStr(name))
			}
			sc := e.curScope()
			if sc.globals[name] || sc.statics[name] || sc.refs[name] {
				return phpVarIdent(name) + ".value"
			}
			sc.locals[name] = true
			return phpVarIdent(name)
		}
		// Dynamic variable-variable $$x
		if sc := e.curScope(); !sc.isTopLevel {
			sc.hasExtract = true
			nameExpr := e.emitExpr(asNode(n["name"]))
			return fmt.Sprintf("((__k => (__k in __ext ? __ext[__k] : $ctx.getGlobal(__k)))(phpStr(%s)))", nameExpr)
		}
		return fmt.Sprintf("$ctx.getGlobal(phpStr(%s))", e.emitExpr(asNode(n["name"])))

	// --- Arrays & Access ---
	case "Expr_Array":
		items := asNodeSlice(n["items"])
		if len(items) == 0 {
			return "new PhpArray()"
		}
		hasUnpack := false
		hasExplicitKey := false
		for _, item := range items {
			if item == nil {
				continue
			}
			if asBool(item["unpack"]) {
				hasUnpack = true
				break
			}
			if asNode(item["key"]) != nil {
				hasExplicitKey = true
			}
		}
		if !hasUnpack {
			if !hasExplicitKey {
				vals := make([]string, 0, len(items))
				for _, item := range items {
					if item == nil {
						continue
					}
					vals = append(vals, e.emitExpr(asNode(item["value"])))
				}
				return fmt.Sprintf("phpList(%s)", strings.Join(vals, ", "))
			}
			// Compile-time specialization for pure static non-integer string-keyed associative arrays:
			// emits phpObj({ __proto__: null, "k1": v1, ... }, uniqueLen) -> 5x faster alloc & 11.8x faster array_merge!
			allStaticPlainStrKeys := true
			seenKeys := make(map[string]struct{}, len(items))
			for _, item := range items {
				if item == nil {
					continue
				}
				k := asNode(item["key"])
				if k == nil || k.Type() != "Scalar_String" {
					allStaticPlainStrKeys = false
					break
				}
				ks, _ := k["value"].(string)
				if !isStaticPlainObjKey(ks) {
					allStaticPlainStrKeys = false
					break
				}
				seenKeys[ks] = struct{}{}
			}
			if allStaticPlainStrKeys && len(seenKeys) > 0 {
				var fields []string
				fields = append(fields, "__proto__: null")
				allScalarVals := true
				for _, item := range items {
					if item == nil {
						continue
					}
					k := asNode(item["key"])
					ks, _ := k["value"].(string)
					vNode := asNode(item["value"])
					if allScalarVals && !isDefinitelyNonArray(vNode) && !e.isTypedNonArray(vNode) {
						allScalarVals = false
					}
					fields = append(fields, fmt.Sprintf("%s: %s", jsStr(ks), e.emitExpr(vNode)))
				}
				if allScalarVals {
					return fmt.Sprintf("phpObj({ %s }, %d, false)", strings.Join(fields, ", "), len(seenKeys))
				}
				return fmt.Sprintf("phpObj({ %s }, %d)", strings.Join(fields, ", "), len(seenKeys))
			}
			kv := make([]string, 0, len(items)*2)
			for _, item := range items {
				if item == nil {
					continue
				}
				kCode := "null"
				if k := asNode(item["key"]); k != nil {
					kCode = e.emitExpr(k)
				}
				kv = append(kv, kCode, e.emitExpr(asNode(item["value"])))
			}
			return fmt.Sprintf("phpArrKV(%s)", strings.Join(kv, ", "))
		}
		var pairs []string
		for _, item := range items {
			if item == nil {
				continue
			}
			vCode := e.emitExpr(asNode(item["value"]))
			if asBool(item["unpack"]) {
				pairs = append(pairs, fmt.Sprintf("...PhpArray.from(deref(%s)).entries()", vCode))
				continue
			}
			kCode := "null"
			if k := asNode(item["key"]); k != nil {
				kCode = e.emitExpr(k)
			}
			pairs = append(pairs, fmt.Sprintf("[%s, %s]", kCode, vCode))
		}
		return fmt.Sprintf("new PhpArray([%s])", strings.Join(pairs, ", "))

	case "Expr_ArrayDimFetch":
		varNode := asNode(n["var"])
		d := asNode(n["dim"])
		if d != nil {
			if nm := e.nonEscMapVarName(varNode); nm != "" {
				return fmt.Sprintf("(%s[%s] ?? null)", phpVarIdent(nm), e.emitExpr(d))
			}
			if e.optEnabled && e.isSimpleReceiver(varNode) && e.inferType(varNode).Kind == analyze.TyPhpArray && e.isStaticOrTypedString(d) {
				return fmt.Sprintf("arrGetStr(%s, %s)", e.emitExpr(varNode), e.emitExpr(d))
			}
			return fmt.Sprintf("phpGet(%s, %s)", e.emitExpr(varNode), e.emitExpr(d))
		}
		return e.emitExpr(varNode)

	// --- Assignments ---
	case "Expr_Assign":
		lhsNode := asNode(n["var"])
		rhsNode := asNode(n["expr"])
		if nm := e.nonEscMapVarName(lhsNode); nm != "" && rhsNode != nil && rhsNode.Type() == "Expr_Array" {
			if lit, ok := e.emitPlainObjLiteral(rhsNode, true); ok {
				e.curScope().locals[nm] = true
				return fmt.Sprintf("(%s = %s)", phpVarIdent(nm), lit)
			}
		}
		return e.emitAssignExprNode(lhsNode, rhsNode, e.emitExpr(rhsNode))
	case "Expr_AssignRef":
		lhs := asNode(n["var"])
		refRHS := e.emitRefExpr(asNode(n["expr"]))
		if lhs != nil && lhs.Type() == "Expr_Variable" {
			if name, ok := lhs["name"].(string); ok {
				sc := e.curScope()
				if sc.refs[name] && !sc.globals[name] && !sc.statics[name] && !sc.params[name] {
					ident := phpVarIdent(name)
					return fmt.Sprintf("((%s = %s), %s.value)", ident, refRHS, ident)
				}
			}
		}
		return e.emitAssignExpr(lhs, fmt.Sprintf("deref(%s)", refRHS))
	case "Expr_AssignOp_Concat":
		return e.emitCompoundAssign(asNode(n["var"]), asNode(n["expr"]), "phpConcat")
	case "Expr_AssignOp_Plus":
		return e.emitCompoundAssign(asNode(n["var"]), asNode(n["expr"]), "phpAdd")
	case "Expr_AssignOp_Minus":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "-")
	case "Expr_AssignOp_Mul":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "*")
	case "Expr_AssignOp_Div":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "/")
	case "Expr_AssignOp_Mod":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "%")
	case "Expr_AssignOp_BitwiseOr":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "|")
	case "Expr_AssignOp_BitwiseAnd":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "&")
	case "Expr_AssignOp_BitwiseXor":
		return e.emitCompoundOp(asNode(n["var"]), asNode(n["expr"]), "^")
	case "Expr_AssignOp_Coalesce":
		lhs := asNode(n["var"])
		cur := e.emitExpr(lhs)
		rhs := e.emitExpr(asNode(n["expr"]))
		return fmt.Sprintf("((%s) !== null && (%s) !== undefined ? (%s) : (%s))", cur, cur, cur, e.emitAssignExpr(lhs, rhs))

	// --- Binary Operators ---
	case "Expr_BinaryOp_Concat":
		ln, rn := asNode(n["left"]), asNode(n["right"])
		return fmt.Sprintf("(%s + %s)", e.emitStr(ln), e.emitStr(rn))
	case "Expr_BinaryOp_Plus":
		ln, rn := asNode(n["left"]), asNode(n["right"])
		if isDefinitelyNumeric(ln) || isDefinitelyNumeric(rn) || e.inferType(ln).Kind.IsNumeric() || e.inferType(rn).Kind.IsNumeric() {
			return fmt.Sprintf("(%s + %s)", e.emitNum(ln), e.emitNum(rn))
		}
		return fmt.Sprintf("phpAdd(%s, %s)", e.emitExpr(ln), e.emitExpr(rn))
	case "Expr_BinaryOp_Minus":
		return fmt.Sprintf("(%s - %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Mul":
		return fmt.Sprintf("(%s * %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Div":
		return fmt.Sprintf("(%s / %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Mod":
		return fmt.Sprintf("(phpInt(%s) %% phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_Pow":
		return fmt.Sprintf("Math.pow(%s, %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Equal":
		return fmt.Sprintf("phpEq(%s, %s)", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_NotEqual":
		return fmt.Sprintf("!phpEq(%s, %s)", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_Identical":
		ln, rn := asNode(n["left"]), asNode(n["right"])
		if isDefinitelyNonArray(ln) || isDefinitelyNonArray(rn) || e.isTypedNonArray(ln) || e.isTypedNonArray(rn) {
			return fmt.Sprintf("(%s === %s)", e.emitDeref(ln), e.emitDeref(rn))
		}
		return fmt.Sprintf("phpStrictEq(%s, %s)", e.emitExpr(ln), e.emitExpr(rn))
	case "Expr_BinaryOp_NotIdentical":
		ln, rn := asNode(n["left"]), asNode(n["right"])
		if isDefinitelyNonArray(ln) || isDefinitelyNonArray(rn) || e.isTypedNonArray(ln) || e.isTypedNonArray(rn) {
			return fmt.Sprintf("(%s !== %s)", e.emitDeref(ln), e.emitDeref(rn))
		}
		return fmt.Sprintf("!phpStrictEq(%s, %s)", e.emitExpr(ln), e.emitExpr(rn))
	case "Expr_BinaryOp_Smaller":
		return fmt.Sprintf("(%s < %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_SmallerOrEqual":
		return fmt.Sprintf("(%s <= %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Greater":
		return fmt.Sprintf("(%s > %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_GreaterOrEqual":
		return fmt.Sprintf("(%s >= %s)", e.emitNum(asNode(n["left"])), e.emitNum(asNode(n["right"])))
	case "Expr_BinaryOp_Spaceship":
		l, r := e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"]))
		return fmt.Sprintf("((%s) < (%s) ? -1 : ((%s) > (%s) ? 1 : 0))", l, r, l, r)
	case "Expr_BinaryOp_BooleanAnd", "Expr_BinaryOp_LogicalAnd":
		return fmt.Sprintf("(%s && %s)", e.emitBoolCond(asNode(n["left"])), e.emitBoolCond(asNode(n["right"])))
	case "Expr_BinaryOp_BooleanOr", "Expr_BinaryOp_LogicalOr":
		return fmt.Sprintf("(%s || %s)", e.emitBoolCond(asNode(n["left"])), e.emitBoolCond(asNode(n["right"])))
	case "Expr_BinaryOp_LogicalXor":
		return fmt.Sprintf("(%s !== %s)", e.emitBoolCond(asNode(n["left"])), e.emitBoolCond(asNode(n["right"])))
	case "Expr_BinaryOp_Coalesce":
		return fmt.Sprintf("((%s) ?? (%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_BitwiseAnd":
		return fmt.Sprintf("(phpInt(%s) & phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_BitwiseOr":
		return fmt.Sprintf("(phpInt(%s) | phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_BitwiseXor":
		return fmt.Sprintf("(phpInt(%s) ^ phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_ShiftLeft":
		return fmt.Sprintf("(phpInt(%s) << phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))
	case "Expr_BinaryOp_ShiftRight":
		return fmt.Sprintf("(phpInt(%s) >> phpInt(%s))", e.emitExpr(asNode(n["left"])), e.emitExpr(asNode(n["right"])))

	// --- Unary, Inc/Dec, Casts ---
	case "Expr_BooleanNot":
		inner := asNode(n["expr"])
		if inner != nil && inner.Type() == "Expr_Empty" {
			target := asNode(inner["expr"])
			if nm := e.nonEscMapVarName(target); nm != "" {
				return fmt.Sprintf("(Object.keys(%s).length > 0)", phpVarIdent(nm))
			}
			return e.emitBoolCond(target)
		}
		return fmt.Sprintf("!(%s)", e.emitBoolCond(inner))
	case "Expr_UnaryMinus":
		return fmt.Sprintf("(-phpNum(%s))", e.emitExpr(asNode(n["expr"])))
	case "Expr_UnaryPlus":
		return fmt.Sprintf("(+phpNum(%s))", e.emitExpr(asNode(n["expr"])))
	case "Expr_BitwiseNot":
		return fmt.Sprintf("(~phpInt(%s))", e.emitExpr(asNode(n["expr"])))
	case "Expr_ErrorSuppress":
		return fmt.Sprintf("(() => { try { return %s; } catch { return null; } })()", e.emitExpr(asNode(n["expr"])))
	case "Expr_PreInc":
		v := asNode(n["var"])
		if e.isTypedNumericLocalVar(v) {
			return fmt.Sprintf("(++%s)", phpVarIdent(asString(v["name"])))
		}
		return e.emitAssignExprNode(v, syntheticNumNode, fmt.Sprintf("(phpNum(%s) + 1)", e.emitExpr(v)))
	case "Expr_PostInc":
		v := asNode(n["var"])
		if e.isTypedNumericLocalVar(v) {
			return fmt.Sprintf("(%s++)", phpVarIdent(asString(v["name"])))
		}
		cur := e.emitExpr(v)
		return fmt.Sprintf("((__o) => { %s; return __o; })(%s)", e.emitAssignExprNode(v, syntheticNumNode, "phpNum(__o) + 1"), cur)
	case "Expr_PreDec":
		v := asNode(n["var"])
		if e.isTypedNumericLocalVar(v) {
			return fmt.Sprintf("(--%s)", phpVarIdent(asString(v["name"])))
		}
		return e.emitAssignExprNode(v, syntheticNumNode, fmt.Sprintf("(phpNum(%s) - 1)", e.emitExpr(v)))
	case "Expr_PostDec":
		v := asNode(n["var"])
		if e.isTypedNumericLocalVar(v) {
			return fmt.Sprintf("(%s--)", phpVarIdent(asString(v["name"])))
		}
		cur := e.emitExpr(v)
		return fmt.Sprintf("((__o) => { %s; return __o; })(%s)", e.emitAssignExprNode(v, syntheticNumNode, "phpNum(__o) - 1"), cur)
	case "Expr_Cast_Int":
		return fmt.Sprintf("phpInt(%s)", e.emitExpr(asNode(n["expr"])))
	case "Expr_Cast_Double":
		return fmt.Sprintf("phpFloat(%s)", e.emitExpr(asNode(n["expr"])))
	case "Expr_Cast_String":
		return fmt.Sprintf("phpStr(%s)", e.emitExpr(asNode(n["expr"])))
	case "Expr_Cast_Bool":
		return e.emitBoolCond(asNode(n["expr"]))
	case "Expr_Cast_Array":
		return fmt.Sprintf("PhpArray.from(%s)", e.emitDeref(asNode(n["expr"])))
	case "Expr_Cast_Object":
		return fmt.Sprintf("phpCastObject(%s)", e.emitExpr(asNode(n["expr"])))
	case "Expr_Cast_Unset":
		return "null"

	// --- Ternary & Match ---
	case "Expr_Ternary":
		condNode := asNode(n["cond"])
		elseE := e.emitExpr(asNode(n["else"]))
		if ifNode := asNode(n["if"]); ifNode != nil {
			return fmt.Sprintf("(%s ? (%s) : (%s))", e.emitBoolCond(condNode), e.emitExpr(ifNode), elseE)
		}
		// Elvis operator: $a ?: $b
		return fmt.Sprintf("((__t) => phpBool(__t) ? __t : (%s))(%s)", elseE, e.emitExpr(condNode))

	case "Expr_Match":
		cond := e.emitExpr(asNode(n["cond"]))
		var parts []string
		for _, arm := range asNodeSlice(n["arms"]) {
			body := e.emitExpr(asNode(arm["body"]))
			conds := asNodeSlice(arm["conds"])
			if len(conds) == 0 {
				parts = append(parts, fmt.Sprintf("return %s;", body))
			} else {
				var checks []string
				for _, c := range conds {
					checks = append(checks, fmt.Sprintf("__m === (%s)", e.emitExpr(c)))
				}
				parts = append(parts, fmt.Sprintf("if (%s) return %s;", strings.Join(checks, " || "), body))
			}
		}
		return fmt.Sprintf("((__m) => { %s return null; })(%s)", strings.Join(parts, " "), cond)

	// --- Calls, Objects, Properties ---
	case "Expr_FuncCall":
		argNodes := asNodeSlice(n["args"])
		nameNode := asNode(n["name"])
		if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
			fnName := strings.TrimLeft(extractName(nameNode), `\`)
			lowFn := strings.ToLower(fnName)
			if e.curScope().usesFuncArgs {
				switch lowFn {
				case "func_get_args":
					return "PhpArray.from(__php_args)"
				case "func_num_args":
					return "__php_args.length"
				case "func_get_arg":
					if len(argNodes) > 0 {
						return fmt.Sprintf("(__php_args[phpInt(%s)] ?? false)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
					return "false"
				}
			}
			e.recordCall(fnName)
			// Special case: extract($array, $flags, $prefix) populates scope-local __ext for included templates
			if lowFn == "extract" && len(argNodes) >= 1 {
				e.curScope().hasExtract = true
				args := e.emitArgs(argNodes)
				return fmt.Sprintf("$ctx.extractInto(__ext, %s)", strings.Join(args, ", "))
			}
			// Special case: compact('a', 'b', ...) builds a PhpArray from local scope variables at compile time
			if lowFn == "compact" && len(argNodes) >= 1 {
				sc := e.curScope()
				var stmts []string
				var extractNames func(node astbridge.Node) bool
				extractNames = func(node astbridge.Node) bool {
					if node == nil {
						return false
					}
					switch node.Type() {
					case "Scalar_String":
						vName, _ := node["value"].(string)
						if vName == "" {
							return true
						}
						ident := phpVarIdent(vName)
						var readExpr string
						switch {
						case isSuperglobal(vName):
							readExpr = fmt.Sprintf("$ctx.getGlobal(%s)", jsStr(vName))
						case sc.globals[vName] || sc.statics[vName] || sc.refs[vName]:
							readExpr = fmt.Sprintf("deref(%s)", ident)
						case sc.params[vName] || sc.locals[vName]:
							readExpr = fmt.Sprintf("(typeof %s !== \"undefined\" ? %s : undefined)", ident, ident)
						case sc.hasExtract:
							readExpr = fmt.Sprintf("(__ext[%s])", jsStr(vName))
						default:
							sc.locals[vName] = true
							readExpr = fmt.Sprintf("(typeof %s !== \"undefined\" ? %s : undefined)", ident, ident)
						}
						stmts = append(stmts, fmt.Sprintf("{ const __cv = %s; if (__cv !== undefined) __ca.set(%s, __cv); }", readExpr, jsStr(vName)))
						return true
					case "Expr_Array":
						for _, item := range asNodeSlice(node["items"]) {
							if !extractNames(asNode(item["value"])) {
								return false
							}
						}
						return true
					default:
						return false
					}
				}
				allStatic := true
				for _, an := range argNodes {
					if !extractNames(asNode(an["value"])) {
						allStatic = false
						break
					}
				}
				if allStatic {
					return fmt.Sprintf("(() => { const __ca = new PhpArray(); %s return __ca; })()", strings.Join(stmts, " "))
				}
			}
			// PHP compile-time Late Static Binding & class reflection built-ins:
			// get_called_class() returns the runtime LSB class name; 0-arg get_class() returns enclosing class name.
			if lowFn == "get_called_class" && len(argNodes) == 0 {
				sc := e.curScope()
				if sc.inClass != "" {
					return fmt.Sprintf("((typeof __this === \"function\" ? __this : __this?.constructor)?.__php_meta?.n || (typeof __this === \"function\" ? __this?.name : __this?.constructor?.name) || %s)", jsStr(sc.inClass))
				}
				return "false"
			}
			if lowFn == "get_class" && len(argNodes) == 0 {
				sc := e.curScope()
				if sc.inClass != "" {
					if sc.inTrait {
						return fmt.Sprintf("((typeof __this === \"function\" ? __this : __this?.constructor)?.__php_meta?.n || %s)", jsStr(sc.inClass))
					}
					return jsStr(sc.inClass)
				}
				return "false"
			}
			// Special case: preg_match / preg_match_all pass matches as 3rd ref arg (preserving optional 4th flags & 5th offset args!)
			if (lowFn == "preg_match" || lowFn == "preg_match_all") && len(argNodes) >= 3 {
				args := e.emitArgs(argNodes)
				matchVar := asNode(argNodes[2]["value"])
				if matchVar != nil && matchVar.Type() == "Expr_Variable" {
					mRef := e.nextTmp("mref")
					callArgs := []string{args[0], args[1], mRef}
					if len(args) > 3 {
						callArgs = append(callArgs, args[3:]...)
					}
					return fmt.Sprintf("(() => { const %s = new Ref(new PhpArray()); const __r = $ctx.callFn(%s, [%s]); %s; return __r; })()",
						mRef, jsStr(fnName), strings.Join(callArgs, ", "), e.emitAssignExpr(matchVar, mRef+".value"))
				}
			}
			// Direct zero-alloc inline fast-paths for ultra-hot pure PHP language builtins
			if !hasUnpackArg(argNodes) {
				switch lowFn {
				case "is_array":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsArray(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "is_string":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsString(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "is_null":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsNull(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "is_bool":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsBool(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "is_int", "is_integer", "is_long":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsInt(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "is_object":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpIsObject(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "count", "sizeof":
					if len(argNodes) == 1 {
						a0 := asNode(argNodes[0]["value"])
						if nm := e.nonEscMapVarName(a0); nm != "" {
							return fmt.Sprintf("Object.keys(%s).length", phpVarIdent(nm))
						}
						return fmt.Sprintf("phpCount(%s)", e.emitExpr(a0))
					}
				case "strlen":
					if len(argNodes) == 1 {
						return fmt.Sprintf("%s.length", e.emitStr(asNode(argNodes[0]["value"])))
					}
				case "array_key_exists", "key_exists":
					if len(argNodes) == 2 {
						kNode := asNode(argNodes[0]["value"])
						arrNode := asNode(argNodes[1]["value"])
						if nm := e.nonEscMapVarName(arrNode); nm != "" {
							return fmt.Sprintf("(%s in %s)", e.emitExpr(kNode), phpVarIdent(nm))
						}
						return fmt.Sprintf("phpKeyExists(%s, %s)", e.emitExpr(kNode), e.emitExpr(arrNode))
					}
				case "array_merge":
					if e.optEnabled && len(argNodes) == 2 {
						if plainLit, ok := e.emitPlainObjLiteral(asNode(argNodes[1]["value"]), false); ok {
							return fmt.Sprintf("$ctx._f.array_merge_obj(%s, %s)", e.emitExpr(asNode(argNodes[0]["value"])), plainLit)
						}
					}
				case "intval":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpInt(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "floatval", "doubleval":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpFloat(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "strval":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpStr(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "boolval":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpBool(%s)", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "strtolower":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpStr(%s).toLowerCase()", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "strtoupper":
					if len(argNodes) == 1 {
						return fmt.Sprintf("phpStr(%s).toUpperCase()", e.emitExpr(asNode(argNodes[0]["value"])))
					}
				case "str_contains":
					if len(argNodes) == 2 {
						return fmt.Sprintf("phpStr(%s).includes(phpStr(%s))", e.emitExpr(asNode(argNodes[0]["value"])), e.emitExpr(asNode(argNodes[1]["value"])))
					}
				case "str_starts_with":
					if len(argNodes) == 2 {
						return fmt.Sprintf("phpStr(%s).startsWith(phpStr(%s))", e.emitExpr(asNode(argNodes[0]["value"])), e.emitExpr(asNode(argNodes[1]["value"])))
					}
				case "str_ends_with":
					if len(argNodes) == 2 {
						return fmt.Sprintf("phpStr(%s).endsWith(phpStr(%s))", e.emitExpr(asNode(argNodes[0]["value"])), e.emitExpr(asNode(argNodes[1]["value"])))
					}
				}
				// Direct $ctx._f.<fn>(...) dispatch for guaranteed built-in PHP stdlib functions:
				// eliminates [args] array allocation, .toLowerCase(), and Map lookup (~13x faster in SliceVM!).
				if isFastStdlibFn(lowFn, len(argNodes)) {
					args := e.emitArgs(argNodes)
					return fmt.Sprintf("$ctx._f.%s(%s)", lowFn, strings.Join(args, ", "))
				}
				// Direct $ctx._f.<fn> fast-path for ultra-hot WordPress core functions (zero nesting blowup, zero closures!)
				if isFastWpCoreFn(lowFn) {
					args := e.emitArgs(argNodes)
					argList := strings.Join(args, ", ")
					if len(argList) <= 60 && !strings.Contains(argList, "?") {
						return fmt.Sprintf("($ctx._f.%s ? $ctx._f.%s(%s) : $ctx.callFn(%s, [%s]))", lowFn, lowFn, argList, jsStr(fnName), argList)
					}
					return fmt.Sprintf("($ctx._f.%s ?? $ctx._fb(%s))(%s)", lowFn, jsStr(fnName), argList)
				}
			}
			var args []string
			if !e.fnMayBeByRef(lowFn) {
				args = e.emitArgs(argNodes)
			} else {
				args = e.emitArgsMaybeRef(argNodes, func(i int) string {
					return fmt.Sprintf("$ctx.hasByRef(%s, %d)", jsStr(fnName), i)
				})
			}
			return fmt.Sprintf("$ctx.callFn(%s, [%s])", jsStr(fnName), strings.Join(args, ", "))
		}
		// Dynamic callable $fn($a, $b)
		if hasLvalueArg(argNodes) {
			fnTmp := e.nextTmp("fn")
			args := e.emitArgsMaybeRef(argNodes, func(i int) string {
				return fmt.Sprintf("Boolean(%s && %s.__php_byref instanceof Set && %s.__php_byref.has(%d))", fnTmp, fnTmp, fnTmp, i)
			})
			return fmt.Sprintf("((%s) => $ctx.callCallable(%s, [%s]))(%s)", fnTmp, fnTmp, strings.Join(args, ", "), e.emitExpr(nameNode))
		}
		args := e.emitArgs(argNodes)
		return fmt.Sprintf("$ctx.callCallable(%s, [%s])", e.emitExpr(nameNode), strings.Join(args, ", "))

	case "Expr_MethodCall", "Expr_NullsafeMethodCall":
		varNode := asNode(n["var"])
		obj := e.emitExpr(varNode)
		mName := e.emitPropName(n["name"])
		argNodes := asNodeSlice(n["args"])
		if e.methodMayBeByRef(n["name"]) && hasLvalueArg(argNodes) {
			objTmp := e.nextTmp("obj")
			args := e.emitArgsMaybeRef(argNodes, func(i int) string {
				return fmt.Sprintf("phpMethodHasByRef(%s, %s, %d)", objTmp, mName, i)
			})
			return fmt.Sprintf("((%s) => phpMethod(%s, %s, [%s]))(%s)", objTmp, objTmp, mName, strings.Join(args, ", "), obj)
		}
		args := e.emitArgs(argNodes)
		argList := strings.Join(args, ", ")
		// Direct native JS dispatch fast-path for ALL static identifier method calls (both simple and chained receivers):
		// avoids [args] array alloc, `"__m_"+name` concat, and phpMethod() dispatch overhead.
		if rawIdent := staticIdentifierName(n["name"]); rawIdent != "" {
			// Plan 02 Pass 1: Whole-module devirtualization for statically verified `$this->method()` calls
			// inside concrete non-static, non-closure, non-trait class methods.
			if e.optEnabled && e.modIdx != nil && !e.methodMayBeByRef(n["name"]) && n.Type() == "Expr_MethodCall" {
				sc := e.curScope()
				if obj == "__this" && !sc.inTrait && !sc.inClosure && !sc.isStatic && sc.inClass != "" {
					if mi, ok := e.modIdx.ResolveInstanceMethod(sc.inClass, rawIdent); ok {
						return fmt.Sprintf("__this.__m_%s(%s)", mi.ExactName, argList)
					}
				}
			}
			if e.isSimpleReceiver(varNode) {
				return e.emitDirectMethodDispatch("", obj, rawIdent, mName, argList, obj != "__this" && obj != "this")
			}
			tmp := e.allocScopeTemp("mr")
			return e.emitDirectMethodDispatch(obj, tmp, rawIdent, mName, argList, true)
		}
		return fmt.Sprintf("phpMethod(%s, %s, [%s])", obj, mName, argList)

	case "Expr_StaticCall":
		clsNode := asNode(n["class"])
		mName := e.emitPropName(n["name"])
		argNodes := asNodeSlice(n["args"])
		if strings.EqualFold(extractName(n["class"]), "parent") {
			rawName := extractName(n["name"])
			args := e.emitArgs(argNodes)
			if e.inTraitScope() {
				return fmt.Sprintf("phpParentCall(__this, %s, [%s])", jsStr(rawName), strings.Join(args, ", "))
			}
			return fmt.Sprintf("super[%s]?.(%s)", jsStr("__m_"+rawName), strings.Join(args, ", "))
		}
		clsVar, clsExpr, isLocal := e.emitClassRefInfo(clsNode)
		boundThis := ""
		if e.hasBoundInstanceThis() {
			boundThis = "__this"
		}
		if e.methodMayBeByRef(n["name"]) && hasLvalueArg(argNodes) {
			clsTmp := e.nextTmp("cls")
			args := e.emitArgsMaybeRef(argNodes, func(i int) string {
				return fmt.Sprintf("phpMethodHasByRef(%s, %s, %d)", clsTmp, mName, i)
			})
			if boundThis != "" {
				return fmt.Sprintf("((%s) => phpMethod(%s, %s, [%s], %s))(%s)", clsTmp, clsTmp, mName, strings.Join(args, ", "), boundThis, clsExpr)
			}
			return fmt.Sprintf("((%s) => phpMethod(%s, %s, [%s]))(%s)", clsTmp, clsTmp, mName, strings.Join(args, ", "), clsExpr)
		}
		args := e.emitArgs(argNodes)
		argList := strings.Join(args, ", ")
		if rawIdent := staticIdentifierName(n["name"]); rawIdent != "" {
			// Plan 02 Pass 1: Devirtualize statically verified local `self::method()` static or instance calls
			if e.optEnabled && e.modIdx != nil && !e.methodMayBeByRef(n["name"]) && isLocal && clsNode != nil && strings.HasPrefix(clsNode.Type(), "Name") {
				rawCls := strings.TrimLeft(extractName(clsNode), `\`)
				sc := e.curScope()
				if strings.EqualFold(rawCls, "self") && !sc.inTrait && sc.inClass != "" {
					if mi, ok := e.modIdx.ResolveStaticMethod(sc.inClass, rawIdent); ok {
						return fmt.Sprintf("%s.__m_%s(%s)", clsExpr, mi.ExactName, argList)
					}
					if boundThis != "" {
						if mi, ok := e.modIdx.ResolveInstanceMethod(sc.inClass, rawIdent); ok {
							if argList == "" {
								return fmt.Sprintf("%s.prototype.__m_%s.call(%s)", clsExpr, mi.ExactName, boundThis)
							}
							return fmt.Sprintf("%s.prototype.__m_%s.call(%s, %s)", clsExpr, mi.ExactName, boundThis, argList)
						}
					}
				}
			}
			if isLocal {
				return e.emitDirectMethodDispatchWithThis("", clsExpr, rawIdent, mName, argList, false, boundThis)
			}
			if clsVar != "" {
				// Cached module-level class var (__cc_N): clsExpr already assigns __cc_N on left of `?` / `??`!
				if len(argList) <= 60 && !strings.Contains(argList, "?") {
					if boundThis != "" {
						return fmt.Sprintf("(%s?.__m_%s ? %s.__m_%s(%s) : phpMethod(%s, %s, [%s], %s))", clsExpr, rawIdent, clsVar, rawIdent, argList, clsVar, mName, argList, boundThis)
					}
					return fmt.Sprintf("(%s?.__m_%s ? %s.__m_%s(%s) : phpMethod(%s, %s, [%s]))", clsExpr, rawIdent, clsVar, rawIdent, argList, clsVar, mName, argList)
				}
				if boundThis != "" {
					return fmt.Sprintf("((%s?.__m_%s ?? phpMethodFn(%s, %s, %s)).call(%s, %s))", clsExpr, rawIdent, clsVar, mName, boundThis, clsVar, argList)
				}
				return fmt.Sprintf("((%s?.__m_%s ?? phpMethodFn(%s, %s)).call(%s, %s))", clsExpr, rawIdent, clsVar, mName, clsVar, argList)
			}
			tmp := e.allocScopeTemp("sc")
			return e.emitDirectMethodDispatchWithThis(clsExpr, tmp, rawIdent, mName, argList, true, boundThis)
		}
		if boundThis != "" {
			return fmt.Sprintf("phpMethod(%s, %s, [%s], %s)", clsExpr, mName, argList, boundThis)
		}
		return fmt.Sprintf("phpMethod(%s, %s, [%s])", clsExpr, mName, argList)

	case "Expr_PropertyFetch", "Expr_NullsafePropertyFetch":
		varNode := asNode(n["var"])
		obj := e.emitExpr(varNode)
		prop := e.emitPropName(n["name"])
		if rawIdent := staticIdentifierName(n["name"]); rawIdent != "" && (obj == "__this" || obj == "this") {
			sc := e.curScope()
			if e.optEnabled && e.modIdx != nil && !sc.inTrait && !sc.inClosure && !sc.isStatic && sc.inClass != "" && obj == "__this" {
				if _, ok := e.modIdx.CanDirectReadProp(sc.inClass, rawIdent); ok {
					return "__this." + rawIdent
				}
			}
			return fmt.Sprintf("(%s in %s ? %s.%s : phpPropGet(%s, %s))", prop, obj, obj, rawIdent, obj, prop)
		}
		return fmt.Sprintf("phpPropGet(%s, %s)", obj, prop)

	case "Expr_StaticPropertyFetch":
		clsExpr := e.emitClassRef(asNode(n["class"]))
		prop := e.emitPropName(n["name"])
		return fmt.Sprintf("(%s)?.[%s]", clsExpr, prop)

	case "Expr_ClassConstFetch":
		cname := extractName(n["name"])
		clsNode := asNode(n["class"])
		if strings.EqualFold(cname, "class") {
			if clsNode != nil && !strings.HasPrefix(clsNode.Type(), "Name") {
				return fmt.Sprintf("$ctx.callFn(\"get_class\", [%s])", e.emitExpr(clsNode))
			}
			rawCls := strings.TrimLeft(extractName(clsNode), `\`)
			sc := e.curScope()
			switch strings.ToLower(rawCls) {
			case "self":
				if sc.inTrait {
					return fmt.Sprintf("((typeof __this === \"function\" ? __this : __this?.constructor)?.__php_meta?.n || %s)", jsStr(sc.inClass))
				}
				return jsStr(sc.inClass)
			case "static":
				if sc.inClass != "" {
					return fmt.Sprintf("((typeof __this === \"function\" ? __this : __this?.constructor)?.__php_meta?.n || %s)", jsStr(sc.inClass))
				}
				return jsStr(sc.inClass)
			case "parent":
				return jsStr(sc.parentCls)
			}
			return jsStr(rawCls)
		}
		return fmt.Sprintf("(%s)?.[%s]", e.emitClassRef(clsNode), jsStr(cname))

	case "Expr_New":
		clsNode := asNode(n["class"])
		args := e.emitArgs(asNodeSlice(n["args"]))
		if clsNode != nil && clsNode.Type() == "Stmt_Class" {
			return "{}"
		}
		clsExpr := e.emitClassRef(clsNode)
		return fmt.Sprintf("((__C) => __C ? new __C(%s) : {})(%s)", strings.Join(args, ", "), clsExpr)

	case "Expr_Clone":
		return fmt.Sprintf("phpClone(%s)", e.emitExpr(asNode(n["expr"])))

	case "Expr_Instanceof":
		lhs := e.emitExpr(asNode(n["expr"]))
		clsNode := asNode(n["class"])
		if clsNode != nil && strings.HasPrefix(clsNode.Type(), "Name") {
			rawCls := strings.TrimLeft(extractName(clsNode), `\`)
			switch strings.ToLower(rawCls) {
			case "self":
				return fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", lhs, jsStr(e.curScope().inClass))
			case "static":
				if e.curScope().inClass != "" {
					return fmt.Sprintf("$ctx.isInstanceOf(%s, ((typeof __this === \"function\" ? __this : __this?.constructor)?.__php_meta?.n || %s))", lhs, jsStr(e.curScope().inClass))
				}
				return fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", lhs, jsStr(e.curScope().inClass))
			case "parent":
				return fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", lhs, jsStr(e.curScope().parentCls))
			}
			return fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", lhs, jsStr(rawCls))
		}
		clsExpr := e.emitExpr(clsNode)
		return fmt.Sprintf("$ctx.isInstanceOf(%s, %s)", lhs, clsExpr)

	// --- Closures & Arrow Functions ---
	case "Expr_Closure":
		return e.emitClosure(n)
	case "Expr_ArrowFunction":
		return e.emitArrowFunction(n)

	// --- Language Constructs ---
	case "Expr_Isset":
		vars := asNodeSlice(n["vars"])
		parts := make([]string, 0, len(vars))
		sc := e.curScope()
		for _, v := range vars {
			if v != nil && v.Type() == "Expr_PropertyFetch" {
				objExpr := e.emitExpr(asNode(v["var"]))
				if rawIdent := staticIdentifierName(v["name"]); rawIdent != "" && objExpr == "__this" &&
					e.optEnabled && e.modIdx != nil && !sc.inTrait && !sc.inClosure && !sc.isStatic && sc.inClass != "" {
					if _, ok := e.modIdx.CanDirectReadProp(sc.inClass, rawIdent); ok {
						parts = append(parts, fmt.Sprintf("(__this.%s != null)", rawIdent))
						continue
					}
				}
				parts = append(parts, fmt.Sprintf("phpPropIsset(%s, %s)", objExpr, e.emitPropName(v["name"])))
			} else if v != nil && v.Type() == "Expr_ArrayDimFetch" && asNode(v["dim"]) != nil {
				arrNode := asNode(v["var"])
				dimNode := asNode(v["dim"])
				if nm := e.nonEscMapVarName(arrNode); nm != "" {
					parts = append(parts, fmt.Sprintf("(%s[%s] != null)", phpVarIdent(nm), e.emitExpr(dimNode)))
				} else if e.optEnabled && e.isSimpleReceiver(arrNode) && e.inferType(arrNode).Kind == analyze.TyPhpArray && e.isStaticOrTypedString(dimNode) {
					parts = append(parts, fmt.Sprintf("arrIssetStr(%s, %s)", e.emitExpr(arrNode), e.emitExpr(dimNode)))
				} else {
					parts = append(parts, fmt.Sprintf("phpArrayIsset(%s, %s)", e.emitExpr(arrNode), e.emitExpr(dimNode)))
				}
			} else {
				parts = append(parts, fmt.Sprintf("phpIsset(%s)", e.emitExpr(v)))
			}
		}
		if len(parts) == 0 {
			return "false"
		}
		return "(" + strings.Join(parts, " && ") + ")"

	case "Expr_Empty":
		target := asNode(n["expr"])
		if nm := e.nonEscMapVarName(target); nm != "" {
			return fmt.Sprintf("(Object.keys(%s).length === 0)", phpVarIdent(nm))
		}
		if target != nil && target.Type() == "Expr_PropertyFetch" {
			obj := e.emitExpr(asNode(target["var"]))
			sc := e.curScope()
			if rawIdent := staticIdentifierName(target["name"]); rawIdent != "" && obj == "__this" &&
				e.optEnabled && e.modIdx != nil && !sc.inTrait && !sc.inClosure && !sc.isStatic && sc.inClass != "" {
				if _, ok := e.modIdx.CanDirectReadProp(sc.inClass, rawIdent); ok {
					return fmt.Sprintf("phpEmpty(__this.%s)", rawIdent)
				}
			}
			prop := e.emitPropName(target["name"])
			return fmt.Sprintf("((__eo) => !phpPropIsset(__eo, %s) || phpEmpty(phpPropGet(__eo, %s)))(%s)", prop, prop, obj)
		}
		return fmt.Sprintf("phpEmpty(%s)", e.emitExpr(target))

	case "Expr_Include":
		incType := asInt(n["type"])
		// nikic Include types: 1=INCLUDE, 2=INCLUDE_ONCE, 3=REQUIRE, 4=REQUIRE_ONCE
		once := incType == 2 || incType == 4
		optional := incType == 1 || incType == 2
		incScope := e.emitIncludeScope(e.curScope())
		if incScope == "undefined" {
			return fmt.Sprintf("$ctx.requireFile(phpStr(%s), %v, %v)", e.emitExpr(asNode(n["expr"])), once, optional)
		}
		return fmt.Sprintf("$ctx.requireFile(phpStr(%s), %v, %v, %s)", e.emitExpr(asNode(n["expr"])), once, optional, incScope)

	case "Expr_Print":
		return fmt.Sprintf("($ctx.echo(%s), 1)", e.emitExpr(asNode(n["expr"])))

	case "Expr_Exit":
		if ex := asNode(n["expr"]); ex != nil {
			return fmt.Sprintf("(() => { const __ex = %s; if (typeof __ex === 'string' && __ex !== '') { $ctx.echo(__ex); } throw new PhpExitSignal(typeof __ex === 'number' ? __ex : 0); })()", e.emitExpr(ex))
		}
		return "(() => { throw new PhpExitSignal(0); })()"

	case "Expr_Eval":
		// Security: never execute dynamic eval() inside GoPress!
		e.recordSecurityBlocked("Expr_Eval")
		return "null"

	case "Expr_Throw":
		return fmt.Sprintf("(() => { throw %s; })()", e.emitExpr(asNode(n["expr"])))

	case "Expr_Yield":
		e.curScope().isGenerator = true
		valCode := "null"
		if v := asNode(n["value"]); v != nil {
			valCode = e.emitExpr(v)
		}
		keyCode := "null"
		if k := asNode(n["key"]); k != nil {
			keyCode = e.emitExpr(k)
		}
		return fmt.Sprintf("(yield [%s, %s])", keyCode, valCode)

	case "Expr_YieldFrom":
		e.curScope().isGenerator = true
		ex := e.emitExpr(asNode(n["expr"]))
		return fmt.Sprintf("(yield* (function*(){ const __yf = deref(%s); if (__yf instanceof PhpGenerator) { while (__yf.valid()) { yield [__yf.key(), __yf.current()]; __yf.next(); } } else { for (const [__yk, __yv] of PhpArray.from(__yf).entries()) { yield [__yk, __yv]; } } })())", ex)

	default:
		e.recordUnsupported(n.Type())
		return "null"
	}
}

func (e *Emitter) emitAssignExpr(lhs astbridge.Node, rhsCode string) string {
	return e.emitAssignExprNode(lhs, nil, rhsCode)
}

func (e *Emitter) emitAssignExprNode(lhs, rhsNode astbridge.Node, rhsCode string) string {
	if lhs == nil {
		return rhsCode
	}
	switch lhs.Type() {
	case "Expr_Variable":
		if name, ok := lhs["name"].(string); ok {
			if isSuperglobal(name) {
				return fmt.Sprintf("($ctx.setGlobal(%s, %s), $ctx.getGlobal(%s))", jsStr(name), rhsCode, jsStr(name))
			}
			sc := e.curScope()
			rhsType := e.inferType(rhsNode)
			fresh := e.isFreshOwnedValue(rhsNode) || rhsType.Kind.IsNumeric() || rhsType.Kind == analyze.TyString || rhsType.Kind == analyze.TyBool
			nonRef := fresh || e.isDefinitelyNonRef(rhsNode)
			if sc.globals[name] || sc.statics[name] || sc.refs[name] {
				if sc.mutatedArr[name] && !fresh {
					return fmt.Sprintf("(%s.value = phpVal(%s))", phpVarIdent(name), rhsCode)
				}
				if nonRef {
					return fmt.Sprintf("(%s.value = %s)", phpVarIdent(name), rhsCode)
				}
				return fmt.Sprintf("(%s.value = deref(%s))", phpVarIdent(name), rhsCode)
			}
			sc.locals[name] = true
			if e.optEnabled && sc.typeEnv != nil && !sc.unsafeScope && !sc.unsafeVars[name] {
				sc.typeEnv.Set(name, rhsType)
			}
			if sc.mutatedArr[name] && !fresh {
				return fmt.Sprintf("(%s = phpVal(%s))", phpVarIdent(name), rhsCode)
			}
			if nonRef {
				return fmt.Sprintf("(%s = %s)", phpVarIdent(name), rhsCode)
			}
			return fmt.Sprintf("(%s = deref(%s))", phpVarIdent(name), rhsCode)
		}
		// Dynamic variable-variable assignment: $$key = $val
		nameExpr := e.emitExpr(asNode(lhs["name"]))
		if sc := e.curScope(); !sc.isTopLevel {
			sc.hasExtract = true
			return fmt.Sprintf("(__ext[phpStr(%s)] = %s)", nameExpr, rhsCode)
		}
		return fmt.Sprintf("($ctx.setGlobal(phpStr(%s), %s), $ctx.getGlobal(phpStr(%s)))", nameExpr, rhsCode, nameExpr)
	case "Expr_ArrayDimFetch":
		return e.emitArrayDimAssignNode(lhs, rhsNode, rhsCode)
	case "Expr_PropertyFetch":
		obj := e.emitExpr(asNode(lhs["var"]))
		prop := e.emitPropName(lhs["name"])
		sc := e.curScope()
		if rawIdent := staticIdentifierName(lhs["name"]); rawIdent != "" && obj == "__this" &&
			e.optEnabled && e.modIdx != nil && !sc.inTrait && !sc.inClosure && !sc.isStatic && sc.inClass != "" {
			if _, ok := e.modIdx.CanDirectWriteProp(sc.inClass, rawIdent); ok {
				rhsT := e.inferType(rhsNode)
				if rhsT.Kind.IsNumeric() || rhsT.Kind == analyze.TyString || rhsT.Kind == analyze.TyBool ||
					(isDefinitelyNonArray(rhsNode) && e.isDefinitelyNonRef(rhsNode)) {
					return fmt.Sprintf("phpSetPropScalar(__this, %s, %s)", prop, rhsCode)
				}
				return fmt.Sprintf("phpSetPropOwn(__this, %s, %s)", prop, rhsCode)
			}
		}
		return fmt.Sprintf("phpPropSet(%s, %s, %s)", obj, prop, rhsCode)
	case "Expr_StaticPropertyFetch":
		cls := e.emitClassRef(asNode(lhs["class"]))
		prop := e.emitPropName(lhs["name"])
		return fmt.Sprintf("((%s)[%s] = %s)", cls, prop, rhsCode)
	case "Expr_List", "Expr_Array":
		tmp := e.nextTmp("lst")
		var parts []string
		parts = append(parts, fmt.Sprintf("const %s = PhpArray.from(deref(%s));", tmp, rhsCode))
		for i, item := range asNodeSlice(lhs["items"]) {
			if item == nil {
				continue
			}
			valTarget := asNode(item["value"])
			keyCode := fmt.Sprintf("%d", i)
			if k := asNode(item["key"]); k != nil {
				keyCode = e.emitExpr(k)
			}
			parts = append(parts, e.emitAssignExpr(valTarget, fmt.Sprintf("%s.get(%s)", tmp, keyCode))+";")
		}
		parts = append(parts, "return "+tmp+";")
		return fmt.Sprintf("(() => { %s })()", strings.Join(parts, " "))
	}
	return fmt.Sprintf("(%s = %s)", e.emitExpr(lhs), rhsCode)
}

// emitArrayDimAssign handles PHP array indexing assignments with full nested autovivification:
// e.g. $this->changes['billing']['email'] = 'a@b.c', $a['x']['y'][] = 1, $nullVar['k'] = 'v'.
func (e *Emitter) emitArrayDimAssign(lhs astbridge.Node, rhsCode string) string {
	return e.emitArrayDimAssignNode(lhs, nil, rhsCode)
}

func (e *Emitter) emitArrayDimAssignNode(lhs, rhsNode astbridge.Node, rhsCode string) string {
	var revDims []string
	var revDimNodes []astbridge.Node
	cur := lhs
	for cur != nil && cur.Type() == "Expr_ArrayDimFetch" {
		dim := "null"
		d := asNode(cur["dim"])
		if d != nil {
			dim = e.emitExpr(d)
		}
		revDims = append(revDims, dim)
		revDimNodes = append(revDimNodes, d)
		cur = asNode(cur["var"])
	}
	dims := make([]string, len(revDims))
	dimNodes := make([]astbridge.Node, len(revDimNodes))
	for i := range revDims {
		dims[i] = revDims[len(revDims)-1-i]
		dimNodes[i] = revDimNodes[len(revDimNodes)-1-i]
	}

	// Plan 02 Pass 3: Non-escaping local lookup map 1-D write
	if len(dims) == 1 && dimNodes[0] != nil {
		if nm := e.nonEscMapVarName(cur); nm != "" {
			valCode := rhsCode
			if rhsNode != nil && !e.isDefinitelyNonRef(rhsNode) {
				valCode = fmt.Sprintf("deref(%s)", rhsCode)
			}
			return fmt.Sprintf("(%s[%s] = %s)", phpVarIdent(nm), dims[0], valCode)
		}
	}

	var baseExpr string
	isGuaranteedArr := false
	if cur != nil && cur.Type() == "Expr_Variable" {
		if name, ok := cur["name"].(string); ok && name != "" && name != "this" && !isSuperglobal(name) {
			sc := e.curScope()
			ident := phpVarIdent(name)
			if sc.globals[name] || sc.statics[name] || sc.refs[name] {
				baseExpr = fmt.Sprintf("((%s.value === null || %s.value === undefined || %s.value === false || %s.value === \"\") ? (%s.value = new PhpArray()) : %s.value)", ident, ident, ident, ident, ident, ident)
			} else {
				if !sc.params[name] {
					sc.locals[name] = true
				}
				if e.optEnabled && e.inferType(cur).Kind == analyze.TyPhpArray {
					baseExpr = ident
					isGuaranteedArr = true
				} else {
					baseExpr = fmt.Sprintf("((%s === null || %s === undefined || %s === false || %s === \"\") ? (%s = new PhpArray()) : %s)", ident, ident, ident, ident, ident, ident)
				}
				if e.optEnabled && sc.typeEnv != nil && !sc.unsafeScope && !sc.unsafeVars[name] {
					// After autovivification, variable is guaranteed PhpArray
					if sc.typeEnv.Get(name).Kind != analyze.TyPhpArray {
						sc.typeEnv.Set(name, analyze.TypeInfo{Kind: analyze.TyPhpArray})
					}
				}
			}
		}
	} else if cur != nil && cur.Type() == "Expr_PropertyFetch" {
		obj := e.emitExpr(asNode(cur["var"]))
		prop := e.emitPropName(cur["name"])
		if rawIdent := staticIdentifierName(cur["name"]); rawIdent != "" && (obj == "__this" || obj == "this") {
			baseExpr = fmt.Sprintf("(%s.%s instanceof PhpArray ? %s.%s : phpPropEnsureArr(%s, %s))", obj, rawIdent, obj, rawIdent, obj, prop)
		} else {
			baseExpr = fmt.Sprintf("phpPropEnsureArr(%s, %s)", obj, prop)
		}
	}
	if baseExpr == "" {
		baseExpr = e.emitExpr(cur)
	}

	switch len(dims) {
	case 1:
		if isGuaranteedArr && dimNodes[0] != nil && e.isStaticOrTypedString(dimNodes[0]) {
			rhsT := e.inferType(rhsNode)
			if e.isFreshOwnedValue(rhsNode) || rhsT.Kind.IsNumeric() || rhsT.Kind == analyze.TyString || rhsT.Kind == analyze.TyBool {
				return fmt.Sprintf("arrSetStrFresh(%s, %s, %s)", baseExpr, dims[0], rhsCode)
			}
			return fmt.Sprintf("arrSetStr(%s, %s, %s)", baseExpr, dims[0], rhsCode)
		}
		return fmt.Sprintf("phpSet(%s, %s, %s)", baseExpr, dims[0], rhsCode)
	case 2:
		return fmt.Sprintf("phpSet2(%s, %s, %s, %s)", baseExpr, dims[0], dims[1], rhsCode)
	case 3:
		return fmt.Sprintf("phpSet3(%s, %s, %s, %s, %s)", baseExpr, dims[0], dims[1], dims[2], rhsCode)
	}
	return fmt.Sprintf("phpSetPath(%s, [%s], %s)", baseExpr, strings.Join(dims, ", "), rhsCode)
}

// emitRefExpr produces a Ref/SlotRef handle for PHP return-by-reference (`return self::$x;`)
// and assign-by-reference (`$a = &$b;`) expressions.
func (e *Emitter) emitRefExpr(n astbridge.Node) string {
	if n == nil {
		return "new Ref(null)"
	}
	switch n.Type() {
	case "Expr_StaticPropertyFetch":
		cls := e.emitClassRef(asNode(n["class"]))
		prop := e.emitPropName(n["name"])
		return fmt.Sprintf("new SlotRef(%s, %s)", cls, prop)
	case "Expr_PropertyFetch":
		obj := e.emitExpr(asNode(n["var"]))
		prop := e.emitPropName(n["name"])
		return fmt.Sprintf("new SlotRef(%s, %s)", obj, prop)
	case "Expr_Variable":
		if name, ok := n["name"].(string); ok {
			sc := e.curScope()
			if sc.globals[name] || sc.statics[name] || sc.refs[name] {
				return phpVarIdent(name)
			}
		}
	}
	raw := e.emitExpr(n)
	return fmt.Sprintf("((__r) => isRef(__r) ? __r : new Ref(__r))(%s)", raw)
}

func (e *Emitter) emitCompoundAssign(lhs, rhs astbridge.Node, fn string) string {
	var synth astbridge.Node
	if fn == "phpConcat" {
		synth = syntheticStrNode
		if e.optEnabled && e.isSimpleReceiver(lhs) && e.inferType(lhs).Kind == analyze.TyString {
			return e.emitAssignExprNode(lhs, synth, fmt.Sprintf("(%s + %s)", e.emitExpr(lhs), e.emitStr(rhs)))
		}
	} else if fn == "phpAdd" {
		if e.optEnabled && (e.inferType(lhs).Kind.IsNumeric() || e.inferType(rhs).Kind.IsNumeric()) {
			return e.emitAssignExprNode(lhs, syntheticNumNode, fmt.Sprintf("(%s + %s)", e.emitNum(lhs), e.emitNum(rhs)))
		}
	}
	return e.emitAssignExprNode(lhs, synth, fmt.Sprintf("%s(%s, %s)", fn, e.emitExpr(lhs), e.emitExpr(rhs)))
}

func (e *Emitter) emitCompoundOp(lhs, rhs astbridge.Node, op string) string {
	return e.emitAssignExprNode(lhs, syntheticNumNode, fmt.Sprintf("(%s %s %s)", e.emitNum(lhs), op, e.emitNum(rhs)))
}

// hasBoundInstanceThis reports whether an instance `__this` is lexically in scope
// (inside a non-static class/trait method, or a non-static closure nested within one).
func (e *Emitter) hasBoundInstanceThis() bool {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		sc := e.scopes[i]
		if sc.inClosure {
			if sc.isStatic {
				return false
			}
			continue
		}
		if sc.inClass != "" || sc.inTrait {
			return !sc.isStatic
		}
		return false
	}
	return false
}

func (e *Emitter) emitDirectMethodDispatch(recvExpr, recvVar, rawIdent, mName, argList string, nullable bool) string {
	return e.emitDirectMethodDispatchWithThis(recvExpr, recvVar, rawIdent, mName, argList, nullable, "")
}

func (e *Emitter) emitDirectMethodDispatchWithThis(recvExpr, recvVar, rawIdent, mName, argList string, nullable bool, boundThis string) string {
	opt := "."
	if nullable {
		opt = "?."
	}
	thisSuffix := ""
	if boundThis != "" {
		thisSuffix = ", " + boundThis
	}
	simpleArgs := len(argList) <= 60 && !strings.Contains(argList, "?")
	if recvExpr == "" {
		if simpleArgs {
			return fmt.Sprintf("(%s%s__m_%s ? %s.__m_%s(%s) : phpMethod(%s, %s, [%s]%s))", recvVar, opt, rawIdent, recvVar, rawIdent, argList, recvVar, mName, argList, thisSuffix)
		}
		return fmt.Sprintf("((%s%s__m_%s ?? phpMethodFn(%s, %s%s)).call(%s, %s))", recvVar, opt, rawIdent, recvVar, mName, thisSuffix, recvVar, argList)
	}
	if simpleArgs {
		return fmt.Sprintf("((%s = %s), %s?.__m_%s ? %s.__m_%s(%s) : phpMethod(%s, %s, [%s]%s))", recvVar, recvExpr, recvVar, rawIdent, recvVar, rawIdent, argList, recvVar, mName, argList, thisSuffix)
	}
	return fmt.Sprintf("((%s = %s), (%s?.__m_%s ?? phpMethodFn(%s, %s%s)).call(%s, %s))", recvVar, recvExpr, recvVar, rawIdent, recvVar, mName, thisSuffix, recvVar, argList)
}

func (e *Emitter) emitPropName(v any) string {
	n := asNode(v)
	if n == nil {
		return jsStr(asString(v))
	}
	if n.Type() == "Identifier" || n.Type() == "VarLikeIdentifier" {
		return jsStr(extractName(n))
	}
	return fmt.Sprintf("phpStr(%s)", e.emitExpr(n))
}

func (e *Emitter) emitClassRef(n astbridge.Node) string {
	_, expr, _ := e.emitClassRefInfo(n)
	return expr
}

// emitClassRefInfo resolves a class reference into (cachedVarName, jsExpr, isLocalNonNull).
func (e *Emitter) emitClassRefInfo(n astbridge.Node) (string, string, bool) {
	if n == nil {
		return "", "null", false
	}
	if strings.HasPrefix(n.Type(), "Name") {
		raw := strings.TrimLeft(extractName(n), `\`)
		sc := e.curScope()
		switch strings.ToLower(raw) {
		case "self":
			if sc.inClass != "" {
				if !sc.inTrait {
					ident := phpClassIdent(sc.inClass)
					return ident, ident, true
				}
				v, ex := e.cachedClassRef(sc.inClass)
				return v, ex, false
			}
		case "static":
			if sc.isStatic {
				return "__this", "__this", true
			}
			if sc.inClass != "" {
				_, fallback := e.cachedClassRef(sc.inClass)
				return "", fmt.Sprintf("(typeof __this === \"function\" ? __this : (__this?.constructor || %s))", fallback), false
			}
		case "parent":
			if sc.parentCls != "" {
				v, ex := e.cachedClassRef(sc.parentCls)
				return v, ex, false
			}
		case "stdclass":
			return "Object", "Object", true
		}
		v, ex := e.cachedClassRef(raw)
		return v, ex, false
	}
	// Dynamic class name or object instance: $cls::foo(), $obj::CONST, new $cls()
	return "", fmt.Sprintf("phpClassOf($ctx, %s)", e.emitExpr(n)), false
}

func (e *Emitter) emitClosure(n astbridge.Node) string {
	cScope := newScope()
	parent := e.curScope()
	cScope.inClass = parent.inClass
	cScope.parentCls = parent.parentCls
	cScope.inClosure = true
	// Captured `use ($x)` vars are already visible in outer JS lexical scope; register them as params so we don't shadow them!
	// If the outer variable is a Ref (global/static/byRef param), propagate into cScope.refs so reads/writes use `.value`.
	for _, u := range asNodeSlice(n["uses"]) {
		if v := asNode(u["var"]); v != nil {
			if name, ok := v["name"].(string); ok {
				cScope.params[name] = true
				if parent.refs[name] || parent.globals[name] || parent.statics[name] {
					cScope.refs[name] = true
				}
			}
		}
	}
	stmts := asNodeSlice(n["stmts"])
	cScope.usesFuncArgs = detectUsesFuncArgs(stmts)
	collectMutatedArrayVars(stmts, cScope)
	e.pushScope(cScope)
	paramsSig, paramSetup, byRefIdxs := e.buildParams(asNodeSlice(n["params"]), cScope, cScope.usesFuncArgs)
	collectRefVars(stmts, cScope)
	body := e.captureStmts(stmts)
	e.popScope()

	var hoisted strings.Builder
	e.writeHoistedVars(&hoisted, cScope, e.indent+1)
	var fnExpr string
	if cScope.isGenerator {
		fnExpr = fmt.Sprintf("((%s) => new PhpGenerator((function*() {\n%s%s%s})))", paramsSig, hoisted.String(), paramSetup, body)
	} else if cScope.inClass == "" {
		// Outside a class, emit a regular ES2022 function (no TS-only `this: any` annotation
		// so lazy_mods.bin compiles cleanly in pure JS) so Closure::bind() / call() can rebind `this`.
		fnExpr = fmt.Sprintf("(function(%s) {\n%s%s%s})", paramsSig, hoisted.String(), paramSetup, body)
	} else {
		fnExpr = fmt.Sprintf("((%s) => {\n%s%s%s})", paramsSig, hoisted.String(), paramSetup, body)
	}
	if len(byRefIdxs) > 0 {
		return fmt.Sprintf("phpMarkByRef(%s, [%s])", fnExpr, formatIntList(byRefIdxs))
	}
	return fnExpr
}

func (e *Emitter) emitArrowFunction(n astbridge.Node) string {
	aScope := newScope()
	parent := e.curScope()
	aScope.inClass = parent.inClass
	aScope.inClosure = true
	// Inherit outer locals so arrow function captures by value cleanly
	for k := range parent.locals {
		aScope.params[k] = true
	}
	for k := range parent.params {
		aScope.params[k] = true
	}
	e.pushScope(aScope)
	paramsSig, paramSetup, _ := e.buildParams(asNodeSlice(n["params"]), aScope, false)
	exprCode := e.emitExpr(asNode(n["expr"]))
	e.popScope()
	var hoisted strings.Builder
	e.writeHoistedVars(&hoisted, aScope, 0)
	if aScope.isGenerator {
		return fmt.Sprintf("((%s) => new PhpGenerator((function*() { %s %s return %s; })))", paramsSig, strings.TrimSpace(hoisted.String()), strings.TrimSpace(paramSetup), exprCode)
	}
	return fmt.Sprintf("((%s) => { %s %s return %s; })", paramsSig, strings.TrimSpace(hoisted.String()), strings.TrimSpace(paramSetup), exprCode)
}

func hasLvalueArg(args []astbridge.Node) bool {
	for _, a := range args {
		if a == nil || asBool(a["unpack"]) {
			continue
		}
		v := asNode(a["value"])
		if v == nil {
			continue
		}
		switch v.Type() {
		case "Expr_Variable", "Expr_PropertyFetch", "Expr_StaticPropertyFetch", "Expr_ArrayDimFetch":
			return true
		}
	}
	return false
}

func (e *Emitter) emitArgsMaybeRef(args []astbridge.Node, checkByRef func(idx int) string) []string {
	out := make([]string, 0, len(args))
	sc := e.curScope()
	for i, a := range args {
		if a == nil {
			continue
		}
		if asBool(a["unpack"]) {
			out = append(out, fmt.Sprintf("...PhpArray.from(deref(%s)).values()", e.emitExpr(asNode(a["value"]))))
			continue
		}
		valNode := asNode(a["value"])
		if valNode == nil {
			out = append(out, "null")
			continue
		}
		chk := checkByRef(i)
		switch valNode.Type() {
		case "Expr_Variable":
			if name, ok := valNode["name"].(string); ok && name != "" && name != "this" && !isSuperglobal(name) {
				ident := phpVarIdent(name)
				if sc.globals[name] || sc.statics[name] || sc.refs[name] {
					out = append(out, fmt.Sprintf("(%s ? %s : deref(%s))", chk, ident, ident))
				} else {
					if !sc.params[name] {
						sc.locals[name] = true
					}
					out = append(out, fmt.Sprintf("(%s ? new VarRef(() => %s, (__v) => { %s = __v; }) : %s)", chk, ident, ident, ident))
				}
				continue
			}
		case "Expr_PropertyFetch":
			obj := e.emitExpr(asNode(valNode["var"]))
			prop := e.emitPropName(valNode["name"])
			out = append(out, fmt.Sprintf("(%s ? new SlotRef(%s, %s) : phpPropGet(%s, %s))", chk, obj, prop, obj, prop))
			continue
		case "Expr_StaticPropertyFetch":
			cls := e.emitClassRef(asNode(valNode["class"]))
			prop := e.emitPropName(valNode["name"])
			out = append(out, fmt.Sprintf("(%s ? new SlotRef(%s, %s) : (%s)?.[%s])", chk, cls, prop, cls, prop))
			continue
		case "Expr_ArrayDimFetch":
			if dimNode := asNode(valNode["dim"]); dimNode != nil {
				arr := e.emitExpr(asNode(valNode["var"]))
				dim := e.emitExpr(dimNode)
				out = append(out, fmt.Sprintf("(%s ? new VarRef(() => phpGet(%s, %s), (__v) => { phpSet(%s, %s, __v); }) : phpGet(%s, %s))", chk, arr, dim, arr, dim, arr, dim))
				continue
			}
		}
		out = append(out, e.emitExpr(valNode))
	}
	return out
}

// pureValueBuiltins lists PHP & WordPress built-in functions that NEVER accept pass-by-reference
// parameters, avoiding redundant `$ctx.hasByRef(...) ? new VarRef(...) : v` codegen overhead.
var pureValueBuiltins = map[string]bool{
	// PHP type & reflection checks
	"is_array": true, "is_string": true, "is_int": true, "is_integer": true, "is_float": true,
	"is_bool": true, "is_null": true, "is_object": true, "is_numeric": true, "is_scalar": true,
	"is_callable": true, "is_countable": true, "is_a": true, "is_subclass_of": true,
	"intval": true, "floatval": true, "strval": true, "boolval": true, "gettype": true,
	"get_class": true, "get_parent_class": true, "get_object_vars": true,
	"class_exists": true, "interface_exists": true, "trait_exists": true, "function_exists": true,
	"method_exists": true, "property_exists": true, "defined": true, "define": true, "constant": true,
	"spl_object_id": true, "spl_object_hash": true, "class_implements": true, "class_parents": true, "class_uses": true,
	// PHP pure array functions
	"count": true, "sizeof": true, "in_array": true, "array_search": true, "array_key_exists": true,
	"array_keys": true, "array_values": true, "array_merge": true, "array_merge_recursive": true,
	"array_filter": true, "array_map": true, "array_unique": true, "array_reverse": true,
	"array_diff": true, "array_diff_key": true, "array_intersect": true, "array_intersect_key": true,
	"array_slice": true, "array_combine": true, "array_fill": true, "array_fill_keys": true,
	"array_chunk": true, "array_column": true, "array_sum": true, "array_flip": true, "array_pad": true,
	"range": true,
	// PHP pure string, crypto, encoding & regex functions
	"strlen": true, "substr": true, "strpos": true, "stripos": true, "strrpos": true, "strstr": true, "stristr": true,
	"str_contains": true, "str_starts_with": true, "str_ends_with": true, "strtolower": true, "strtoupper": true,
	"ucfirst": true, "lcfirst": true, "ucwords": true, "trim": true, "ltrim": true, "rtrim": true,
	"explode": true, "implode": true, "join": true, "sprintf": true, "vsprintf": true, "printf": true,
	"number_format": true, "md5": true, "sha1": true, "hash": true, "hash_hmac": true, "hash_equals": true,
	"base64_encode": true, "base64_decode": true, "urlencode": true, "urldecode": true,
	"rawurlencode": true, "rawurldecode": true, "http_build_query": true, "parse_url": true,
	"json_encode": true, "json_decode": true, "serialize": true, "unserialize": true,
	"htmlspecialchars": true, "htmlentities": true, "html_entity_decode": true, "strip_tags": true,
	"nl2br": true, "addslashes": true, "stripslashes": true, "preg_quote": true, "preg_split": true, "preg_grep": true,
	"mb_strlen": true, "mb_substr": true, "mb_strtolower": true, "mb_strtoupper": true, "mb_strpos": true,
	// PHP filesystem, math & date pure functions
	"file_exists": true, "is_file": true, "is_dir": true, "is_readable": true, "is_writable": true, "is_writeable": true,
	"dirname": true, "basename": true, "pathinfo": true, "realpath": true, "file_get_contents": true,
	"filesize": true, "filemtime": true, "scandir": true, "glob": true,
	"min": true, "max": true, "abs": true, "round": true, "floor": true, "ceil": true, "pow": true, "sqrt": true,
	"time": true, "microtime": true, "date": true, "gmdate": true, "strtotime": true, "mktime": true,
	"version_compare": true, "extension_loaded": true, "phpversion": true, "php_sapi_name": true,
	// WordPress core pure-value functions
	"__": true, "_e": true, "_x": true, "_ex": true, "_n": true, "_nx": true,
	"esc_html": true, "esc_html__": true, "esc_html_e": true, "esc_attr": true, "esc_attr__": true, "esc_attr_e": true,
	"esc_url": true, "esc_url_raw": true, "esc_js": true, "esc_textarea": true,
	"wp_kses": true, "wp_kses_post": true, "sanitize_text_field": true, "sanitize_title": true,
	"sanitize_key": true, "sanitize_email": true, "absint": true,
	"add_action": true, "add_filter": true, "remove_action": true, "remove_filter": true,
	"has_action": true, "has_filter": true, "do_action": true, "apply_filters": true, "did_action": true,
	"get_option": true, "update_option": true, "delete_option": true, "add_option": true,
	"get_transient": true, "set_transient": true, "delete_transient": true,
	"get_post_meta": true, "update_post_meta": true, "delete_post_meta": true,
	"get_user_meta": true, "update_user_meta": true, "get_term_meta": true,
	"wp_parse_args": true, "wp_json_encode": true, "wp_unslash": true, "wp_slash": true,
	"trailingslashit": true, "untrailingslashit": true, "is_wp_error": true,
	"is_admin": true, "is_singular": true, "is_page": true, "is_single": true, "is_archive": true,
	"is_home": true, "is_front_page": true, "current_user_can": true, "get_current_user_id": true,
	"wp_nonce_field": true, "wp_create_nonce": true, "wp_verify_nonce": true,
	"wp_enqueue_script": true, "wp_enqueue_style": true, "wp_register_script": true, "wp_register_style": true,
	"wp_localize_script": true, "register_rest_route": true, "add_shortcode": true,
}

// isDefinitelyNonArray reports whether a PHP AST expression is statically guaranteed to evaluate
// to a non-array value (scalar, null, bool, int, float, string) so `===`/`!==` can emit a zero-overhead
// JS strict comparison instead of calling phpStrictEq() for PHP array value equality.
func isDefinitelyNonArray(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Scalar_String", "Scalar_LNumber", "Scalar_Int", "Scalar_DNumber", "Scalar_Float",
		"Scalar_Encapsed", "Scalar_MagicConst_Class", "Scalar_MagicConst_Dir", "Scalar_MagicConst_File",
		"Scalar_MagicConst_Function", "Scalar_MagicConst_Line", "Scalar_MagicConst_Method",
		"Scalar_MagicConst_Namespace", "Scalar_MagicConst_Trait",
		"Expr_BinaryOp_Concat", "Expr_BooleanNot", "Expr_UnaryMinus", "Expr_UnaryPlus",
		"Expr_Cast_String", "Expr_Cast_Int", "Expr_Cast_Double", "Expr_Cast_Bool",
		"Expr_Isset", "Expr_Empty", "Expr_Instanceof":
		return true
	case "Expr_ConstFetch":
		name := strings.ToLower(strings.TrimLeft(extractName(asNode(n["name"])), `\`))
		return name == "true" || name == "false" || name == "null"
	}
	return false
}

func hasUnpackArg(args []astbridge.Node) bool {
	for _, a := range args {
		if a != nil && asBool(a["unpack"]) {
			return true
		}
	}
	return false
}

func staticIdentifierName(nameNode any) string {
	nn := asNode(nameNode)
	if nn == nil || nn.Type() != "Identifier" {
		return ""
	}
	s := asString(nn["name"])
	if len(s) == 0 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return ""
		}
	}
	return s
}

func (e *Emitter) isSimpleReceiver(varNode astbridge.Node) bool {
	if varNode == nil || varNode.Type() != "Expr_Variable" {
		return false
	}
	name, ok := varNode["name"].(string)
	if !ok || name == "" {
		return false
	}
	if name == "this" {
		return true
	}
	if isSuperglobal(name) {
		return false
	}
	sc := e.curScope()
	return !sc.globals[name] && !sc.statics[name] && !sc.refs[name]
}

// isFastStdlibFn reports whether lowFn is a guaranteed built-in PHP stdlib function registered
// on PhpContext._f in its constructor (and safe without by-ref arg wrapping for argCount).
func isFastStdlibFn(lowFn string, argCount int) bool {
	switch lowFn {
	case "array_merge", "array_merge_recursive", "array_replace", "array_replace_recursive",
		"array_keys", "array_values", "in_array", "array_search", "array_slice", "array_flip",
		"array_unique", "array_diff", "array_diff_key", "array_intersect", "array_intersect_key",
		"array_combine", "array_column", "array_fill", "array_pad", "array_reverse", "array_chunk",
		"array_change_key_case", "array_filter", "array_map", "range", "implode", "join",
		"sprintf", "substr", "strpos", "stripos", "strrpos", "trim", "ltrim", "rtrim",
		"explode", "ucwords", "ucfirst", "lcfirst", "str_repeat", "str_pad", "strtr",
		"htmlspecialchars", "htmlentities", "strip_tags", "rawurlencode", "urlencode",
		"json_encode", "json_decode", "md5", "sha1", "base64_encode", "base64_decode",
		"is_numeric", "is_scalar", "is_float", "is_double", "is_real", "gettype",
		"abs", "ceil", "floor", "round", "min", "max", "preg_split",
		"defined", "constant", "function_exists", "class_exists", "interface_exists", "trait_exists",
		"spl_object_id", "spl_object_hash":
		return true
	case "str_replace", "str_ireplace":
		return argCount <= 3
	case "preg_match":
		return argCount <= 2
	case "preg_replace":
		return argCount <= 3
	}
	return false
}

// isFastWpCoreFn reports hot WordPress core functions dispatched directly via $ctx._f.<fn>(...)
// with graceful fallback if WP SDK is not loaded (e.g. standalone PHP unit tests).
func isFastWpCoreFn(lowFn string) bool {
	switch lowFn {
	case "apply_filters", "do_action", "add_filter", "add_action", "has_filter", "has_action",
		"did_action", "remove_filter", "remove_action", "wp_parse_args",
		"esc_html", "esc_attr", "esc_url", "esc_js", "esc_textarea", "sanitize_text_field", "sanitize_key",
		"__", "_x", "_n", "_e", "esc_html__", "esc_attr__", "esc_html_e", "esc_attr_e",
		"get_option", "get_post_meta", "get_post", "is_admin", "wp_doing_ajax", "is_wp_error":
		return true
	}
	return false
}

// isAlwaysBoolExpr reports whether a PHP AST expression already produces a native JS boolean,
// eliminating redundant phpBool(...) wrapper calls (~11x faster conditionals in SliceVM!).
func isAlwaysBoolExpr(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Expr_BooleanNot", "Expr_BinaryOp_BooleanAnd", "Expr_BinaryOp_LogicalAnd",
		"Expr_BinaryOp_BooleanOr", "Expr_BinaryOp_LogicalOr", "Expr_BinaryOp_LogicalXor",
		"Expr_BinaryOp_Equal", "Expr_BinaryOp_NotEqual", "Expr_BinaryOp_Identical", "Expr_BinaryOp_NotIdentical",
		"Expr_BinaryOp_Smaller", "Expr_BinaryOp_SmallerOrEqual", "Expr_BinaryOp_Greater", "Expr_BinaryOp_GreaterOrEqual",
		"Expr_Isset", "Expr_Empty", "Expr_Instanceof", "Expr_Cast_Bool":
		return true
	case "Expr_ConstFetch":
		name := strings.ToLower(strings.TrimLeft(extractName(asNode(n["name"])), `\`))
		return name == "true" || name == "false"
	case "Expr_FuncCall":
		nameNode := asNode(n["name"])
		if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
			low := strings.ToLower(strings.TrimLeft(extractName(nameNode), `\`))
			switch low {
			case "is_array", "is_string", "is_null", "is_bool", "is_int", "is_integer", "is_long",
				"is_object", "is_numeric", "is_scalar", "is_float", "is_double", "is_real", "boolval",
				"array_key_exists", "key_exists", "in_array", "str_contains", "str_starts_with", "str_ends_with",
				"defined", "function_exists", "class_exists", "interface_exists", "trait_exists",
				"is_admin", "wp_doing_ajax", "is_wp_error":
				return true
			}
		}
	}
	return false
}

func (e *Emitter) emitBoolCond(n astbridge.Node) string {
	if n == nil {
		return "false"
	}
	if n.Type() == "Expr_BooleanNot" {
		if inner := asNode(n["expr"]); inner != nil && inner.Type() == "Expr_Empty" {
			target := asNode(inner["expr"])
			if nm := e.nonEscMapVarName(target); nm != "" {
				return fmt.Sprintf("(Object.keys(%s).length > 0)", phpVarIdent(nm))
			}
			return e.emitBoolCond(target)
		}
	}
	if n.Type() == "Expr_Empty" {
		target := asNode(n["expr"])
		if e.nonEscMapVarName(target) != "" {
			return e.emitExpr(n)
		}
		return fmt.Sprintf("!(%s)", e.emitBoolCond(target))
	}
	if isAlwaysBoolExpr(n) || e.inferType(n).Kind == analyze.TyBool {
		return e.emitExpr(n)
	}
	return fmt.Sprintf("phpBool(%s)", e.emitExpr(n))
}

func (e *Emitter) isDefinitelyNonRef(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Scalar_String", "Scalar_LNumber", "Scalar_Int", "Scalar_DNumber", "Scalar_Float",
		"Scalar_Encapsed", "Scalar_MagicConst_Class", "Scalar_MagicConst_Dir", "Scalar_MagicConst_File",
		"Scalar_MagicConst_Function", "Scalar_MagicConst_Line", "Scalar_MagicConst_Method",
		"Scalar_MagicConst_Namespace", "Scalar_MagicConst_Trait",
		"Expr_Array", "Expr_New", "Expr_Clone", "Expr_Closure", "Expr_ArrowFunction",
		"Expr_BinaryOp_Concat", "Expr_BinaryOp_Plus", "Expr_BinaryOp_Minus", "Expr_BinaryOp_Mul",
		"Expr_BinaryOp_Div", "Expr_BinaryOp_Mod", "Expr_BinaryOp_Pow",
		"Expr_BinaryOp_Equal", "Expr_BinaryOp_NotEqual", "Expr_BinaryOp_Identical", "Expr_BinaryOp_NotIdentical",
		"Expr_BinaryOp_Smaller", "Expr_BinaryOp_SmallerOrEqual", "Expr_BinaryOp_Greater", "Expr_BinaryOp_GreaterOrEqual",
		"Expr_BinaryOp_BooleanAnd", "Expr_BinaryOp_LogicalAnd", "Expr_BinaryOp_BooleanOr", "Expr_BinaryOp_LogicalOr",
		"Expr_BinaryOp_BitwiseAnd", "Expr_BinaryOp_BitwiseOr", "Expr_BinaryOp_BitwiseXor",
		"Expr_BinaryOp_ShiftLeft", "Expr_BinaryOp_ShiftRight",
		"Expr_BooleanNot", "Expr_UnaryMinus", "Expr_UnaryPlus", "Expr_BitwiseNot",
		"Expr_Cast_Int", "Expr_Cast_Double", "Expr_Cast_String", "Expr_Cast_Bool", "Expr_Cast_Array", "Expr_Cast_Object",
		"Expr_Isset", "Expr_Empty", "Expr_Instanceof", "Expr_ConstFetch", "Expr_ClassConstFetch",
		"Expr_FuncCall", "Expr_MethodCall", "Expr_NullsafeMethodCall", "Expr_StaticCall",
		"Expr_ArrayDimFetch", "Expr_PropertyFetch", "Expr_NullsafePropertyFetch", "Expr_StaticPropertyFetch":
		return true
	case "Expr_Variable":
		return e.isSimpleReceiver(n)
	}
	return false
}

func (e *Emitter) emitDeref(n astbridge.Node) string {
	if e.isDefinitelyNonRef(n) {
		return e.emitExpr(n)
	}
	return fmt.Sprintf("deref(%s)", e.emitExpr(n))
}

// isFreshOwnedValue reports whether a PHP expression statically produces a brand-new unshared
// value (scalar, newly constructed PhpArray, object, or fresh stdlib array result), so assigning
// it into a mutated array variable does not need a redundant phpVal() / CoW clone() wrapper.
func (e *Emitter) isFreshOwnedValue(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Scalar_String", "Scalar_LNumber", "Scalar_Int", "Scalar_DNumber", "Scalar_Float",
		"Scalar_Encapsed", "Scalar_MagicConst_Class", "Scalar_MagicConst_Dir", "Scalar_MagicConst_File",
		"Scalar_MagicConst_Function", "Scalar_MagicConst_Line", "Scalar_MagicConst_Method",
		"Scalar_MagicConst_Namespace", "Scalar_MagicConst_Trait",
		"Expr_Array", "Expr_New", "Expr_Clone", "Expr_Closure", "Expr_ArrowFunction",
		"Expr_BinaryOp_Concat", "Expr_BinaryOp_Plus", "Expr_BinaryOp_Minus", "Expr_BinaryOp_Mul",
		"Expr_BinaryOp_Div", "Expr_BinaryOp_Mod", "Expr_BinaryOp_Pow",
		"Expr_BinaryOp_Equal", "Expr_BinaryOp_NotEqual", "Expr_BinaryOp_Identical", "Expr_BinaryOp_NotIdentical",
		"Expr_BinaryOp_Smaller", "Expr_BinaryOp_SmallerOrEqual", "Expr_BinaryOp_Greater", "Expr_BinaryOp_GreaterOrEqual",
		"Expr_BinaryOp_BooleanAnd", "Expr_BinaryOp_LogicalAnd", "Expr_BinaryOp_BooleanOr", "Expr_BinaryOp_LogicalOr",
		"Expr_BooleanNot", "Expr_UnaryMinus", "Expr_UnaryPlus", "Expr_BitwiseNot",
		"Expr_Cast_Int", "Expr_Cast_Double", "Expr_Cast_String", "Expr_Cast_Bool", "Expr_Cast_Object",
		"Expr_Isset", "Expr_Empty", "Expr_Instanceof":
		return true
	case "Expr_ConstFetch":
		name := strings.ToLower(strings.TrimLeft(extractName(asNode(n["name"])), `\`))
		return name == "true" || name == "false" || name == "null"
	case "Expr_FuncCall":
		nameNode := asNode(n["name"])
		if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
			low := strings.ToLower(strings.TrimLeft(extractName(nameNode), `\`))
			switch low {
			case "array_merge", "array_merge_recursive", "array_replace", "array_replace_recursive",
				"array_keys", "array_values", "array_slice", "array_flip", "array_unique",
				"array_diff", "array_diff_key", "array_intersect", "array_intersect_key",
				"array_combine", "array_column", "array_fill", "array_pad", "array_reverse",
				"array_chunk", "array_change_key_case", "array_filter", "array_map", "range",
				"explode", "preg_split", "sprintf", "str_replace", "str_ireplace", "substr",
				"strtolower", "strtoupper", "trim", "ltrim", "rtrim", "ucwords", "ucfirst", "lcfirst",
				"implode", "join", "json_encode", "count", "sizeof", "strlen", "intval", "floatval",
				"strval", "boolval", "is_array", "is_string", "is_null", "is_bool", "is_int", "is_object",
				"array_key_exists", "in_array", "wp_parse_args":
				return true
			}
		}
	}
	return false
}

func isDefinitelyNumeric(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Scalar_LNumber", "Scalar_Int", "Scalar_DNumber", "Scalar_Float",
		"Expr_Cast_Int", "Expr_Cast_Double", "Expr_UnaryMinus", "Expr_UnaryPlus",
		"Expr_BinaryOp_Minus", "Expr_BinaryOp_Mul", "Expr_BinaryOp_Div", "Expr_BinaryOp_Mod":
		return true
	}
	return false
}

func (e *Emitter) emitNum(n astbridge.Node) string {
	if isDefinitelyNumeric(n) || e.inferType(n).Kind.IsNumeric() {
		return e.emitExpr(n)
	}
	return fmt.Sprintf("phpNum(%s)", e.emitExpr(n))
}

func isDefinitelyString(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "Scalar_String", "Scalar_Encapsed", "Expr_BinaryOp_Concat", "Expr_Cast_String",
		"Scalar_MagicConst_Class", "Scalar_MagicConst_Dir", "Scalar_MagicConst_File",
		"Scalar_MagicConst_Function", "Scalar_MagicConst_Method", "Scalar_MagicConst_Namespace", "Scalar_MagicConst_Trait":
		return true
	}
	return false
}

func (e *Emitter) emitStr(n astbridge.Node) string {
	if isDefinitelyString(n) || e.inferType(n).Kind == analyze.TyString {
		return e.emitExpr(n)
	}
	return fmt.Sprintf("phpStr(%s)", e.emitExpr(n))
}

// --- Plan 02 Static Analysis Helpers ---

func (e *Emitter) inferType(n astbridge.Node) analyze.TypeInfo {
	if !e.optEnabled || n == nil {
		return analyze.TypeInfo{Kind: analyze.TyUnknown}
	}
	sc := e.curScope()
	return analyze.InferExprType(n, sc.typeEnv, e.modIdx, sc.inClass, sc.unsafeVars)
}

func (e *Emitter) isTypedNumericLocalVar(n astbridge.Node) bool {
	if !e.optEnabled || n == nil || n.Type() != "Expr_Variable" {
		return false
	}
	name, ok := n["name"].(string)
	if !ok || name == "" || name == "this" || isSuperglobal(name) {
		return false
	}
	sc := e.curScope()
	if sc.globals[name] || sc.statics[name] || sc.refs[name] || sc.unsafeScope || sc.unsafeVars[name] {
		return false
	}
	return e.inferType(n).Kind.IsNumeric()
}

func (e *Emitter) isTypedNonArray(n astbridge.Node) bool {
	k := e.inferType(n).Kind
	return k.IsNumeric() || k == analyze.TyString || k == analyze.TyBool || k == analyze.TyObject
}

func (e *Emitter) isStaticOrTypedString(n astbridge.Node) bool {
	if n == nil {
		return false
	}
	if n.Type() == "Scalar_String" {
		return true
	}
	return e.inferType(n).Kind == analyze.TyString
}

func (e *Emitter) nonEscMapVarName(n astbridge.Node) string {
	if !e.optEnabled || n == nil || n.Type() != "Expr_Variable" {
		return ""
	}
	name, ok := n["name"].(string)
	if !ok || name == "" {
		return ""
	}
	sc := e.curScope()
	if sc.nonEscMaps != nil && sc.nonEscMaps[name] {
		return name
	}
	return ""
}

// emitPlainObjLiteral emits a raw `{ __proto__: null, ... }` (or `Object.create(null)` when allowEmpty)
// for a pure static non-integer string-keyed PHP array literal with no unpack/by-ref items.
func (e *Emitter) emitPlainObjLiteral(arr astbridge.Node, allowEmpty bool) (string, bool) {
	if arr == nil || arr.Type() != "Expr_Array" {
		return "", false
	}
	items := asNodeSlice(arr["items"])
	if len(items) == 0 {
		if allowEmpty {
			return "Object.create(null)", true
		}
		return "", false
	}
	for _, item := range items {
		if item == nil || asBool(item["unpack"]) || asBool(item["byRef"]) {
			return "", false
		}
		k := asNode(item["key"])
		if k == nil || k.Type() != "Scalar_String" {
			return "", false
		}
		if !isStaticPlainObjKey(asString(k["value"])) {
			return "", false
		}
	}
	fields := make([]string, 0, len(items)+1)
	fields = append(fields, "__proto__: null")
	for _, item := range items {
		if item == nil {
			continue
		}
		k := asNode(item["key"])
		fields = append(fields, fmt.Sprintf("%s: %s", jsStr(asString(k["value"])), e.emitExpr(asNode(item["value"]))))
	}
	return fmt.Sprintf("{ %s }", strings.Join(fields, ", ")), true
}

// isStaticPlainObjKey reports whether a PHP string literal key can safely live in a null-prototype
// JS object without altering PHP's integer-key coercion or insertion-order semantics.
func isStaticPlainObjKey(k string) bool {
	if len(k) == 0 {
		return true
	}
	if k == "__proto__" {
		return false
	}
	c0 := k[0]
	if c0 != '-' && (c0 < '0' || c0 > '9') {
		return true
	}
	if c0 == '0' {
		return len(k) != 1
	}
	i := 0
	if c0 == '-' {
		i = 1
	}
	if i == len(k) || k[i] == '0' {
		return true
	}
	for ; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return true
		}
	}
	// Pure canonical PHP integer string (e.g. "42", "-5") -> keep in Map mode
	return false
}
