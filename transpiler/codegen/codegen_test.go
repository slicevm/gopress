package codegen

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func TestTranspileAndExecuteRealPHPInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
// Tests inline HTML, arrays, foreach, OOP + traits, closures, preg_replace_callback, ob_start, match, global
trait GreeterTrait {
    public function greet($who) {
        return "Hello, " . $who;
    }
}

class DemoPlugin {
    use GreeterTrait;
    public static $version = "2.0";
    private $locale = "en_US";
    public function locale() {
        return $this->locale;
    }
    public function render($items) {
        ob_start();
        ?><ul class="list"><?php
        foreach ($items as $k => $v) {
            echo "<li>" . $k . ":" . strtoupper($v) . "</li>";
        }
        ?></ul><?php
        return ob_get_clean();
    }
}

$p = new DemoPlugin();
$prefix = "TAG";
$replaced = preg_replace_callback('/\[(\w+)\]/', function ($m) use ($prefix) {
    return $prefix . "=" . $m[1];
}, "val=[alpha] and [beta]");

$tier = match (2) {
    1 => "one",
    2 => "two",
    default => "other",
};

// Regression test: duplicate global declarations + dynamic variable-variable assignment ($$k = $v)
global $g_shared;
global $g_shared;
$g_shared = "GVAL";
$dynName = "dyn_var";
$$dynName = "DYN";

echo $p->greet("GoPress") . "|" . DemoPlugin::$version . "|" . $p->locale() . "|" . $replaced . "|" . $tier . "|" . $g_shared . "|" . $GLOBALS["dyn_var"] . "|" . $p->render(["a" => "foo", "b" => "bar"]);
`

	astFile, err := parser.ParseSource(ctx, "demo.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}

	tmpDir := t.TempDir()
	// Dynamically copy all php-rt TypeScript modules into tmpDir
	rtSrcDir := filepath.Join(repoRoot, "runtime", "php-rt")
	entries, err := os.ReadDir(rtSrcDir)
	if err != nil {
		t.Fatalf("read php-rt dir: %v", err)
	}
	_ = os.MkdirAll(filepath.Join(tmpDir, "php-rt"), 0o755)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".ts") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(rtSrcDir, ent.Name()))
		if err != nil {
			t.Fatalf("read rt %s: %v", ent.Name(), err)
		}
		_ = os.WriteFile(filepath.Join(tmpDir, "php-rt", ent.Name()), data, 0o644)
	}

	tsCode, rep := EmitFile(*astFile, "demo.php", "./php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}
	_ = os.WriteFile(filepath.Join(tmpDir, "demo.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { register } from "./demo.ts";
const ctx = new PhpContext();
register(ctx);
ctx.requireFile("demo.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "run.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s\n\ngenerated TS:\n%s", err, string(outBytes), tsCode)
	}
	got := strings.TrimSpace(string(outBytes))
	want := `Hello, GoPress|2.0|en_US|val=TAG=alpha and TAG=beta|two|GVAL|DYN|<ul class="list"><li>a:FOO</li><li>b:BAR</li></ul>`
	if got != want {
		t.Fatalf("transpiled PHP output mismatch:\nwant: %s\ngot:  %s", want, got)
	}
}
