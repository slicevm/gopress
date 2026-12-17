package analyze

import (
	"strconv"
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

// StaticType is a conservative 7-point intraprocedural type lattice for PHP -> ES2022 codegen.
type StaticType uint8

const (
	TyUnknown StaticType = iota
	TyInt
	TyFloat
	TyNum // TyInt U TyFloat
	TyString
	TyBool
	TyPhpArray
	TyObject
)

// String returns a human-readable name for debugging and tests.
func (t StaticType) String() string {
	switch t {
	case TyInt:
		return "int"
	case TyFloat:
		return "float"
	case TyNum:
		return "num"
	case TyString:
		return "string"
	case TyBool:
		return "bool"
	case TyPhpArray:
		return "array"
	case TyObject:
		return "object"
	default:
		return "unknown"
	}
}

// IsNumeric reports whether t is guaranteed to be a JS number (int, float, or num).
func (t StaticType) IsNumeric() bool {
	return t == TyInt || t == TyFloat || t == TyNum
}

// TypeInfo pairs a lattice StaticType with an optional canonical PHP class name when Kind == TyObject.
type TypeInfo struct {
	Kind  StaticType
	Class string // canonical PHP class name without leading '\' (only when Kind == TyObject)
}

// Join computes the least upper bound of two TypeInfos in the conservative lattice.
func Join(a, b TypeInfo) TypeInfo {
	if a.Kind == b.Kind {
		if a.Kind == TyObject && !strings.EqualFold(a.Class, b.Class) {
			return TypeInfo{Kind: TyObject}
		}
		return a
	}
	if a.Kind.IsNumeric() && b.Kind.IsNumeric() {
		return TypeInfo{Kind: TyNum}
	}
	return TypeInfo{Kind: TyUnknown}
}

// AsNode converts a raw JSON-decoded map into an astbridge.Node.
func AsNode(v any) astbridge.Node {
	if v == nil {
		return nil
	}
	if n, ok := v.(astbridge.Node); ok {
		return n
	}
	if m, ok := v.(map[string]any); ok {
		return astbridge.Node(m)
	}
	return nil
}

// AsNodeSlice converts a JSON-decoded array into a slice of astbridge.Node.
func AsNodeSlice(v any) []astbridge.Node {
	if v == nil {
		return nil
	}
	if ns, ok := v.([]astbridge.Node); ok {
		return ns
	}
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]astbridge.Node, 0, len(raw))
	for _, item := range raw {
		if n := AsNode(item); n != nil {
			out = append(out, n)
		}
	}
	return out
}

// AsString extracts a string value from a raw JSON field.
func AsString(v any) string {
	s, _ := v.(string)
	return s
}

// AsBool extracts a boolean value from a raw JSON field.
func AsBool(v any) bool {
	b, _ := v.(bool)
	return b
}

// AsInt extracts an integer value from a raw JSON field.
func AsInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// ExtractName extracts the identifier or qualified name string from a nikic AST Name/Identifier node.
func ExtractName(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	n := AsNode(v)
	if n == nil {
		return ""
	}
	if s, ok := n["name"].(string); ok && s != "" {
		return s
	}
	if parts, ok := n["parts"].([]any); ok {
		ss := make([]string, 0, len(parts))
		for _, p := range parts {
			if ps, ok := p.(string); ok {
				ss = append(ss, ps)
			}
		}
		return strings.Join(ss, `\`)
	}
	return ""
}

// StaticIdentifierName returns the identifier name if nameNode is a plain valid JS identifier node.
func StaticIdentifierName(nameNode any) string {
	nn := AsNode(nameNode)
	if nn == nil || nn.Type() != "Identifier" {
		return ""
	}
	s := AsString(nn["name"])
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

// IsSuperglobal reports whether a PHP variable name is a PHP superglobal.
func IsSuperglobal(name string) bool {
	switch name {
	case "GLOBALS", "_SERVER", "_GET", "_POST", "_FILES", "_COOKIE", "_SESSION", "_REQUEST", "_ENV":
		return true
	}
	return false
}

// IsStaticPlainObjKey reports whether a PHP string literal key can safely live in a null-prototype
// JS object without altering PHP's integer-key coercion or insertion-order semantics.
func IsStaticPlainObjKey(k string) bool {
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
	return false
}

// ParseTypeHint maps a non-nullable, non-union PHP 7/8 type-hint AST node into a conservative TypeInfo.
// Nullable (?T), Union (A|B), Intersection (A&B), mixed, callable, iterable, and void return TyUnknown.
func ParseTypeHint(t astbridge.Node, curClass string) TypeInfo {
	if t == nil {
		return TypeInfo{Kind: TyUnknown}
	}
	switch t.Type() {
	case "NullableType", "UnionType", "IntersectionType":
		return TypeInfo{Kind: TyUnknown}
	case "Identifier":
		switch strings.ToLower(ExtractName(t)) {
		case "int", "integer":
			return TypeInfo{Kind: TyInt}
		case "float", "double":
			return TypeInfo{Kind: TyFloat}
		case "string":
			return TypeInfo{Kind: TyString}
		case "bool", "boolean":
			return TypeInfo{Kind: TyBool}
		case "array":
			return TypeInfo{Kind: TyPhpArray}
		case "object":
			return TypeInfo{Kind: TyObject}
		case "self":
			if curClass != "" {
				return TypeInfo{Kind: TyObject, Class: curClass}
			}
		}
	case "Name", "Name_FullyQualified", "Name_Relative":
		raw := strings.TrimLeft(ExtractName(t), `\`)
		if raw == "" {
			return TypeInfo{Kind: TyUnknown}
		}
		switch strings.ToLower(raw) {
		case "self":
			if curClass != "" {
				return TypeInfo{Kind: TyObject, Class: curClass}
			}
			return TypeInfo{Kind: TyUnknown}
		case "static", "parent", "mixed", "callable", "iterable", "void", "never", "null", "false", "true":
			return TypeInfo{Kind: TyUnknown}
		}
		return TypeInfo{Kind: TyObject, Class: raw}
	}
	return TypeInfo{Kind: TyUnknown}
}

// WalkAST visits every child node of n (depth-first) without crossing into nested function/class/closure scopes
// when stopAtScope is true.
func WalkAST(n astbridge.Node, stopAtScope bool, fn func(astbridge.Node) bool) {
	if n == nil {
		return
	}
	if !fn(n) {
		return
	}
	for k, v := range n {
		if k == "attributes" || k == "nodeType" {
			continue
		}
		switch x := v.(type) {
		case astbridge.Node:
			if stopAtScope && isNestedScopeNode(x.Type()) {
				continue
			}
			WalkAST(x, stopAtScope, fn)
		case map[string]any:
			child := astbridge.Node(x)
			if stopAtScope && isNestedScopeNode(child.Type()) {
				continue
			}
			WalkAST(child, stopAtScope, fn)
		case []any:
			for _, item := range x {
				if child := AsNode(item); child != nil {
					if stopAtScope && isNestedScopeNode(child.Type()) {
						continue
					}
					WalkAST(child, stopAtScope, fn)
				}
			}
		}
	}
}

func isNestedScopeNode(t string) bool {
	return t == "Stmt_Function" || t == "Stmt_Class" || t == "Stmt_ClassMethod" || t == "Expr_Closure" || t == "Expr_ArrowFunction"
}
