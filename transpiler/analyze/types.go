package analyze

import (
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

// TypeEnv maps local PHP variable names (without '$') to their statically inferred TypeInfo
// at the current program point.
type TypeEnv struct {
	vars map[string]TypeInfo
}

// NewTypeEnv creates an empty TypeEnv.
func NewTypeEnv() *TypeEnv {
	return &TypeEnv{vars: make(map[string]TypeInfo, 8)}
}

// Clone returns an independent shallow copy of the TypeEnv for branching control flow.
func (e *TypeEnv) Clone() *TypeEnv {
	if e == nil {
		return nil
	}
	out := &TypeEnv{vars: make(map[string]TypeInfo, len(e.vars))}
	for k, v := range e.vars {
		out.vars[k] = v
	}
	return out
}

// Get returns the inferred TypeInfo for name, or TyUnknown if unknown.
func (e *TypeEnv) Get(name string) TypeInfo {
	if e == nil {
		return TypeInfo{Kind: TyUnknown}
	}
	if ti, ok := e.vars[name]; ok {
		return ti
	}
	return TypeInfo{Kind: TyUnknown}
}

// Set updates the inferred TypeInfo for name (deleting it when Kind == TyUnknown).
func (e *TypeEnv) Set(name string, ti TypeInfo) {
	if e == nil || name == "" {
		return
	}
	if ti.Kind == TyUnknown {
		delete(e.vars, name)
		return
	}
	e.vars[name] = ti
}

// Kill widens name back to TyUnknown.
func (e *TypeEnv) Kill(name string) {
	if e != nil {
		delete(e.vars, name)
	}
}

// JoinWith mutates e in place to the conservative lattice join of e and other.
// Variables present in only one branch are widened to TyUnknown (deleted).
func (e *TypeEnv) JoinWith(other *TypeEnv) {
	if e == nil {
		return
	}
	if other == nil {
		clear(e.vars)
		return
	}
	for k, va := range e.vars {
		vb, ok := other.vars[k]
		if !ok {
			delete(e.vars, k)
			continue
		}
		j := Join(va, vb)
		if j.Kind == TyUnknown {
			delete(e.vars, k)
		} else {
			e.vars[k] = j
		}
	}
}

// ParamCoercion describes a single safe PHP coercive entry guard for a typed parameter.
type ParamCoercion struct {
	Name string
	Kind StaticType
}

// FuncMeta holds the pre-scanned per-function analysis metadata used by codegen.
type FuncMeta struct {
	UnsafeScope     bool
	UnsafeVars      map[string]bool
	ParamCoercions  []ParamCoercion
	InitialEnv      *TypeEnv
	NonEscapingMaps map[string]bool
}

// PreScanFunc performs conservative whole-function kill-set, typed-parameter coercion,
// and non-escaping local lookup-map analysis in a single pass.
func PreScanFunc(
	params []astbridge.Node,
	stmts []astbridge.Node,
	mod *ModuleIndex,
	curClass string,
	byRefFns map[string]bool,
	byRefMethods map[string]bool,
	byRefKnown bool,
) *FuncMeta {
	meta := &FuncMeta{
		UnsafeVars: make(map[string]bool),
		InitialEnv: NewTypeEnv(),
	}

	// 1. Collect parameter names, type hints, and by-ref/variadic flags
	type paramCandidate struct {
		name      string
		ti        TypeInfo
		hasDef    bool
		defIsNull bool
	}
	var candidates []paramCandidate
	paramSet := make(map[string]bool, len(params))
	for _, p := range params {
		if p == nil {
			continue
		}
		vNode := AsNode(p["var"])
		name := AsString(vNode["name"])
		if name == "" {
			continue
		}
		paramSet[name] = true
		if AsBool(p["byRef"]) || AsBool(p["variadic"]) {
			meta.UnsafeVars[name] = true
			continue
		}
		ti := ParseTypeHint(AsNode(p["type"]), curClass)
		if ti.Kind == TyUnknown {
			continue
		}
		defNode := AsNode(p["default"])
		hasDef := defNode != nil
		defIsNull := false
		if defNode != nil && defNode.Type() == "Expr_ConstFetch" {
			if strings.EqualFold(strings.TrimLeft(ExtractName(defNode["name"]), `\`), "null") {
				defIsNull = true
			}
		}
		if defIsNull {
			continue // PHP implicit nullable default (`string $x = null`) -> cannot assume non-null!
		}
		candidates = append(candidates, paramCandidate{name: name, ti: ti, hasDef: hasDef, defIsNull: defIsNull})
	}

	// 2. Pre-scan body for unsafe constructs (extract, $$var, global, static, =& , by-ref calls, closure ref captures)
	// and count typed parameter usages so we only emit entry coercions when worthwhile.
	paramUseCount := make(map[string]int, len(candidates))
	fnMayBeByRef := func(lowFn string) bool {
		if !byRefKnown {
			return true
		}
		if idx := strings.LastIndexByte(lowFn, '\\'); idx >= 0 {
			if byRefFns[lowFn[idx+1:]] {
				return true
			}
		}
		return byRefFns[lowFn]
	}
	methodMayBeByRef := func(nameNode any) bool {
		if !byRefKnown {
			return true
		}
		if n := AsNode(nameNode); n != nil && n.Type() != "Identifier" {
			return true
		}
		low := strings.ToLower(ExtractName(nameNode))
		return low == "" || byRefMethods[low]
	}
	markArgVarsUnsafe := func(args []astbridge.Node) {
		for _, a := range args {
			if a == nil {
				continue
			}
			if v := AsNode(a["value"]); v != nil && v.Type() == "Expr_Variable" {
				if nm, ok := v["name"].(string); ok && nm != "" && nm != "this" {
					meta.UnsafeVars[nm] = true
				}
			}
		}
	}

	for _, st := range stmts {
		WalkAST(st, true, func(n astbridge.Node) bool {
			switch n.Type() {
			case "Stmt_Global":
				for _, v := range AsNodeSlice(n["vars"]) {
					if nm, ok := v["name"].(string); ok && nm != "" {
						meta.UnsafeVars[nm] = true
					}
				}
			case "Stmt_Static":
				for _, sv := range AsNodeSlice(n["vars"]) {
					if v := AsNode(sv["var"]); v != nil {
						if nm, ok := v["name"].(string); ok && nm != "" {
							meta.UnsafeVars[nm] = true
						}
					}
				}
			case "Expr_AssignRef":
				if lhs := AsNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
					if nm, ok := lhs["name"].(string); ok && nm != "" {
						meta.UnsafeVars[nm] = true
					}
				}
				if rhs := AsNode(n["expr"]); rhs != nil && rhs.Type() == "Expr_Variable" {
					if nm, ok := rhs["name"].(string); ok && nm != "" {
						meta.UnsafeVars[nm] = true
					}
				}
			case "Expr_Variable":
				if _, isStr := n["name"].(string); !isStr {
					// Dynamic variable-variable $$x
					meta.UnsafeScope = true
				} else if nm := AsString(n["name"]); paramSet[nm] {
					paramUseCount[nm]++
				}
			case "Expr_Eval":
				meta.UnsafeScope = true
			case "Expr_Include":
				// Included PHP file executes in the caller's variable scope and can mutate any local!
				meta.UnsafeScope = true
			case "Expr_Closure":
				for _, u := range AsNodeSlice(n["uses"]) {
					if AsBool(u["byRef"]) {
						if v := AsNode(u["var"]); v != nil {
							if nm, ok := v["name"].(string); ok && nm != "" {
								meta.UnsafeVars[nm] = true
							}
						}
					}
				}
			case "Expr_FuncCall":
				nameNode := AsNode(n["name"])
				args := AsNodeSlice(n["args"])
				if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
					lowFn := strings.ToLower(strings.TrimLeft(ExtractName(nameNode), `\`))
					if lowFn == "extract" {
						meta.UnsafeScope = true
					}
					if fnMayBeByRef(lowFn) {
						markArgVarsUnsafe(args)
					}
				} else {
					// Dynamic callable $fn($a) could take by-ref args
					markArgVarsUnsafe(args)
				}
			case "Expr_MethodCall", "Expr_NullsafeMethodCall", "Expr_StaticCall":
				if methodMayBeByRef(n["name"]) {
					markArgVarsUnsafe(AsNodeSlice(n["args"]))
				}
			}
			return true
		})
	}

	if meta.UnsafeScope {
		return meta
	}

	// 3. Seed InitialEnv & ParamCoercions for safe typed params that meet the usage threshold
	for _, c := range candidates {
		if meta.UnsafeVars[c.name] {
			continue
		}
		uses := paramUseCount[c.name]
		switch c.ti.Kind {
		case TyPhpArray:
			if uses >= 1 {
				meta.ParamCoercions = append(meta.ParamCoercions, ParamCoercion{Name: c.name, Kind: TyPhpArray})
				meta.InitialEnv.Set(c.name, c.ti)
			}
		case TyInt, TyFloat, TyString, TyBool:
			if uses >= 2 {
				meta.ParamCoercions = append(meta.ParamCoercions, ParamCoercion{Name: c.name, Kind: c.ti.Kind})
				meta.InitialEnv.Set(c.name, c.ti)
			}
		case TyObject:
			// Seed known class objects (only if in ModuleIndex, and caller uses it; method calls still use safe `?.` on params unless proven non-null)
			if c.ti.Class != "" && mod != nil && mod.LookupClass(c.ti.Class) != nil && !c.hasDef {
				meta.InitialEnv.Set(c.name, c.ti)
			}
		}
	}

	// 4. Pass 3: Find non-escaping local lookup maps eligible for Object.create(null) lowering
	meta.NonEscapingMaps = FindNonEscapingMaps(paramSet, stmts, meta.UnsafeVars)
	return meta
}

// InferExprType computes the conservative static TypeInfo of a PHP AST expression under env.
func InferExprType(n astbridge.Node, env *TypeEnv, mod *ModuleIndex, curClass string, unsafeVars map[string]bool) TypeInfo {
	if n == nil {
		return TypeInfo{Kind: TyUnknown}
	}
	switch n.Type() {
	case "Scalar_Int", "Scalar_LNumber", "Scalar_MagicConst_Line":
		return TypeInfo{Kind: TyInt}
	case "Scalar_Float", "Scalar_DNumber":
		return TypeInfo{Kind: TyFloat}
	case "Scalar_String", "Scalar_InterpolatedString", "Scalar_Encapsed",
		"Scalar_MagicConst_Class", "Scalar_MagicConst_Dir", "Scalar_MagicConst_File",
		"Scalar_MagicConst_Function", "Scalar_MagicConst_Method", "Scalar_MagicConst_Namespace", "Scalar_MagicConst_Trait":
		return TypeInfo{Kind: TyString}
	case "Expr_Array":
		return TypeInfo{Kind: TyPhpArray}
	case "Expr_ConstFetch":
		name := strings.ToLower(strings.TrimLeft(ExtractName(n["name"]), `\`))
		if name == "true" || name == "false" {
			return TypeInfo{Kind: TyBool}
		}
		return TypeInfo{Kind: TyUnknown}
	case "Expr_Variable":
		name, ok := n["name"].(string)
		if !ok || name == "" {
			return TypeInfo{Kind: TyUnknown}
		}
		if name == "this" && curClass != "" {
			return TypeInfo{Kind: TyObject, Class: curClass}
		}
		if IsSuperglobal(name) || unsafeVars[name] {
			return TypeInfo{Kind: TyUnknown}
		}
		return env.Get(name)
	case "Expr_Cast_Int":
		return TypeInfo{Kind: TyInt}
	case "Expr_Cast_Double":
		return TypeInfo{Kind: TyFloat}
	case "Expr_Cast_String":
		return TypeInfo{Kind: TyString}
	case "Expr_Cast_Bool":
		return TypeInfo{Kind: TyBool}
	case "Expr_Cast_Array":
		return TypeInfo{Kind: TyPhpArray}
	case "Expr_BinaryOp_Concat":
		return TypeInfo{Kind: TyString}
	case "Expr_BinaryOp_Plus", "Expr_BinaryOp_Minus", "Expr_BinaryOp_Mul":
		lt := InferExprType(AsNode(n["left"]), env, mod, curClass, unsafeVars)
		rt := InferExprType(AsNode(n["right"]), env, mod, curClass, unsafeVars)
		if n.Type() == "Expr_BinaryOp_Plus" && !lt.Kind.IsNumeric() && !rt.Kind.IsNumeric() {
			// PHP array union `$a + $b` produces PhpArray!
			return TypeInfo{Kind: TyUnknown}
		}
		if lt.Kind == TyInt && rt.Kind == TyInt {
			return TypeInfo{Kind: TyInt}
		}
		return TypeInfo{Kind: TyNum}
	case "Expr_BinaryOp_Div", "Expr_BinaryOp_Pow":
		// Edge Case #8: PHP division can ALWAYS produce float (e.g. 1 / 2 === 0.5)
		return TypeInfo{Kind: TyNum}
	case "Expr_BinaryOp_Mod", "Expr_BinaryOp_BitwiseAnd", "Expr_BinaryOp_BitwiseOr",
		"Expr_BinaryOp_BitwiseXor", "Expr_BinaryOp_ShiftLeft", "Expr_BinaryOp_ShiftRight", "Expr_BitwiseNot":
		return TypeInfo{Kind: TyInt}
	case "Expr_UnaryMinus", "Expr_UnaryPlus":
		inner := InferExprType(AsNode(n["expr"]), env, mod, curClass, unsafeVars)
		if inner.Kind == TyInt {
			return TypeInfo{Kind: TyInt}
		}
		return TypeInfo{Kind: TyNum}
	case "Expr_BooleanNot", "Expr_BinaryOp_BooleanAnd", "Expr_BinaryOp_LogicalAnd",
		"Expr_BinaryOp_BooleanOr", "Expr_BinaryOp_LogicalOr", "Expr_BinaryOp_LogicalXor",
		"Expr_BinaryOp_Equal", "Expr_BinaryOp_NotEqual", "Expr_BinaryOp_Identical", "Expr_BinaryOp_NotIdentical",
		"Expr_BinaryOp_Smaller", "Expr_BinaryOp_SmallerOrEqual", "Expr_BinaryOp_Greater", "Expr_BinaryOp_GreaterOrEqual",
		"Expr_Isset", "Expr_Empty", "Expr_Instanceof":
		return TypeInfo{Kind: TyBool}
	case "Expr_BinaryOp_Spaceship":
		return TypeInfo{Kind: TyInt}
	case "Expr_Ternary":
		elseT := InferExprType(AsNode(n["else"]), env, mod, curClass, unsafeVars)
		if ifNode := AsNode(n["if"]); ifNode != nil {
			return Join(InferExprType(ifNode, env, mod, curClass, unsafeVars), elseT)
		}
		return Join(InferExprType(AsNode(n["cond"]), env, mod, curClass, unsafeVars), elseT)
	case "Expr_New":
		clsNode := AsNode(n["class"])
		if clsNode != nil && strings.HasPrefix(clsNode.Type(), "Name") {
			raw := strings.TrimLeft(ExtractName(clsNode), `\`)
			switch strings.ToLower(raw) {
			case "self":
				if curClass != "" {
					return TypeInfo{Kind: TyObject, Class: curClass}
				}
			case "static", "parent":
				return TypeInfo{Kind: TyObject}
			default:
				if raw != "" {
					return TypeInfo{Kind: TyObject, Class: raw}
				}
			}
		}
		return TypeInfo{Kind: TyObject}
	case "Expr_PropertyFetch":
		recv := AsNode(n["var"])
		if recv != nil && recv.Type() == "Expr_Variable" && AsString(recv["name"]) == "this" && curClass != "" && mod != nil {
			if pName := StaticIdentifierName(n["name"]); pName != "" {
				if pi, ok := mod.CanDirectReadProp(curClass, pName); ok && pi.HasDefault && pi.TypeHint.Kind != TyUnknown {
					return pi.TypeHint
				}
			}
		}
		return TypeInfo{Kind: TyUnknown}
	case "Expr_MethodCall":
		if mod == nil {
			return TypeInfo{Kind: TyUnknown}
		}
		mName := StaticIdentifierName(n["name"])
		if mName == "" {
			return TypeInfo{Kind: TyUnknown}
		}
		recvT := InferExprType(AsNode(n["var"]), env, mod, curClass, unsafeVars)
		if recvT.Kind == TyObject && recvT.Class != "" {
			if mi, ok := mod.ResolveInstanceMethod(recvT.Class, mName); ok && mi.ReturnType.Kind != TyUnknown {
				return mi.ReturnType
			}
		}
		return TypeInfo{Kind: TyUnknown}
	case "Expr_StaticCall":
		if mod == nil {
			return TypeInfo{Kind: TyUnknown}
		}
		mName := StaticIdentifierName(n["name"])
		if mName == "" {
			return TypeInfo{Kind: TyUnknown}
		}
		clsNode := AsNode(n["class"])
		if clsNode != nil && strings.HasPrefix(clsNode.Type(), "Name") {
			raw := strings.TrimLeft(ExtractName(clsNode), `\`)
			if strings.EqualFold(raw, "self") {
				raw = curClass
			}
			if raw != "" && !strings.EqualFold(raw, "static") && !strings.EqualFold(raw, "parent") {
				if mi, ok := mod.ResolveStaticMethod(raw, mName); ok && mi.ReturnType.Kind != TyUnknown {
					return mi.ReturnType
				}
			}
		}
		return TypeInfo{Kind: TyUnknown}
	case "Expr_FuncCall":
		nameNode := AsNode(n["name"])
		if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
			low := strings.ToLower(strings.TrimLeft(ExtractName(nameNode), `\`))
			return builtinReturnType(low)
		}
	}
	return TypeInfo{Kind: TyUnknown}
}

func builtinReturnType(lowFn string) TypeInfo {
	switch lowFn {
	case "count", "sizeof", "strlen", "mb_strlen", "intval", "absint", "spl_object_id":
		return TypeInfo{Kind: TyInt}
	case "floatval", "doubleval":
		return TypeInfo{Kind: TyFloat}
	case "sprintf", "vsprintf", "implode", "join", "strtolower", "strtoupper",
		"mb_strtolower", "mb_strtoupper", "trim", "ltrim", "rtrim", "ucfirst", "lcfirst", "ucwords",
		"strval", "gettype", "md5", "sha1", "str_repeat", "str_pad", "htmlspecialchars", "htmlentities",
		"strip_tags", "urlencode", "rawurlencode", "nl2br", "addslashes", "stripslashes", "preg_quote",
		"esc_html", "esc_html__", "esc_attr", "esc_attr__", "esc_url", "esc_url_raw", "esc_js", "esc_textarea",
		"sanitize_text_field", "sanitize_title", "sanitize_key", "sanitize_email",
		"trailingslashit", "untrailingslashit", "__", "_x":
		return TypeInfo{Kind: TyString}
	case "is_array", "is_string", "is_null", "is_bool", "is_int", "is_integer", "is_long",
		"is_float", "is_double", "is_real", "is_object", "is_numeric", "is_scalar", "is_callable",
		"is_countable", "boolval", "in_array", "array_key_exists", "key_exists",
		"str_contains", "str_starts_with", "str_ends_with",
		"defined", "function_exists", "class_exists", "interface_exists", "trait_exists",
		"method_exists", "property_exists", "is_a", "is_subclass_of",
		"is_admin", "wp_doing_ajax", "is_wp_error":
		return TypeInfo{Kind: TyBool}
	case "array_merge", "array_merge_recursive", "array_replace", "array_replace_recursive",
		"array_keys", "array_values", "array_slice", "array_flip", "array_unique",
		"array_diff", "array_diff_key", "array_intersect", "array_intersect_key",
		"array_combine", "array_column", "array_fill", "array_fill_keys", "array_pad",
		"array_reverse", "array_chunk", "array_change_key_case", "array_filter", "array_map",
		"range", "explode", "wp_parse_args":
		return TypeInfo{Kind: TyPhpArray}
	}
	return TypeInfo{Kind: TyUnknown}
}

// WidenForLoop performs a conservative 2-pass fixpoint over all assignments inside a loop
// (`Stmt_For`, `Stmt_While`, `Stmt_Do`, `Stmt_Foreach`), widening any variable in `env` whose
// loop-body writes could change its type (e.g., `$i = "str"` kills `$i: TyInt`, while `$i++`
// preserves `$i: TyInt`).
func WidenForLoop(loopNode astbridge.Node, env *TypeEnv, mod *ModuleIndex, curClass string, unsafeVars map[string]bool) {
	if loopNode == nil || env == nil {
		return
	}
	var scanNodes []astbridge.Node
	switch loopNode.Type() {
	case "Stmt_For":
		scanNodes = append(scanNodes, AsNodeSlice(loopNode["loop"])...)
		scanNodes = append(scanNodes, AsNodeSlice(loopNode["stmts"])...)
	case "Stmt_While", "Stmt_Do":
		scanNodes = append(scanNodes, AsNodeSlice(loopNode["stmts"])...)
	case "Stmt_Foreach":
		// Loop key & value vars are assigned unknown elements on each iteration
		if kv := AsNode(loopNode["keyVar"]); kv != nil && kv.Type() == "Expr_Variable" {
			if nm, ok := kv["name"].(string); ok {
				env.Kill(nm)
			}
		}
		if vv := AsNode(loopNode["valueVar"]); vv != nil {
			killPatternVars(vv, env)
		}
		scanNodes = append(scanNodes, AsNodeSlice(loopNode["stmts"])...)
	default:
		return
	}

	// 2-pass conservative widening fixpoint:
	// Pass 1 widens direct type mismatches; Pass 2 catches dependent chains ($a = $b; $b = "x").
	for pass := 0; pass < 2; pass++ {
		changed := false
		for _, root := range scanNodes {
			WalkAST(root, true, func(n astbridge.Node) bool {
				switch n.Type() {
				case "Expr_Assign":
					lhs := AsNode(n["var"])
					if lhs != nil && lhs.Type() == "Expr_Variable" {
						if nm, ok := lhs["name"].(string); ok && nm != "" && nm != "this" {
							rhsT := InferExprType(AsNode(n["expr"]), env, mod, curClass, unsafeVars)
							curT := env.Get(nm)
							if curT.Kind != TyUnknown {
								joined := Join(curT, rhsT)
								if joined != curT {
									env.Set(nm, joined)
									changed = true
								}
							}
						}
					} else if lhs != nil && (lhs.Type() == "Expr_List" || lhs.Type() == "Expr_Array") {
						killPatternVars(lhs, env)
					} else if lhs != nil && lhs.Type() == "Expr_ArrayDimFetch" {
						// `$x['k'] = v` autovivifies `$x` to PhpArray if it wasn't already PhpArray
						if nm := rootVarName(lhs); nm != "" {
							curT := env.Get(nm)
							if curT.Kind != TyUnknown && curT.Kind != TyPhpArray {
								env.Kill(nm)
								changed = true
							}
						}
					}
				case "Expr_AssignRef":
					if lhs := AsNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
						if nm, ok := lhs["name"].(string); ok && env.Get(nm).Kind != TyUnknown {
							env.Kill(nm)
							changed = true
						}
					}
				case "Expr_AssignOp_Concat":
					if lhs := AsNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
						if nm, ok := lhs["name"].(string); ok {
							curT := env.Get(nm)
							if curT.Kind != TyUnknown && curT.Kind != TyString {
								env.Kill(nm)
								changed = true
							}
						}
					}
				case "Expr_AssignOp_Plus", "Expr_AssignOp_Minus", "Expr_AssignOp_Mul", "Expr_AssignOp_Div",
					"Expr_AssignOp_Mod", "Expr_AssignOp_Pow":
					if lhs := AsNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
						if nm, ok := lhs["name"].(string); ok {
							curT := env.Get(nm)
							if curT.Kind != TyUnknown {
								rhsT := InferExprType(AsNode(n["expr"]), env, mod, curClass, unsafeVars)
								var resT TypeInfo
								if n.Type() == "Expr_AssignOp_Div" || n.Type() == "Expr_AssignOp_Pow" {
									resT = TypeInfo{Kind: TyNum}
								} else if curT.Kind == TyInt && rhsT.Kind == TyInt {
									resT = TypeInfo{Kind: TyInt}
								} else if curT.Kind.IsNumeric() && rhsT.Kind.IsNumeric() {
									resT = TypeInfo{Kind: TyNum}
								} else {
									resT = TypeInfo{Kind: TyUnknown}
								}
								joined := Join(curT, resT)
								if joined != curT {
									env.Set(nm, joined)
									changed = true
								}
							}
						}
					}
				case "Expr_AssignOp_Coalesce":
					if lhs := AsNode(n["var"]); lhs != nil && lhs.Type() == "Expr_Variable" {
						if nm, ok := lhs["name"].(string); ok {
							curT := env.Get(nm)
							if curT.Kind != TyUnknown {
								rhsT := InferExprType(AsNode(n["expr"]), env, mod, curClass, unsafeVars)
								joined := Join(curT, rhsT)
								if joined != curT {
									env.Set(nm, joined)
									changed = true
								}
							}
						}
					}
				case "Expr_PreInc", "Expr_PostInc", "Expr_PreDec", "Expr_PostDec":
					if v := AsNode(n["var"]); v != nil && v.Type() == "Expr_Variable" {
						if nm, ok := v["name"].(string); ok {
							curT := env.Get(nm)
							if curT.Kind != TyUnknown && !curT.Kind.IsNumeric() {
								env.Kill(nm)
								changed = true
							}
						}
					}
				case "Stmt_Unset":
					for _, uv := range AsNodeSlice(n["vars"]) {
						if uv != nil && uv.Type() == "Expr_Variable" {
							if nm, ok := uv["name"].(string); ok && env.Get(nm).Kind != TyUnknown {
								env.Kill(nm)
								changed = true
							}
						}
					}
				case "Stmt_Foreach":
					if kv := AsNode(n["keyVar"]); kv != nil && kv.Type() == "Expr_Variable" {
						if nm, ok := kv["name"].(string); ok && env.Get(nm).Kind != TyUnknown {
							env.Kill(nm)
							changed = true
						}
					}
					if vv := AsNode(n["valueVar"]); vv != nil {
						killPatternVars(vv, env)
					}
				}
				return true
			})
		}
		if !changed {
			break
		}
	}
}

func killPatternVars(n astbridge.Node, env *TypeEnv) {
	if n == nil || env == nil {
		return
	}
	switch n.Type() {
	case "Expr_Variable":
		if nm, ok := n["name"].(string); ok {
			env.Kill(nm)
		}
	case "Expr_List", "Expr_Array":
		for _, item := range AsNodeSlice(n["items"]) {
			if item != nil {
				killPatternVars(AsNode(item["value"]), env)
			}
		}
	}
}

func rootVarName(n astbridge.Node) string {
	cur := n
	for cur != nil && cur.Type() == "Expr_ArrayDimFetch" {
		cur = AsNode(cur["var"])
	}
	if cur != nil && cur.Type() == "Expr_Variable" {
		if nm, ok := cur["name"].(string); ok && nm != "" && nm != "this" && !IsSuperglobal(nm) {
			return nm
		}
	}
	return ""
}
