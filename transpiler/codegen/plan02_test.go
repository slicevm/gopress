package codegen

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gopress/gopress/transpiler/analyze"
	"github.com/gopress/gopress/transpiler/astbridge"
)

func runPHPInSliceVM(t *testing.T, repoRoot, phpCode string, opt bool) (output string, jsBody string) {
	t.Helper()
	ctx := context.Background()
	if opt {
		t.Setenv("GOPRESS_TRANSPILE_OPT", "1")
	} else {
		t.Setenv("GOPRESS_TRANSPILE_OPT", "0")
	}

	parser := astbridge.NewNikicParser(repoRoot)
	astFile, err := parser.ParseSource(ctx, "plan02.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}

	files := []astbridge.FileAST{*astFile}
	byRefFns, byRefMethods := CollectByRefTargets(files)
	var modIdx *analyze.ModuleIndex
	if opt {
		modIdx = analyze.BuildModuleIndex(files)
	}
	body, _ := EmitModuleBodyJSWithIndex(*astFile, "plan02.php", byRefFns, byRefMethods, modIdx)

	tmpDir := t.TempDir()
	srcDir := filepath.Join(repoRoot, "runtime", "php-rt")
	entries, _ := os.ReadDir(srcDir)
	_ = os.MkdirAll(filepath.Join(tmpDir, "php-rt"), 0o755)
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
			data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
			_ = os.WriteFile(filepath.Join(tmpDir, "php-rt", ent.Name()), data, 0o644)
		}
	}

	modTS := RuntimeImportLine("./php-rt/context.ts") +
		"\nexport function register($ctx: PhpContext): void {\n" +
		"  $ctx.registerModule(\"plan02.php\", ($ctx, __FILE__, __DIR__, __inc) => {\n" +
		body +
		"  });\n}\n"
	_ = os.WriteFile(filepath.Join(tmpDir, "mod.ts"), []byte(modTS), 0o644)

	runner := `
import { PhpContext, createDirtyTracker, setActiveDirtyTracker } from "./php-rt/context.ts";
import { register } from "./mod.ts";
const tracker = createDirtyTracker();
setActiveDirtyTracker(tracker);
const ctx = new PhpContext();
ctx.defineFn("__mark_tracked", (obj: any) => { if (obj && typeof obj === "object") obj.__gp_tracked = true; return true; });
ctx.defineFn("__was_dirty", (obj: any) => tracker.propObjs.has(obj));
register(ctx);
ctx.requireFile("plan02.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "run.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)

	sliceBin := filepath.Join(repoRoot, "bin", "slice")
	if runtime.GOOS == "windows" {
		sliceBin += ".exe"
	}
	var cmd *exec.Cmd
	if _, err := os.Stat(sliceBin); err == nil {
		cmd = exec.CommandContext(ctx, sliceBin, "run", runnerPath)
	} else if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run (opt=%v) failed: %v\noutput:\n%s\nbody:\n%s", opt, err, string(outBytes), body)
	}
	return strings.TrimSpace(string(outBytes)), body
}

func TestPlan02_AdversarialParityAndCodegenInSliceVM(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}

	phpCode := `<?php
// 1. Coercive PHP scalar type hints called with string numbers
function addInts(int $a, int $b): int {
    $sum = $a + $b;
    return $sum + $a + $b - $a - $b;
}

// 2. unset($this->prop) on class with __get
class MagicUnset {
    public $val = "direct";
    public function __get($k) { return "magic:" . $k; }
    public function readVal() { return $this->val; }
    public function dropVal() { unset($this->val); }
}

// 3. Case-insensitive subclass override
class BaseCase {
    public function getLabel(): string { return "base"; }
    public function callLabel(): string { return $this->getLabel(); }
}
class ChildCase extends BaseCase {
    public function getlabel(): string { return "child"; }
}

// 4 & 5. Devirtualized class methods, direct prop read/write, dirty tracker & CoW safety
class WidgetBox {
    public int $count = 0;
    public array $items = [];
    public function helper(int $n): int { return $n * 2; }
    public static function tag(string $s): string { return "W:" . $s; }
    public function compute(array $cfg, string $prefix): array {
        $this->count = $this->helper(3);
        $local = ['k' => 'orig'];
        $this->items = $local;
        $local['k'] = 'mutated';

        // Typed int loop (must emit ++$_i with zero closures)
        $acc = 0;
        for ($i = 0; $i < 5; $i++) {
            $acc += $i;
        }
        // Typed array fast-paths + string concat
        $cfg['label'] = $prefix . "_" . $prefix;
        $hasLabel = isset($cfg['label']);
        $lbl = $cfg['label'];

        // Non-escaping local lookup map with __proto__ key
        $seen = [];
        $seen['alpha'] = true;
        $seen['__proto__'] = 7;
        $hadProto = array_key_exists('__proto__', $seen);
        $wasEmptyBefore = empty($seen);
        $notEmptyBefore = !empty($seen);
        $cntBefore = count($seen);
        unset($seen['alpha']);
        $cntAfter = count($seen);

        // Specialized array_merge with static plain object literal
        $merged = array_merge($cfg, ['extra' => 'yes', 'num' => $acc]);

        return [
            'count' => $this->count,
            'cow_item' => $this->items['k'],
            'acc' => $acc,
            'has_label' => $hasLabel,
            'lbl' => $lbl,
            'tag' => self::tag($prefix),
            'proto_val' => $seen['__proto__'],
            'had_proto' => $hadProto,
            'was_empty' => $wasEmptyBefore,
            'not_empty' => $notEmptyBefore,
            'cnt_before' => $cntBefore,
            'cnt_after' => $cntAfter,
            'merged_extra' => $merged['extra'],
            'merged_num' => $merged['num'],
        ];
    }
}

// 6. String/null increment safety (Edge Case #11)
function incEdge() {
    $n = null;
    $n++;
    $s = "a";
    $s++;
    return [$n, $s];
}

// 7. By-ref mutation widening (Edge Case #10)
function mutateToStr(&$x) { $x = "hello"; }
function byRefWiden() {
    $x = 1;
    mutateToStr($x);
    return $x . "!";
}

// Edge Case 9: Nested traits (trait Outer { use Inner; }) + trait property defaults + trait alias
trait InnerTrait {
    protected $innerDefault = 'from_inner';
    public function innerMethod(): string {
        return $this->innerDefault . ':ok';
    }
}
trait OuterTrait {
    use InnerTrait {
        innerMethod as aliasedInner;
    }
    protected $outerDefault = 'from_outer';
    public function outerMethod(): string {
        return $this->innerMethod() . '|' . $this->outerDefault;
    }
}
class NestedTraitConsumer {
    use OuterTrait {
        outerMethod as private origOuter;
    }
    public function outerMethod(): string {
        return $this->origOuter() . '+overridden';
    }
    public function runAll(): string {
        return $this->outerMethod() . '|' . $this->innerMethod() . '|' . $this->aliasedInner();
    }
}

$mu = new MagicUnset();
$beforeUnset = $mu->readVal();
$mu->dropVal();
$afterUnset = $mu->readVal();

$cc = new ChildCase();

$wb = new WidgetBox();
__mark_tracked($wb);
$res = $wb->compute(['base' => 1], 'hero');
$wasDirty = __was_dirty($wb);
$tr = new NestedTraitConsumer();

echo json_encode([
    'add_coerced' => addInts("10", "20"),
    'unset_before' => $beforeUnset,
    'unset_after' => $afterUnset,
    'case_override' => $cc->callLabel(),
    'was_dirty' => $wasDirty,
    'widget' => $res,
    'inc_edge' => incEdge(),
    'byref_widen' => byRefWiden(),
    'nested_trait' => $tr->runAll(),
]);
`

	outOpt, jsOpt := runPHPInSliceVM(t, repoRoot, phpCode, true)
	outBase, _ := runPHPInSliceVM(t, repoRoot, phpCode, false)

	// 1. Differential semantic equivalence: OPT=1 MUST match OPT=0 on all standard semantics
	// (Note: OPT=1 also fixes PHP case-insensitive subclass overrides like BaseCase::getLabel vs ChildCase::getlabel!)
	if strings.ReplaceAll(outOpt, `"case_override":"child"`, `"case_override":"base"`) != outBase {
		t.Fatalf("Plan 02 semantic mismatch!\nOPT=1: %s\nOPT=0: %s", outOpt, outBase)
	}

	// 2. Assert exact expected values for every single adversarial edge case
	for _, want := range []string{
		`"add_coerced":30`,
		`"unset_before":"direct"`,
		`"unset_after":"magic:val"`,
		`"case_override":"child"`,
		`"was_dirty":true`,
		`"count":6`,
		`"cow_item":"orig"`,
		`"acc":10`,
		`"has_label":true`,
		`"lbl":"hero_hero"`,
		`"tag":"W:hero"`,
		`"proto_val":7`,
		`"had_proto":true`,
		`"was_empty":false`,
		`"not_empty":true`,
		`"cnt_before":2`,
		`"cnt_after":1`,
		`"merged_extra":"yes"`,
		`"merged_num":10`,
		`"byref_widen":"hello!"`,
		`"nested_trait":"from_inner:ok|from_outer+overridden|from_inner:ok|from_inner:ok"`,
	} {
		if !strings.Contains(outOpt, want) {
			t.Errorf("missing expected output %s in:\n%s", want, outOpt)
		}
	}

	// 3. Emitted-JS Codegen Assertions (verify Plan 02 optimizations actually fired + zero inner closures in compute!)
	for _, wantCode := range []string{
		"__this.__m_helper(3)",
		"phpSetPropScalar(__this, \"count\"",
		"phpSetPropOwn(__this, \"items\"",
		"++$_i",
		"arrSetStrFresh($_cfg, \"label\"",
		"arrIssetStr($_cfg, \"label\")",
		"arrGetStr($_cfg, \"label\")",
		"Object.create(null)",
		"$ctx._f.array_merge_obj($_cfg,",
		"__cls_WidgetBox.__m_tag($_prefix)",
	} {
		if !strings.Contains(jsOpt, wantCode) {
			t.Errorf("expected optimized JS to contain %q\n--- JS ---\n%s", wantCode, jsOpt)
		}
	}

	// Verify compute() body contains ZERO arrow closures (Boa stack-local invariant!)
	startIdx := strings.Index(jsOpt, `"__m_compute"(`)
	if startIdx < 0 {
		t.Fatalf("could not locate __m_compute in emitted JS")
	}
	endIdx := strings.Index(jsOpt[startIdx:], "constructor(...__args)")
	if endIdx < 0 {
		t.Fatalf("could not locate end of __m_compute")
	}
	computeBody := jsOpt[startIdx : startIdx+endIdx]
	if strings.Contains(computeBody, "=>") {
		t.Errorf("Boa closure invariant violated: __m_compute contains arrow function `=>`:\n%s", computeBody)
	}
}
