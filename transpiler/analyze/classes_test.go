package analyze

import (
	"path/filepath"
	"testing"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func parseTestPHP(t *testing.T, files map[string]string) []astbridge.FileAST {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)
	out := make([]astbridge.FileAST, 0, len(files))
	for name, src := range files {
		f, err := parser.ParseSource(t.Context(), name, src)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		if len(f.Errors) > 0 {
			t.Fatalf("parse errors in %s: %v", name, f.Errors)
		}
		out = append(out, *f)
	}
	return out
}

func TestBuildModuleIndex_InheritanceTraitsAndMagic(t *testing.T) {
	files := parseTestPHP(t, map[string]string{
		"a.php": `<?php
namespace Demo;
trait Loggable {
    protected string $logPrefix = 'LOG';
    public function logLine(string $msg): string {
        return $this->logPrefix . ':' . $msg;
    }
}
abstract class Base {
    use Loggable;
    protected int $count = 0;
    public $removable = 'hi';
    public function getCount(): int { return $this->count; }
    public function getValue(): string { return 'base'; }
    public static function version(): string { return '1.0'; }
}
class Child extends Base {
    public function getValue(): string { return 'child'; }
    public function dropRemovable(): void {
        unset($this->removable);
    }
}
`,
	})
	idx := BuildModuleIndex(files)

	// Method resolution on Base and Child (including trait method & case-insensitive lookup)
	m, ok := idx.ResolveInstanceMethod(`Demo\Base`, "getcount")
	if !ok || m.ExactName != "getCount" || m.ReturnType.Kind != TyInt {
		t.Fatalf("expected Base::getCount int, got ok=%v m=%+v", ok, m)
	}
	m, ok = idx.ResolveInstanceMethod(`Demo\Child`, "logLine")
	if !ok || m.ExactName != "logLine" || m.ReturnType.Kind != TyString {
		t.Fatalf("expected inherited trait method logLine on Child, got ok=%v m=%+v", ok, m)
	}
	sm, ok := idx.ResolveStaticMethod(`Demo\Child`, "VERSION")
	if !ok || sm.ExactName != "version" || !sm.IsStatic {
		t.Fatalf("expected static version on Child, got ok=%v m=%+v", ok, sm)
	}

	// Declared prop $count is never unset -> direct read AND write allowed
	if _, ok := idx.CanDirectReadProp(`Demo\Base`, "count"); !ok {
		t.Fatalf("expected Base::$count direct-readable")
	}
	if _, ok := idx.CanDirectWriteProp(`Demo\Child`, "count"); !ok {
		t.Fatalf("expected Child::$count direct-writable")
	}
	// Trait prop $logPrefix is also direct-readable
	if _, ok := idx.CanDirectReadProp(`Demo\Child`, "logPrefix"); !ok {
		t.Fatalf("expected Child::$logPrefix direct-readable")
	}

	// $removable is unset() in Child -> MUST disable direct read on BOTH Child AND Base!
	if _, ok := idx.CanDirectReadProp(`Demo\Child`, "removable"); ok {
		t.Fatalf("expected Child::$removable NOT direct-readable after unset()")
	}
	if _, ok := idx.CanDirectReadProp(`Demo\Base`, "removable"); ok {
		t.Fatalf("expected Base::$removable NOT direct-readable because Child unsets it")
	}
}

func TestBuildModuleIndex_CaseInconsistentOverrideAndMagicSet(t *testing.T) {
	files := parseTestPHP(t, map[string]string{
		"b.php": `<?php
class ParentCls {
    public $x = 1;
    public function getData(): array { return []; }
    public function stable(): int { return 42; }
}
class BadCaseChild extends ParentCls {
    public function getdata(): array { return [1]; }
    public function __set($k, $v) {}
}
class ExtParentChild extends UnknownExternalBase {
    public $y = 2;
    public function localFn(): string { return 'ok'; }
}
`,
	})
	idx := BuildModuleIndex(files)

	// Case-inconsistent override (getData vs getdata) must disable devirtualization on BOTH ParentCls and BadCaseChild
	if _, ok := idx.ResolveInstanceMethod("ParentCls", "getData"); ok {
		t.Fatalf("expected ParentCls::getData NOT devirtualizable due to case-inconsistent subclass override")
	}
	if _, ok := idx.ResolveInstanceMethod("BadCaseChild", "getdata"); ok {
		t.Fatalf("expected BadCaseChild::getdata NOT devirtualizable due to case-inconsistent parent")
	}
	// Sibling method with consistent casing remains devirtualizable
	if m, ok := idx.ResolveInstanceMethod("ParentCls", "stable"); !ok || m.ExactName != "stable" {
		t.Fatalf("expected ParentCls::stable devirtualizable, got ok=%v m=%+v", ok, m)
	}

	// Subclass __set must block direct property write on ParentCls, while read stays safe!
	if _, ok := idx.CanDirectReadProp("ParentCls", "x"); !ok {
		t.Fatalf("expected ParentCls::$x still direct-readable despite subclass __set")
	}
	if _, ok := idx.CanDirectWriteProp("ParentCls", "x"); ok {
		t.Fatalf("expected ParentCls::$x NOT direct-writable because BadCaseChild defines __set")
	}

	// Unknown external parent -> cannot prove parent has no __set, so direct write must be blocked!
	if _, ok := idx.CanDirectWriteProp("ExtParentChild", "y"); ok {
		t.Fatalf("expected ExtParentChild::$y NOT direct-writable when parent is external/unresolved")
	}
	if _, ok := idx.CanDirectReadProp("ExtParentChild", "y"); !ok {
		t.Fatalf("expected ExtParentChild::$y direct-readable (initialized in __php_init_props)")
	}
}

func TestBuildModuleIndex_DynamicUnsetAndByRefMethod(t *testing.T) {
	files := parseTestPHP(t, map[string]string{
		"c.php": `<?php
class DynUnset {
    public $a = 1;
    public function clear($k) { unset($this->$k); }
    public function mutate(&$v) { $v = 2; }
}
`,
	})
	idx := BuildModuleIndex(files)
	if _, ok := idx.CanDirectReadProp("DynUnset", "a"); ok {
		t.Fatalf("expected dynamic unset($this->$k) to disable direct prop reads")
	}
	if _, ok := idx.ResolveInstanceMethod("DynUnset", "mutate"); ok {
		t.Fatalf("expected by-ref method to not be marked direct non-byref devirtualizable")
	}
}

func TestBuildModuleIndex_ConditionalDuplicateAndExternalTrait(t *testing.T) {
	files := parseTestPHP(t, map[string]string{
		"dup.php": `<?php
if (true) {
    class MaybeCls implements \ArrayAccess {
        use UnknownExtTrait;
        public $shared = 1;
        public $onlyA = 2;
        public function foo(): int { return 1; }
        public function __get($k) { return null; }
        public function __isset($k) { return false; }
        public function __call($n, $a) { return null; }
        public static function __callStatic($n, $a) { return null; }
    }
} else {
    class MaybeCls {
        public $shared = 1;
        public function foo(): string { return 'a'; }
    }
}
`,
	})
	idx := BuildModuleIndex(files)
	ci := idx.LookupClass("MaybeCls")
	if ci == nil {
		t.Fatalf("expected MaybeCls registered")
	}
	if !ci.HasArrayAcc || !ci.HasMagicGet || !ci.HasMagicIsset || !ci.HasMagicCall || !ci.HasMagicCallS || !ci.DynamicUnset {
		t.Fatalf("expected external trait & magic flags merged conservatively: %+v", ci)
	}
	if _, hasOnlyA := ci.DeclaredProps["onlyA"]; hasOnlyA {
		t.Fatalf("expected duplicate conditional class to intersect declared properties")
	}
	if m, ok := idx.ResolveInstanceMethod("MaybeCls", "foo"); !ok || m.ReturnType.Kind != TyUnknown {
		t.Fatalf("expected duplicate class method foo to join int+string -> TyUnknown, got ok=%v m=%+v", ok, m)
	}
}
