package analyze

import (
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

// FindNonEscapingMaps performs Pass 3 conservative escape analysis inside a single function/method body.
// A local variable $v is returned in the set iff:
//  1. It is NOT a parameter and NOT in unsafeVars (no global/static/byRef/closure-capture/extract).
//  2. Every assignment to $v itself is an empty array `[]` or pure static non-integer string-keyed `['a' => ...]`.
//  3. Every single use of $v in the function is strictly one of:
//     - 1-D read/write with a non-nil, static non-integer string key (`$v['foo']`, `$v['foo'] = $x`),
//     - `isset($v[$k])` / `unset($v[$k])` / `array_key_exists($k, $v)` (same safe key rule),
//     - `count($v)` / `sizeof($v)` / `empty($v)`.
//  4. It NEVER escapes (never returned, yielded, stored in property/array, passed to any other fn/method,
//     pushed via `$v[] = ...`, iterated via `foreach`, or captured by a closure/arrow function).
//
// Qualifying variables can be lowered directly to `Object.create(null)` with zero PhpArray allocation!
func FindNonEscapingMaps(paramSet map[string]bool, stmts []astbridge.Node, unsafeVars map[string]bool) map[string]bool {
	initCount := make(map[string]int)
	opCount := make(map[string]int)
	disqualified := make(map[string]bool)

	disqualify := func(name string) {
		if name != "" {
			disqualified[name] = true
		}
	}

	isCandidateInitArray := func(arr astbridge.Node) bool {
		if arr == nil || arr.Type() != "Expr_Array" {
			return false
		}
		items := AsNodeSlice(arr["items"])
		if len(items) == 0 {
			return true
		}
		for _, item := range items {
			if item == nil || AsBool(item["unpack"]) || AsBool(item["byRef"]) {
				return false
			}
			k := AsNode(item["key"])
			if k == nil || k.Type() != "Scalar_String" {
				return false
			}
			if !IsStaticPlainObjKey(AsString(k["value"])) {
				return false
			}
		}
		return true
	}

	// Safe key for null-prototype plain JS object:
	// - static non-integer string literal (`'foo'`, `'bar_1'`), OR
	// - scalar string expression (guaranteed non-null string; never null -> "null" vs "" mismatch).
	// Note: because we NEVER allow `array_keys`/`foreach` on lowered maps, even numeric string keys
	// like "123" from a guaranteed-string expression work identically for lookup/isset/unset/count!
	isSafeMapKey := func(k astbridge.Node) bool {
		if k == nil {
			return false // disallow `$v[] = ...` auto-increment push
		}
		switch k.Type() {
		case "Scalar_String":
			// Object.create(null) handles EVERY string including "__proto__" safely,
			// and since foreach/array_keys are forbidden, any string literal is exact!
			return true
		case "Scalar_InterpolatedString", "Scalar_Encapsed", "Expr_BinaryOp_Concat", "Expr_Cast_String":
			return true
		}
		return false
	}

	// Track AST nodes that are explicitly approved "safe" occurrences of a candidate variable.
	// Any Expr_Variable NOT visited through an approved safe pattern disqualifies that variable!
	var checkExpr func(n astbridge.Node)
	var checkStmt func(n astbridge.Node)

	// Collect any variable captured in a nested closure / arrow function -> disqualify immediately!
	var scanNestedCaptures func(n astbridge.Node)
	scanNestedCaptures = func(n astbridge.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "Expr_Closure":
			for _, u := range AsNodeSlice(n["uses"]) {
				if v := AsNode(u["var"]); v != nil {
					if nm, ok := v["name"].(string); ok {
						disqualify(nm)
					}
				}
			}
			return
		case "Expr_ArrowFunction":
			// Arrow functions implicitly capture ANY outer variable referenced in their body
			WalkAST(AsNode(n["expr"]), false, func(sub astbridge.Node) bool {
				if sub.Type() == "Expr_Variable" {
					if nm, ok := sub["name"].(string); ok {
						disqualify(nm)
					}
				}
				return true
			})
			return
		}
	}

	isDirectMapVar := func(n astbridge.Node) (string, bool) {
		if n == nil || n.Type() != "Expr_Variable" {
			return "", false
		}
		nm, ok := n["name"].(string)
		if !ok || nm == "" || nm == "this" || IsSuperglobal(nm) || paramSet[nm] || unsafeVars[nm] {
			return "", false
		}
		return nm, true
	}

	checkGenericChildren := func(n astbridge.Node) {
		if n == nil {
			return
		}
		for k, v := range n {
			if k == "attributes" || k == "nodeType" {
				continue
			}
			switch x := v.(type) {
			case astbridge.Node:
				checkStmt(x)
			case map[string]any:
				checkStmt(astbridge.Node(x))
			case []any:
				for _, item := range x {
					if child := AsNode(item); child != nil {
						checkStmt(child)
					}
				}
			}
		}
	}

	checkExpr = func(n astbridge.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "Stmt_Function", "Stmt_Class", "Stmt_ClassMethod":
			return
		case "Expr_Closure", "Expr_ArrowFunction":
			scanNestedCaptures(n)
			return
		case "Expr_Variable":
			// Bare read of $v outside an approved pattern -> escapes!
			if nm, ok := n["name"].(string); ok {
				disqualify(nm)
			}
			return
		case "Expr_Assign":
			lhs := AsNode(n["var"])
			rhs := AsNode(n["expr"])
			// Case A: `$v = []` or `$v = ['a' => ...]`
			if nm, ok := isDirectMapVar(lhs); ok {
				if isCandidateInitArray(rhs) {
					initCount[nm]++
					// Still inspect item values of the array literal (they could reference another var!)
					for _, item := range AsNodeSlice(rhs["items"]) {
						if item != nil {
							checkExpr(AsNode(item["value"]))
						}
					}
					return
				}
				disqualify(nm)
				checkExpr(rhs)
				return
			}
			// Case B: `$v[$k] = $rhs` (1-D write with safe string key)
			if lhs != nil && lhs.Type() == "Expr_ArrayDimFetch" {
				if nm, ok := isDirectMapVar(AsNode(lhs["var"])); ok {
					dim := AsNode(lhs["dim"])
					if isSafeMapKey(dim) {
						opCount[nm]++
						checkExpr(dim)
						checkExpr(rhs)
						return
					}
					disqualify(nm)
					checkExpr(dim)
					checkExpr(rhs)
					return
				}
			}
			checkExpr(lhs)
			checkExpr(rhs)
			return
		case "Expr_ArrayDimFetch":
			// 1-D read `$v[$k]` with safe key
			if nm, ok := isDirectMapVar(AsNode(n["var"])); ok {
				dim := AsNode(n["dim"])
				if isSafeMapKey(dim) {
					opCount[nm]++
					checkExpr(dim)
					return
				}
				disqualify(nm)
				checkExpr(dim)
				return
			}
			checkExpr(AsNode(n["var"]))
			checkExpr(AsNode(n["dim"]))
			return
		case "Expr_Isset":
			for _, v := range AsNodeSlice(n["vars"]) {
				if v != nil && v.Type() == "Expr_ArrayDimFetch" {
					if nm, ok := isDirectMapVar(AsNode(v["var"])); ok {
						dim := AsNode(v["dim"])
						if isSafeMapKey(dim) {
							opCount[nm]++
							checkExpr(dim)
							continue
						}
						disqualify(nm)
						checkExpr(dim)
						continue
					}
				}
				checkExpr(v)
			}
			return
		case "Expr_Empty":
			target := AsNode(n["expr"])
			if nm, ok := isDirectMapVar(target); ok {
				opCount[nm]++
				return
			}
			if target != nil && target.Type() == "Expr_ArrayDimFetch" {
				if nm, ok := isDirectMapVar(AsNode(target["var"])); ok {
					dim := AsNode(target["dim"])
					if isSafeMapKey(dim) {
						opCount[nm]++
						checkExpr(dim)
						return
					}
					disqualify(nm)
					checkExpr(dim)
					return
				}
			}
			checkExpr(target)
			return
		case "Expr_FuncCall":
			nameNode := AsNode(n["name"])
			args := AsNodeSlice(n["args"])
			if nameNode != nil && strings.HasPrefix(nameNode.Type(), "Name") {
				lowFn := strings.ToLower(strings.TrimLeft(ExtractName(nameNode), `\`))
				if (lowFn == "count" || lowFn == "sizeof") && len(args) == 1 && !AsBool(args[0]["unpack"]) {
					if nm, ok := isDirectMapVar(AsNode(args[0]["value"])); ok {
						opCount[nm]++
						return
					}
				}
				if (lowFn == "array_key_exists" || lowFn == "key_exists") && len(args) == 2 && !AsBool(args[0]["unpack"]) && !AsBool(args[1]["unpack"]) {
					keyArg := AsNode(args[0]["value"])
					arrArg := AsNode(args[1]["value"])
					if nm, ok := isDirectMapVar(arrArg); ok {
						if isSafeMapKey(keyArg) {
							opCount[nm]++
							checkExpr(keyArg)
							return
						}
						disqualify(nm)
						checkExpr(keyArg)
						return
					}
				}
			}
			checkGenericChildren(n)
			return
		}
		checkGenericChildren(n)
	}

	checkStmt = func(n astbridge.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "Stmt_Function", "Stmt_Class", "Stmt_ClassMethod":
			return
		case "Stmt_Unset":
			for _, uv := range AsNodeSlice(n["vars"]) {
				if uv != nil && uv.Type() == "Expr_ArrayDimFetch" {
					if nm, ok := isDirectMapVar(AsNode(uv["var"])); ok {
						dim := AsNode(uv["dim"])
						if isSafeMapKey(dim) {
							opCount[nm]++
							checkExpr(dim)
							continue
						}
						disqualify(nm)
						checkExpr(dim)
						continue
					}
				}
				checkExpr(uv)
			}
			return
		case "Stmt_Expression":
			checkExpr(AsNode(n["expr"]))
			return
		}
		// Any Expr_* node reached via checkGenericChildren goes through checkExpr!
		if strings.HasPrefix(n.Type(), "Expr_") {
			checkExpr(n)
			return
		}
		checkGenericChildren(n)
	}

	topInitialized := make(map[string]bool)
	for _, st := range stmts {
		// Record unconditional top-level `$v = []` / `$v = ['a' => ...]` BEFORE checking uses
		// so we guarantee the lowered plain object is always non-null at every use site.
		if st != nil && st.Type() == "Stmt_Expression" {
			if ex := AsNode(st["expr"]); ex != nil && ex.Type() == "Expr_Assign" {
				if nm, ok := isDirectMapVar(AsNode(ex["var"])); ok && isCandidateInitArray(AsNode(ex["expr"])) {
					if opCount[nm] == 0 && !disqualified[nm] {
						topInitialized[nm] = true
					}
				}
			}
		}
		checkStmt(st)
	}

	out := make(map[string]bool)
	for nm, cnt := range initCount {
		if cnt > 0 && topInitialized[nm] && opCount[nm] > 0 && !disqualified[nm] && !paramSet[nm] && !unsafeVars[nm] {
			out[nm] = true
		}
	}
	return out
}
