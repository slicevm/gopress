package analyze

import (
	"testing"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func extractFnNodes(t *testing.T, phpSrc string) ([]astbridge.Node, []astbridge.Node) {
	t.Helper()
	files := parseTestPHP(t, map[string]string{"fn.php": phpSrc})
	for _, st := range files[0].Stmts {
		if st.Type() == "Stmt_Function" {
			return AsNodeSlice(st["params"]), AsNodeSlice(st["stmts"])
		}
	}
	t.Fatalf("no Stmt_Function found in test PHP")
	return nil, nil
}

func TestPreScanFunc_TypedParamsAndKillSets(t *testing.T) {
	params, stmts := extractFnNodes(t, `<?php
function calc(array $items, int $limit, ?string $opt = null, string $tag = 'x') {
    $a = $limit + 1;
    $b = $limit * 2;
    $c = $tag . '_' . $tag;
    return isset($items['k']) ? $a + $b : 0;
}
`)
	meta := PreScanFunc(params, stmts, nil, "", nil, nil, true)
	if meta.UnsafeScope {
		t.Fatalf("expected safe scope")
	}
	if meta.InitialEnv.Get("items").Kind != TyPhpArray {
		t.Fatalf("expected $items seeded as TyPhpArray, got %v", meta.InitialEnv.Get("items"))
	}
	if meta.InitialEnv.Get("limit").Kind != TyInt {
		t.Fatalf("expected $limit seeded as TyInt, got %v", meta.InitialEnv.Get("limit"))
	}
	if meta.InitialEnv.Get("tag").Kind != TyString {
		t.Fatalf("expected $tag seeded as TyString, got %v", meta.InitialEnv.Get("tag"))
	}
	// Nullable `?string $opt = null` MUST stay TyUnknown!
	if meta.InitialEnv.Get("opt").Kind != TyUnknown {
		t.Fatalf("expected nullable $opt to stay TyUnknown, got %v", meta.InitialEnv.Get("opt"))
	}
	if len(meta.ParamCoercions) != 3 {
		t.Fatalf("expected 3 param coercions, got %+v", meta.ParamCoercions)
	}
}

func TestPreScanFunc_ExtractAndByRefKill(t *testing.T) {
	// extract() must mark the entire scope unsafe
	p1, s1 := extractFnNodes(t, `<?php
function withExtract(int $a, array $data) {
    extract($data);
    return $a + $a;
}
`)
	m1 := PreScanFunc(p1, s1, nil, "", map[string]bool{"extract": true}, map[string]bool{}, true)
	if !m1.UnsafeScope {
		t.Fatalf("expected extract() to mark UnsafeScope=true")
	}
	if m1.InitialEnv.Get("a").Kind != TyUnknown {
		t.Fatalf("expected $a widened to TyUnknown under extract()")
	}

	// Passing $a to a known by-ref function must mark $a unsafe while keeping $b typed
	p2, s2 := extractFnNodes(t, `<?php
function withByRef(int $a, int $b) {
    mutateRef($a);
    return $a + $b + $b;
}
`)
	m2 := PreScanFunc(p2, s2, nil, "", map[string]bool{"mutateref": true}, map[string]bool{}, true)
	if m2.UnsafeScope {
		t.Fatalf("expected scope safe except $a")
	}
	if !m2.UnsafeVars["a"] || m2.InitialEnv.Get("a").Kind != TyUnknown {
		t.Fatalf("expected $a marked unsafe after by-ref call")
	}
	if m2.InitialEnv.Get("b").Kind != TyInt {
		t.Fatalf("expected untouched $b to remain TyInt, got %v", m2.InitialEnv.Get("b"))
	}
}

func TestWidenForLoop_PreservesIntCounterAndWidensReassigned(t *testing.T) {
	_, stmts := extractFnNodes(t, `<?php
function loopTest() {
    $i = 0;
    $x = 1;
    for ($i = 0; $i < 10; $i++) {
        $x = "mutated";
    }
    return $i;
}
`)
	env := NewTypeEnv()
	env.Set("i", TypeInfo{Kind: TyInt})
	env.Set("x", TypeInfo{Kind: TyInt})
	var forNode astbridge.Node
	for _, st := range stmts {
		if st.Type() == "Stmt_For" {
			forNode = st
		}
	}
	if forNode == nil {
		t.Fatalf("for loop not found")
	}
	WidenForLoop(forNode, env, nil, "", map[string]bool{})
	if env.Get("i").Kind != TyInt {
		t.Fatalf("expected $i to remain TyInt across numeric loop, got %v", env.Get("i"))
	}
	if env.Get("x").Kind != TyUnknown {
		t.Fatalf("expected $x reassigned to string inside loop to widen to TyUnknown, got %v", env.Get("x"))
	}
}

func TestInferExprType_DivisionIsNumNotInt(t *testing.T) {
	_, stmts := extractFnNodes(t, `<?php
function divTest() {
    return 1 / 2;
}
`)
	retExpr := AsNode(stmts[0]["expr"])
	ti := InferExprType(retExpr, NewTypeEnv(), nil, "", map[string]bool{})
	if ti.Kind != TyNum {
		t.Fatalf("expected 1 / 2 to infer TyNum (not TyInt!), got %v", ti.Kind)
	}
}

func TestTypeEnvJoin(t *testing.T) {
	a := NewTypeEnv()
	a.Set("n", TypeInfo{Kind: TyInt})
	a.Set("s", TypeInfo{Kind: TyString})
	a.Set("onlyA", TypeInfo{Kind: TyBool})

	b := NewTypeEnv()
	b.Set("n", TypeInfo{Kind: TyFloat})
	b.Set("s", TypeInfo{Kind: TyString})

	a.JoinWith(b)
	if a.Get("n").Kind != TyNum {
		t.Fatalf("expected Join(int, float) = num, got %v", a.Get("n"))
	}
	if a.Get("s").Kind != TyString {
		t.Fatalf("expected Join(string, string) = string, got %v", a.Get("s"))
	}
	if a.Get("onlyA").Kind != TyUnknown {
		t.Fatalf("expected variable missing in else branch to widen to TyUnknown, got %v", a.Get("onlyA"))
	}
	cl := a.Clone()
	cl.Kill("s")
	if cl.Get("s").Kind != TyUnknown || a.Get("s").Kind != TyString {
		t.Fatalf("expected Clone/Kill isolation")
	}
	// Object join with different classes -> TyObject without Class
	o1 := Join(TypeInfo{Kind: TyObject, Class: "Foo"}, TypeInfo{Kind: TyObject, Class: "Bar"})
	if o1.Kind != TyObject || o1.Class != "" {
		t.Fatalf("expected differing objects to join to generic TyObject, got %+v", o1)
	}
}

func TestInferExprType_AllExprKindsAndBuiltins(t *testing.T) {
	files := parseTestPHP(t, map[string]string{
		"exprs.php": `<?php
class Box {
    public int $size = 5;
    public function name(): string { return 'box'; }
    public static function make(): Box { return new self(); }
    public function inspect(Box $other, float $f, bool $flag, array $arr) {
        $e_int = 1 + 2;
        $e_flt = 1.5;
        $e_str = "hi" . "!";
        $e_bool = true && !false;
        $e_arr = [1, 2];
        $e_new = new Box();
        $e_prop = $this->size;
        $e_meth = $this->name();
        $e_stat = self::make();
        $e_cast_i = (int)$f;
        $e_cast_f = (float)$e_int;
        $e_cast_s = (string)$e_int;
        $e_cast_b = (bool)$e_int;
        $e_cast_a = (array)$e_int;
        $e_mod = $e_int % 2;
        $e_neg = -$e_int;
        $e_cmp = $e_int <=> 3;
        $e_tern = $flag ? 1 : 2.5;
        $e_elvis = $e_str ?: "fallback";
        $e_cnt = count($arr);
        $e_fval = floatval($e_str);
        $e_trim = trim($e_str);
        $e_isarr = is_array($arr);
        $e_merge = array_merge($arr, []);
        $e_unk = unknown_fn($arr);
        $e_plus_arr = $arr + $arr;
    }
}
`,
	})
	mod := BuildModuleIndex(files)
	if mod.LookupClass("Box") == nil {
		t.Fatalf("expected Box in ModuleIndex")
	}
	var methodStmts []astbridge.Node
	for _, st := range files[0].Stmts {
		if st.Type() == "Stmt_Class" {
			for _, m := range AsNodeSlice(st["stmts"]) {
				if m.Type() == "Stmt_ClassMethod" && ExtractName(m["name"]) == "inspect" {
					methodStmts = AsNodeSlice(m["stmts"])
				}
			}
		}
	}
	env := NewTypeEnv()
	env.Set("other", TypeInfo{Kind: TyObject, Class: "Box"})
	env.Set("f", TypeInfo{Kind: TyFloat})
	env.Set("flag", TypeInfo{Kind: TyBool})
	env.Set("arr", TypeInfo{Kind: TyPhpArray})

	want := map[string]StaticType{
		"e_int": TyInt, "e_flt": TyFloat, "e_str": TyString, "e_bool": TyBool,
		"e_arr": TyPhpArray, "e_new": TyObject, "e_prop": TyInt, "e_meth": TyString,
		"e_stat": TyObject, "e_cast_i": TyInt, "e_cast_f": TyFloat, "e_cast_s": TyString,
		"e_cast_b": TyBool, "e_cast_a": TyPhpArray, "e_mod": TyInt, "e_neg": TyInt,
		"e_cmp": TyInt, "e_tern": TyNum, "e_elvis": TyString, "e_cnt": TyInt,
		"e_fval": TyFloat, "e_trim": TyString, "e_isarr": TyBool, "e_merge": TyPhpArray,
		"e_unk": TyUnknown, "e_plus_arr": TyUnknown,
	}
	for _, st := range methodStmts {
		ex := AsNode(st["expr"])
		if ex == nil || ex.Type() != "Expr_Assign" {
			continue
		}
		nm := AsString(AsNode(ex["var"])["name"])
		ti := InferExprType(AsNode(ex["expr"]), env, mod, "Box", map[string]bool{})
		env.Set(nm, ti)
		if exp, ok := want[nm]; ok && ti.Kind != exp {
			t.Errorf("var $%s: expected %s, got %s", nm, exp.String(), ti.Kind.String())
		}
	}
}

func TestWidenForLoop_WhileDoForeachAndCompoundOps(t *testing.T) {
	_, stmts := extractFnNodes(t, `<?php
function loops($src) {
    $a = 1;
    $b = 2;
    $s = "x";
    $k = 0;
    $v = 1;
    $m = 10;
    while ($a < 5) {
        $a += 1;
        $b /= 2;
        $s .= "y";
        $m['sub'] = 1;
    }
    do {
        [$v] = [1];
        unset($k);
    } while (false);
    foreach ($src as $k => $v) {
        $s ??= 99;
    }
}
`)
	env := NewTypeEnv()
	env.Set("a", TypeInfo{Kind: TyInt})
	env.Set("b", TypeInfo{Kind: TyInt})
	env.Set("s", TypeInfo{Kind: TyString})
	env.Set("k", TypeInfo{Kind: TyInt})
	env.Set("v", TypeInfo{Kind: TyInt})
	env.Set("m", TypeInfo{Kind: TyInt})
	for _, st := range stmts {
		switch st.Type() {
		case "Stmt_While", "Stmt_Do", "Stmt_Foreach":
			WidenForLoop(st, env, nil, "", map[string]bool{})
		}
	}
	if env.Get("a").Kind != TyInt {
		t.Errorf("expected $a += 1 to remain TyInt, got %v", env.Get("a"))
	}
	if env.Get("b").Kind != TyNum {
		t.Errorf("expected $b /= 2 to widen to TyNum, got %v", env.Get("b"))
	}
	if env.Get("m").Kind != TyUnknown {
		t.Errorf("expected $m['sub']=1 to widen int $m to TyUnknown, got %v", env.Get("m"))
	}
	if env.Get("k").Kind != TyUnknown || env.Get("v").Kind != TyUnknown {
		t.Errorf("expected foreach/unset/list vars $k/$v widened to TyUnknown")
	}
	if env.Get("s").Kind != TyUnknown {
		t.Errorf("expected $s ??= 99 to widen string $s to TyUnknown, got %v", env.Get("s"))
	}

	// Also cover JoinWith(nil), AssignRef inside loop, and non-numeric inc inside loop
	_, stmts2 := extractFnNodes(t, `<?php
function loopRef() {
    $a = "x";
    $b = 1;
    $c = 2;
    while (true) {
        $a++;
        $b = &$c;
    }
}
`)
	env2 := NewTypeEnv()
	env2.Set("a", TypeInfo{Kind: TyString})
	env2.Set("b", TypeInfo{Kind: TyInt})
	for _, st := range stmts2 {
		if st.Type() == "Stmt_While" {
			WidenForLoop(st, env2, nil, "", map[string]bool{})
		}
	}
	if env2.Get("a").Kind != TyUnknown || env2.Get("b").Kind != TyUnknown {
		t.Errorf("expected string++ and assignRef in loop to widen to TyUnknown")
	}
	env2.Set("z", TypeInfo{Kind: TyInt})
	env2.JoinWith(nil)
	if env2.Get("z").Kind != TyUnknown {
		t.Errorf("expected JoinWith(nil) to clear env")
	}
}

func TestPreScanFunc_GlobalStaticClosureIncludeAndHelpers(t *testing.T) {
	p1, s1 := extractFnNodes(t, `<?php
function withHazards(int $a, int &$refP, string ...$rest) {
    global $g;
    static $st = 0;
    $x = &$a;
    $cl = function () use (&$st) { return $st; };
    return $cl();
}
`)
	m1 := PreScanFunc(p1, s1, nil, "", map[string]bool{}, map[string]bool{}, true)
	if !m1.UnsafeVars["a"] || !m1.UnsafeVars["refP"] || !m1.UnsafeVars["rest"] || !m1.UnsafeVars["g"] || !m1.UnsafeVars["st"] {
		t.Fatalf("expected global/static/byRef/variadic/assignRef vars marked unsafe, got %+v", m1.UnsafeVars)
	}

	p2, s2 := extractFnNodes(t, `<?php
function withInclude(int $a) {
    include 'other.php';
    return $a + $a;
}
`)
	m2 := PreScanFunc(p2, s2, nil, "", map[string]bool{}, map[string]bool{}, true)
	if !m2.UnsafeScope {
		t.Fatalf("expected include to mark UnsafeScope=true")
	}

	// Cover IsStaticPlainObjKey edge cases and StaticType.String()
	for _, k := range []string{"", "foo", "01", "-0", "-abc", "12a"} {
		if !IsStaticPlainObjKey(k) {
			t.Errorf("expected IsStaticPlainObjKey(%q)=true", k)
		}
	}
	for _, k := range []string{"__proto__", "0", "42", "-5"} {
		if IsStaticPlainObjKey(k) {
			t.Errorf("expected IsStaticPlainObjKey(%q)=false", k)
		}
	}
	for _, st := range []StaticType{TyUnknown, TyInt, TyFloat, TyNum, TyString, TyBool, TyPhpArray, TyObject} {
		if st.String() == "" {
			t.Errorf("empty String() for %d", st)
		}
	}
	if !IsSuperglobal("_SERVER") || IsSuperglobal("foo") {
		t.Errorf("IsSuperglobal mismatch")
	}
	if AsInt("42") != 42 || AsInt(int64(7)) != 7 || AsInt(3) != 3 || AsInt(nil) != 0 {
		t.Errorf("AsInt mismatch")
	}
	if ExtractName("raw") != "raw" || ExtractName(nil) != "" {
		t.Errorf("ExtractName mismatch")
	}
	if ParseTypeHint(astbridge.Node{"nodeType": "UnionType"}, "").Kind != TyUnknown {
		t.Errorf("UnionType must be TyUnknown")
	}
	if ParseTypeHint(astbridge.Node{"nodeType": "Identifier", "name": "self"}, "MyCls").Class != "MyCls" {
		t.Errorf("self Identifier type hint failed")
	}
	if ParseTypeHint(astbridge.Node{"nodeType": "Identifier", "name": "object"}, "").Kind != TyObject {
		t.Errorf("object type hint failed")
	}
	if ParseTypeHint(astbridge.Node{"nodeType": "Name", "name": "mixed"}, "").Kind != TyUnknown {
		t.Errorf("mixed Name must be TyUnknown")
	}
	if ParseTypeHint(astbridge.Node{"nodeType": "Name", "name": "self"}, "MyCls").Class != "MyCls" {
		t.Errorf("self Name type hint failed")
	}

	// Dynamic $$var, dynamic callable, and method by-ref kill-sets
	p3, s3 := extractFnNodes(t, `<?php
function dynVar(int $a, $obj, $fn) {
    $x = 'a';
    $y = $$x;
    $fn($a);
    $obj->mut($a);
    return $y;
}
`)
	m3 := PreScanFunc(p3, s3, nil, "", map[string]bool{}, map[string]bool{"mut": true}, true)
	if !m3.UnsafeScope || !m3.UnsafeVars["a"] {
		t.Fatalf("expected $$x UnsafeScope and by-ref method/dynamic call to mark $a unsafe")
	}
}
