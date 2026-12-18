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

func TestCryptoSerializeAndKsesInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
$checks = [
  "md5" => md5("hello"),
  "md5_raw_hex" => bin2hex(md5("hello", true)),
  "sha1" => sha1("hello"),
  "crc32" => crc32("hello"),
  "sha256" => hash("sha256", "hello"),
  "sha384" => hash("sha384", "hello"),
  "sha512" => hash("sha512", "hello"),
  "crc32b" => hash("crc32b", "hello"),
  "hmac_sha256" => hash_hmac("sha256", "hello", "secret"),
  "hmac_md5" => hash_hmac("md5", "hello", "secret"),
  "hmac_b64" => base64_encode(hash_hmac("sha256", "hello", "secret", true)),
  "hash_eq_t" => hash_equals("abc123", "abc123"),
  "hash_eq_f" => hash_equals("abc123", "abc124"),
  "rand_len" => strlen(random_bytes(16)),
  "hex_rt" => hex2bin(bin2hex("GoPress!")),
  "ser_utf8" => serialize(["k" => "café", 2 => true, "n" => null]),
  "unser_k" => unserialize('a:3:{s:1:"k";s:5:"café";i:2;b:1;s:1:"n";N;}')["k"],
  "unser_safe" => is_object(unserialize('O:7:"EvilObj":1:{s:1:"a";i:1;}', ["allowed_classes" => false])),
  "maybe_ser" => maybe_serialize(["x" => 1]),
  "maybe_unser" => maybe_unserialize('a:1:{s:1:"x";i:1;}')["x"],
  "is_ser_t" => is_serialized('a:1:{i:0;s:2:"hi";}'),
  "is_ser_f" => is_serialized('plain text'),
  "kses_post_script" => wp_kses_post('<script>alert(1)</script><p class="ok" onclick="evil()">Hi</p>'),
  "kses_post_js_href" => wp_kses_post('<a href="java&#x09;script:alert(1)" title="t">click</a>'),
  "kses_post_img_err" => wp_kses_post('<img src="https://example.com/a.png" onerror="alert(1)" alt="pic" />'),
  "kses_data_div" => wp_kses_data('<div><strong>bold</strong> <a href="javascript:alert(1)">x</a></div>'),
  "kses_custom" => wp_kses('<p><em>ok</em> <span>no</span></p>', ["em" => []]),
  "kses_style_xss" => wp_kses_post('<p style="color:red;background:url(javascript:alert(1))">s</p>'),
  "esc_url_js" => esc_url('javascript:alert(1)'),
  "esc_url_obf" => esc_url('&#106;avascript:alert(1)'),
  "esc_url_ok" => esc_url('https://example.com/a?x=1&y=2'),
  "sanitize_txt" => sanitize_text_field("  <b>Hello</b> <script>x()</script> world \n "),
];
echo json_encode($checks);
`

	astFile, err := parser.ParseSource(ctx, "sec.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}

	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			t.Fatalf("read %s dir: %v", sub, err)
		}
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".ts") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(srcDir, ent.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", sub, ent.Name(), err)
			}
			_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
		}
	}

	tsCode, rep := EmitFile(*astFile, "sec.php", "./php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}
	_ = os.WriteFile(filepath.Join(tmpDir, "sec.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installFormattingAPI } from "./wp-sdk/formatting.ts";
import { register } from "./sec.ts";
const ctx = new PhpContext();
const bridge = new HostBridge({ hostUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080" }, "test");
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installFormattingAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("sec.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}

	gotStr := strings.TrimSpace(string(outBytes))
	expected := map[string]string{
		`"md5":"5d41402abc4b2a76b9719d911017c592"`:                                             "RFC 1321 MD5",
		`"md5_raw_hex":"5d41402abc4b2a76b9719d911017c592"`:                                     "MD5 raw binary + bin2hex",
		`"sha1":"aaf4c61ddcc5e8a2dabede0f3b482cd9aea9434d"`:                                    "FIPS 180-4 SHA-1",
		`"crc32":907060870`:                                                                     "IEEE CRC32",
		`"sha256":"2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"`:          "FIPS 180-4 SHA-256",
		`"sha384":"59e1748777448c69de6b800d7a33bbfb9ff1b463e44354c3553bcdb9c666fa90125a3c79f90397bdf5f6a13de828684f"`: "FIPS 180-4 SHA-384",
		`"sha512":"9b71d224bd62f3785d96d46ad3ea3d73319bfbc2890caadae2dff72519673ca72323c3d99ba5c11d7c7acc6e14b8c5da0c4663475c2e5c3adef46f73bcdec043"`: "FIPS 180-4 SHA-512",
		`"crc32b":"3610a686"`:                                                                   "hash crc32b",
		`"hmac_sha256":"88aab3ede8d3adf94d26ab90d3bafd4a2083070c3bcce9c014ee04a443847c0b"`:     "RFC 2104 HMAC-SHA256",
		`"hmac_md5":"bade63863c61ed0b3165806ecd6acefc"`:                                         "RFC 2104 HMAC-MD5",
		`"hmac_b64":"iKqz7ejTrflNJquQ07r9SiCDBww7zOnAFO4EpEOEfAs="`:                             "HMAC-SHA256 raw + base64",
		`"hash_eq_t":true`:                                                                      "hash_equals true",
		`"hash_eq_f":false`:                                                                     "hash_equals false",
		`"rand_len":16`:                                                                         "random_bytes(16)",
		`"hex_rt":"GoPress!"`:                                                                   "bin2hex/hex2bin roundtrip",
		`"ser_utf8":"a:3:{s:1:\"k\";s:5:\"café\";i:2;b:1;s:1:\"n\";N;}"`:                       "PHP serialize UTF-8 byte length",
		`"unser_k":"café"`:                                                                      "PHP unserialize UTF-8",
		`"unser_safe":true`:                                                                     "unserialize allowed_classes=false",
		`"maybe_ser":"a:1:{s:1:\"x\";i:1;}"`:                                                    "maybe_serialize",
		`"maybe_unser":1`:                                                                       "maybe_unserialize",
		`"is_ser_t":true`:                                                                       "is_serialized true",
		`"is_ser_f":false`:                                                                      "is_serialized false",
		`"kses_post_script":"alert(1)<p class=\"ok\">Hi</p>"`:                                   "wp_kses_post script + onclick strip",
		`"kses_post_js_href":"<a href=\"alert(1)\" title=\"t\">click</a>"`:                      "wp_kses_post obfuscated javascript: href",
		`"kses_post_img_err":"<img src=\"https://example.com/a.png\" alt=\"pic\" />"`:           "wp_kses_post img onerror strip",
		`"kses_data_div":"<strong>bold</strong> <a href=\"alert(1)\">x</a>"`:                    "wp_kses_data",
		`"kses_custom":"<em>ok</em> no"`:                                                        "wp_kses custom allowlist",
		`"kses_style_xss":"<p style=\"color:red\">s</p>"`:                                       "wp_kses style url(javascript:) strip",
		`"esc_url_js":""`:                                                                       "esc_url javascript:",
		`"esc_url_obf":""`:                                                                      "esc_url entity-obfuscated javascript:",
		`"esc_url_ok":"https://example.com/a?x=1&#038;y=2"`:                                     "esc_url ampersand display escaping",
		`"sanitize_txt":"Hello world"`:                                                          "sanitize_text_field",
	}
	for needle, label := range expected {
		if !strings.Contains(gotStr, needle) {
			t.Errorf("%s failed:\nmissing: %s\ngot:     %s", label, needle, gotStr)
		}
	}
}

func TestWPRewriteAndDynamicPermalinksInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
global $wp_rewrite;
$post = (object) ["ID" => 42, "post_type" => "post", "post_name" => "welcome", "post_date" => "2026-12-08 10:00:00"];
$page = (object) ["ID" => 7, "post_type" => "page", "post_name" => "about"];

$out = [
  "using_permalinks" => $wp_rewrite->using_permalinks(),
  "ep_mask" => EP_PERMALINK | EP_PAGES,
  "default_post_link" => get_permalink($post),
  "default_page_link" => get_permalink($page),
  "cat_struct" => $wp_rewrite->get_category_permastruct(),
  "term_cat" => get_term_link("engineering", "category"),
  "term_tag" => get_term_link("golang", "post_tag"),
  "qvar_custom" => get_query_var("section"),
];
set_query_var("custom_k", "hello-qv");
$out["qvar_set"] = get_query_var("custom_k");
echo json_encode($out);
`

	astFile, err := parser.ParseSource(ctx, "rw.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "rw.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "rw.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./rw.ts";
const ctx = new PhpContext();
const bridge = new HostBridge({ hostUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080" }, "test");
bridge.seedOptions({ permalink_structure: "/blog/%year%/%postname%/", category_base: "topics", tag_base: "labels" });
const state = { query: { QueryVars: { section: "api" }, Args: { Paged: 1 } }, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("rw.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"using_permalinks":true`,
		`"ep_mask":4097`,
		`"default_post_link":"http://localhost:8080/blog/2026/welcome/"`,
		`"default_page_link":"http://localhost:8080/about/"`,
		`"cat_struct":"/blog/topics/%category%"`,
		`"term_cat":"http://localhost:8080/topics/engineering/"`,
		`"term_tag":"http://localhost:8080/labels/golang/"`,
		`"qvar_custom":"api"`,
		`"qvar_set":"hello-qv"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestPhpMagicMethodsCatchFuncArgsAndByRefInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
// 1. Magic methods: __get, __set, __isset, __unset, __call, __callStatic, __toString, __invoke
class MagicBag {
    private $data = [];
    public function __get($k) { return isset($this->data[$k]) ? $this->data[$k] : "MISSING:" . $k; }
    public function __set($k, $v) { $this->data[$k] = $v; }
    public function __isset($k) { return isset($this->data[$k]); }
    public function __unset($k) { unset($this->data[$k]); }
    public function __call($name, $args) { return "call:" . $name . "(" . implode(",", $args) . ")"; }
    public static function __callStatic($name, $args) { return "static:" . $name . "(" . implode(",", $args) . ")"; }
    public function __toString() { return "Bag[" . count($this->data) . "]"; }
    public function __invoke($x, $y) { return $x * $y; }
    public function mutateVal(&$n) { $n += 10; }
}

$bag = new MagicBag();
$bag->alpha = "one";
$bag->beta = "two";
$hadBeta = isset($bag->beta);
unset($bag->beta);
$hadBetaAfter = isset($bag->beta);

// 2. Typed & union multi-catch
class FooErr extends Exception {}
class BarErr extends Exception {}
function testCatch($which) {
    try {
        if ($which === 1) throw new FooErr("foo");
        if ($which === 2) throw new BarErr("bar");
        throw new RuntimeException("rt");
    } catch (FooErr | BarErr $e) {
        return "union:" . $e->getMessage();
    } catch (RuntimeException $e) {
        return "rt:" . $e->getMessage();
    }
}

// 3. func_get_args / func_num_args / func_get_arg
function variadicSum($first) {
    $n = func_num_args();
    $all = func_get_args();
    $second = func_get_arg(1);
    $sum = 0;
    foreach ($all as $v) { $sum += $v; }
    return $n . ":" . $second . ":" . $sum;
}

// 4. Pass-by-reference function, method, closure, and parse_str
function bump(&$x, $by = 1) { $x += $by; }
$val = 5;
bump($val, 3);
$bag->mutateVal($val);
$clBump = function (&$n) { $n *= 2; };
$clBump($val);
parse_str("a=hello&b=world", $parsed);

// 5. Multi-level break 2 & continue 2
$pairs = [];
for ($i = 0; $i < 3; $i++) {
    for ($j = 0; $j < 3; $j++) {
        if ($i === 1 && $j === 1) continue 2;
        if ($i === 2 && $j === 1) break 2;
        $pairs[] = $i . "-" . $j;
    }
}

echo json_encode([
    "magic_get" => $bag->alpha,
    "magic_miss" => $bag->nope,
    "isset_before" => $hadBeta,
    "isset_after" => $hadBetaAfter,
    "magic_call" => $bag->hello("a", "b"),
    "magic_static" => MagicBag::ping("x", 9),
    "magic_str" => (string) $bag,
    "magic_invoke" => $bag(6, 7),
    "is_callable_obj" => is_callable($bag),
    "catch_foo" => testCatch(1),
    "catch_bar" => testCatch(2),
    "catch_rt" => testCatch(3),
    "func_args" => variadicSum(10, 20, 30),
    "byref_val" => $val,
    "parse_str_a" => $parsed["a"],
    "parse_str_b" => $parsed["b"],
    "jumps" => implode(",", $pairs),
]);
`

	astFile, err := parser.ParseSource(ctx, "lang.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}

	tmpDir := t.TempDir()
	rtSrcDir := filepath.Join(repoRoot, "runtime", "php-rt")
	entries, _ := os.ReadDir(rtSrcDir)
	_ = os.MkdirAll(filepath.Join(tmpDir, "php-rt"), 0o755)
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
			data, _ := os.ReadFile(filepath.Join(rtSrcDir, ent.Name()))
			_ = os.WriteFile(filepath.Join(tmpDir, "php-rt", ent.Name()), data, 0o644)
		}
	}

	tsCode, rep := EmitFile(*astFile, "lang.php", "./php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}
	_ = os.WriteFile(filepath.Join(tmpDir, "lang.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { register } from "./lang.ts";
const ctx = new PhpContext();
register(ctx);
ctx.requireFile("lang.php", true, false);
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

	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"magic_get":"one"`,
		`"magic_miss":"MISSING:nope"`,
		`"isset_before":true`,
		`"isset_after":false`,
		`"magic_call":"call:hello(a,b)"`,
		`"magic_static":"static:ping(x,9)"`,
		`"magic_str":"Bag[1]"`,
		`"magic_invoke":42`,
		`"is_callable_obj":true`,
		`"catch_foo":"union:foo"`,
		`"catch_bar":"union:bar"`,
		`"catch_rt":"rt:rt"`,
		`"func_args":"3:20:60"`,
		`"byref_val":36`,
		`"parse_str_a":"hello"`,
		`"parse_str_b":"world"`,
		`"jumps":"0-0,0-1,0-2,1-0,2-0"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestSettingsAPIMetaBoxesThemeModsAndActivationInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
// 1. Settings API
register_setting("demo_group", "demo_opt", ["default" => "defval", "sanitize_callback" => "trim"]);
add_settings_section("sec_main", "Main Section", function () { echo "<p>Intro</p>"; }, "demo_page");
add_settings_field("fld_key", "API Key", function ($args) {
    echo '<input type="text" name="demo_opt" value="' . esc_attr($args["val"]) . '" />';
}, "demo_page", "sec_main", ["label_for" => "demo_opt_id", "val" => "abc"]);
add_settings_error("demo_opt", "saved", "Settings saved.", "success");

ob_start();
settings_fields("demo_group");
do_settings_sections("demo_page");
submit_button("Save Demo");
settings_errors("demo_opt");
$settingsHtml = ob_get_clean();

// 2. Meta Boxes
add_meta_box("seo_box", "SEO Box", function ($post) { echo "Post:" . $post->ID; }, "post", "normal", "high");
add_meta_box("drop_box", "Drop Me", function () { echo "NO"; }, "post", "normal", "low");
remove_meta_box("drop_box", "post", "normal");
ob_start();
$boxCount = do_meta_boxes("post", "normal", (object) ["ID" => 99]);
$boxHtml = ob_get_clean();

// 3. Theme Mods
set_theme_mod("accent_color", "#2563eb");
$modBefore = get_theme_mod("accent_color", "#000");
remove_theme_mod("accent_color");
$modAfter = get_theme_mod("accent_color", "#000");

// 4. Activation Hook
$activated = false;
register_activation_hook("plugins/demo-plug/demo-plug.php", function () use (&$activated) {
    $activated = true;
});
do_action("activate_demo-plug/demo-plug.php");

echo json_encode([
    "has_option_page" => strpos($settingsHtml, 'name="option_page" value="demo_group"') !== false,
    "has_section" => strpos($settingsHtml, '<h2>Main Section</h2>') !== false,
    "has_field" => strpos($settingsHtml, 'name="demo_opt" value="abc"') !== false,
    "has_submit" => strpos($settingsHtml, 'value="Save Demo"') !== false,
    "has_notice" => strpos($settingsHtml, 'Settings saved.') !== false,
    "box_count" => $boxCount,
    "box_has_seo" => strpos($boxHtml, 'Post:99') !== false,
    "box_no_drop" => strpos($boxHtml, 'Drop Me') === false,
    "mod_before" => $modBefore,
    "mod_after" => $modAfter,
    "activated" => $activated,
]);
`

	astFile, err := parser.ParseSource(ctx, "settings.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "settings.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "settings.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./settings.ts";
const ctx = new PhpContext();
const bridge = new HostBridge({ hostUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080" }, "test");
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "twentytwentyone", parentThemeSlug: "", isAdmin: true };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("settings.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"has_option_page":true`,
		`"has_section":true`,
		`"has_field":true`,
		`"has_submit":true`,
		`"has_notice":true`,
		`"box_count":1`,
		`"box_has_seo":true`,
		`"box_no_drop":true`,
		`"mod_before":"#2563eb"`,
		`"mod_after":"#000"`,
		`"activated":true`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestDynamicBlocksAndI18nInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
register_block_type("acme/price-card", [
    "attributes" => ["currency" => ["default" => "$"]],
    "render_callback" => function ($attrs, $content) {
        return '<div class="price-card">' . esc_html($attrs["currency"] . $attrs["amount"]) . ':' . $content . '</div>';
    },
]);
register_block_type_from_metadata("plugins/acme/blocks/hero/block.json", [
    "render_callback" => function ($attrs) {
        return '<section class="hero">' . esc_html($attrs["heading"]) . '</section>';
    },
]);

$sample = '<!-- wp:acme/price-card {"amount":"49"} -->Pro<!-- /wp:acme/price-card --><!-- wp:acme/hero {"heading":"Fast"} /-->';
$rendered = do_blocks($sample);

echo json_encode([
    "is_reg" => WP_Block_Type_Registry::get_instance()->is_registered("acme/price-card"),
    "is_meta_reg" => WP_Block_Type_Registry::get_instance()->is_registered("acme/hero"),
    "has_blocks" => has_blocks($sample),
    "has_card" => has_block("acme/price-card", $sample),
    "rendered" => $rendered,
    "locale" => get_locale(),
    "is_rtl" => is_rtl(),
]);
`

	astFile, err := parser.ParseSource(ctx, "blk.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "blk.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "blk.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./blk.ts";
const ctx = new PhpContext();
ctx.vfsFiles.set("plugins/acme/blocks/hero/block.json", JSON.stringify({ name: "acme/hero", title: "Hero" }));
const bridge = new HostBridge({ hostUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080" }, "test");
bridge.seedOptions({ WPLANG: "he_IL" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("blk.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"is_reg":true`,
		`"is_meta_reg":true`,
		`"has_blocks":true`,
		`"has_card":true`,
		`<div class=\"price-card\">$49:Pro</div><section class=\"hero\">Fast</section>`,
		`"locale":"he_IL"`,
		`"is_rtl":true`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestReflectionSPLAndDIContainerInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
// 1. Real constructor/method DI container using ReflectionClass, ReflectionMethod,
//    ReflectionParameter, ReflectionNamedType, and closure use (&$resolve_chain)
interface LoggerInterface {
    public function log(string $msg): string;
}
class MemoryLogger implements LoggerInterface {
    public function log(string $msg): string { return "[LOG]" . $msg; }
}
class OrderService {
    private $logger;
    private $prefix;
    public function init(LoggerInterface $logger, string $prefix = "ORD"): void {
        $this->logger = $logger;
        $this->prefix = $prefix;
    }
    public function place(int $id): string {
        return $this->logger->log($this->prefix . "#" . $id);
    }
}

class MiniContainer {
    private $map = [];
    public function bind(string $id, string $concrete): void { $this->map[$id] = $concrete; }
    public function get(string $id) {
        $chain = [];
        $resolve = function(string $target) use (&$chain, &$resolve) {
            $chain[] = $target;
            $cls = isset($this->map[$target]) ? $this->map[$target] : $target;
            $ref = new ReflectionClass($cls);
            $inst = $ref->newInstance();
            if ($ref->hasMethod("init")) {
                $m = $ref->getMethod("init");
                $args = [];
                foreach ($m->getParameters() as $p) {
                    $type = $p->getType();
                    if ($type instanceof ReflectionNamedType && !$type->isBuiltin()) {
                        $args[] = $resolve($type->getName());
                    } elseif ($p->isDefaultValueAvailable()) {
                        $args[] = $p->getDefaultValue();
                    }
                }
                $m->invokeArgs($inst, $args);
            }
            return $inst;
        };
        $obj = $resolve($id);
        return [$obj, $chain];
    }
}

$c = new MiniContainer();
$c->bind(LoggerInterface::class, MemoryLogger::class);
list($svc, $chain) = $c->get(OrderService::class);
$placed = $svc->place(42);

// 2. Standard PHP Interfaces: ArrayAccess, Countable, IteratorAggregate, JsonSerializable
class SmartBag implements ArrayAccess, Countable, IteratorAggregate, JsonSerializable {
    private $items = [];
    public function offsetExists($k): bool { return isset($this->items[$k]); }
    public function offsetGet($k) { return isset($this->items[$k]) ? $this->items[$k] : null; }
    public function offsetSet($k, $v): void {
        if ($k === null) { $this->items[] = $v; } else { $this->items[$k] = $v; }
    }
    public function offsetUnset($k): void { unset($this->items[$k]); }
    public function count(): int { return count($this->items); }
    public function getIterator() { return new ArrayIterator($this->items); }
    public function jsonSerialize() { return ["bag_count" => count($this->items), "keys" => array_keys($this->items)]; }
}

$bag = new SmartBag();
$bag["a"] = 10;
$bag["b"] = 20;
$bag["c"] = 30;
$hasB = isset($bag["b"]);
unset($bag["b"]);
$hasBAfter = isset($bag["b"]);
$iterPairs = [];
foreach ($bag as $k => $v) {
    $iterPairs[] = $k . "=" . $v;
}

// 3. instanceof / is_a / is_subclass_of / class_implements + VFS filesystem + generator closure + dirname(levels)
$logger = new MemoryLogger();
$impls = array_values(class_implements($bag));
sort($impls);
$genClosure = function($n) {
    for ($i = 1; $i <= $n; $i++) {
        yield "k" . $i => $i * 10;
    }
};
$genRes = [];
foreach ($genClosure(3) as $gk => $gv) {
    $genRes[] = $gk . ":" . $gv;
}
$reqRet = require "/var/www/html/wp-content/plugins/demo/sub/hello.php";

echo json_encode([
    "placed" => $placed,
    "chain" => $chain,
    "bag_count" => count($bag),
    "is_countable" => is_countable($bag),
    "has_b" => $hasB,
    "has_b_after" => $hasBAfter,
    "iter" => implode(",", $iterPairs),
    "json_bag" => json_encode($bag),
    "inst_iface" => ($logger instanceof LoggerInterface),
    "inst_array_access" => ($bag instanceof ArrayAccess),
    "is_a_iface" => is_a($logger, LoggerInterface::class),
    "is_sub_iface" => is_subclass_of(MemoryLogger::class, LoggerInterface::class),
    "impls" => implode(",", $impls),
    "vfs_readable" => is_readable("/var/www/html/wp-content/plugins/demo/sub/hello.php"),
    "vfs_scandir" => scandir("/var/www/html/wp-content/plugins/demo/sub"),
    "vfs_glob" => glob("/var/www/html/wp-content/plugins/demo/sub/*.php"),
    "gen_closure" => implode(",", $genRes),
    "dirname_2" => dirname("/var/www/html/wp-content/plugins/demo/sub", 2),
    "req_ret" => $reqRet,
]);
`

	astFile, err := parser.ParseSource(ctx, "refl.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "refl.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "refl.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { register } from "./refl.ts";
const ctx = new PhpContext();
ctx.registerModule("plugins/demo/sub/hello.php", () => undefined);
ctx.registerModule("plugins/demo/sub/world.php", () => undefined);
register(ctx);
ctx.requireFile("refl.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"placed":"[LOG]ORD#42"`,
		`"chain":["OrderService","LoggerInterface"]`,
		`"bag_count":2`,
		`"is_countable":true`,
		`"has_b":true`,
		`"has_b_after":false`,
		`"iter":"a=10,c=30"`,
		`"inst_iface":true`,
		`"inst_array_access":true`,
		`"is_a_iface":true`,
		`"is_sub_iface":true`,
		`"impls":"ArrayAccess,Countable,IteratorAggregate,JsonSerializable,Traversable"`,
		`"vfs_readable":true`,
		`"hello.php","world.php"`,
		`"gen_closure":"k1:10,k2:20,k3:30"`,
		`"dirname_2":"/var/www/html/wp-content/plugins"`,
		`"req_ret":1`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestWpdbPrepareCookiesRestAndObjectCacheInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
global $wpdb;

// 1. $wpdb->prepare() returns a real SQL string supporting %s, %d, %f, %i, %%, quoted '%s', and concatenation
$sql = $wpdb->prepare("SELECT * FROM %i WHERE slug = '%s' AND price > %f AND qty = %d AND note LIKE '%%promo%%'", "wp_products", "o'reilly", 19.95, 3);
$sql .= " LIMIT 5";

// 2. Real Set-Cookie (both positional and PHP 7.3+ options array) & header() / headers_list()
setcookie("wp_guest_cart", "abc|123", [
    "expires" => 1893456000,
    "path" => "/",
    "httponly" => true,
    "samesite" => "Lax",
]);
header("X-Store-Cache: MISS");
header("X-Store-Cache: HIT", true);
$hdrs = headers_list();

// 3. Real WP_REST_Request (ArrayAccess + params + json body + headers) & WP_REST_Response
$req = new WP_REST_Request("POST", "/wc/store/v1/cart/add-item");
$req->set_body('{"id":42,"quantity":2}');
$req->set_header("X-WC-Store-API-Nonce", "tok_999");
$resp = rest_ensure_response(["added" => $req["id"], "qty" => $req->get_param("quantity")]);
$resp->set_status(201);
$resp->header("X-Cart-Hash", "hash_xyz");

// 4. Virtual core admin include (wp-admin/includes/upgrade.php)
$incOk = require_once ABSPATH . "wp-admin/includes/upgrade.php";

echo json_encode([
    "is_str" => is_string($sql),
    "sql" => $sql,
    "hdrs" => $hdrs,
    "req_is_aa" => ($req instanceof ArrayAccess),
    "req_id" => $req["id"],
    "req_nonce" => $req->get_header("x-wc-store-api-nonce"),
    "resp_status" => $resp->get_status(),
    "resp_data" => $resp->get_data(),
    "inc_ok" => $incOk,
    "doing_ajax" => wp_doing_ajax(),
    "cache_supports" => wp_cache_supports("get_multiple"),
]);
`

	astFile, err := parser.ParseSource(ctx, "phaseb.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "phaseb.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "phaseb.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./phaseb.ts";
const ctx = new PhpContext();
ctx.constants.set("DOING_AJAX", true);
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("phaseb.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"is_str":true`,
		"SELECT * FROM `wp_products` WHERE slug = 'o''reilly' AND price > 19.95 AND qty = 3 AND note LIKE '%promo%' LIMIT 5",
		`Set-Cookie: wp_guest_cart=abc%7C123;`,
		`HttpOnly; SameSite=Lax`,
		`X-Store-Cache: HIT`,
		`"req_is_aa":true`,
		`"req_id":42`,
		`"req_nonce":"tok_999"`,
		`"resp_status":201`,
		`"inc_ok":1`,
		`"doing_ajax":true`,
		`"cache_supports":true`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestPhaseCCopyByValueArraysStaticOnInstanceAndWPHelpers(t *testing.T) {
	phpSrc := `<?php
function scale_deep( $val ) {
    if ( ! is_array( $val ) ) {
        return $val / 100;
    }
    foreach ( $val as $k => $v ) {
        $val[ $k ] = scale_deep( $v );
    }
    return $val;
}

class Ledger {
    protected $totals = array( 'items' => 29998, 'nested' => array( 'tax' => 500 ) );
    protected $changes = array();
    public static function table_name() {
        return 'wp_custom_ledger';
    }
    public function get_schema_table() {
        return $this->table_name();
    }
    public function set_nested_change( $group, $key, $val ) {
        $this->changes[ $group ][ $key ] = $val;
    }
    public function get_nested_change( $group, $key ) {
        return $this->changes[ $group ][ $key ] ?? '';
    }
    public function get_totals( $raw = false ) {
        return $raw ? $this->totals : scale_deep( $this->totals );
    }
}

function read_global_product() {
    global $live_prod;
    return $live_prod;
}

class MyRestCtrl extends WP_REST_Controller {
    public function __construct() {
        $this->namespace = 'custom/v1';
        $this->rest_base = 'items';
    }
}

$ledger = new Ledger();
$ledger->set_nested_change( 'billing', 'email', 'ada@gopress.dev' );
$GLOBALS['live_prod'] = 'Mechanical Keyboard';
$scaled1 = $ledger->get_totals( false );
$scaled2 = $ledger->get_totals( false );
$rawAfter = $ledger->get_totals( true );

$orig = array( 'a' => array( 'x' => 10 ) );
$copy = $orig;
$copy['a']['x'] = 99;

$auto = null;
$auto['x']['y'] = 'vivified';

$ctrl = new MyRestCtrl();
echo json_encode( array(
    'scaled1'      => $scaled1['items'],
    'scaled2'      => $scaled2['items'],
    'raw_items'    => $rawAfter['items'],
    'raw_tax'      => $rawAfter['nested']['tax'],
    'orig_x'       => $orig['a']['x'],
    'copy_x'       => $copy['a']['x'],
    'nested_email' => $ledger->get_nested_change( 'billing', 'email' ),
    'auto_xy'      => $auto['x']['y'],
    'live_global'  => read_global_product(),
    'callable_yes' => is_callable( array( $ledger, 'table_name' ) ),
    'callable_no'  => is_callable( array( $ledger, 'does_not_exist' ) ),
    'static_call'  => $ledger->get_schema_table(),
    'method_ex'    => method_exists( $ledger, 'table_name' ),
    'email_ok'     => is_email( 'ada@gopress.dev' ),
    'email_bad'    => is_email( 'not-an-email' ),
    'ids'          => wp_parse_id_list( '5, 12, 5, 3' ),
    'rest_prefix'  => rest_get_url_prefix(),
    'ctrl_params'  => array_keys( $ctrl->get_collection_params() ),
) );
`
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	ctx := context.Background()
	parser := astbridge.NewNikicParser(repoRoot)
	astFile, err := parser.ParseSource(ctx, "phasec_test.php", phpSrc)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "phasec_test.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "phasec_test.ts"), []byte(tsCode), 0o644)

	runner := `import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./phasec_test.ts";

const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "twentytwentyone" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "twentytwentyone", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("phasec_test.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "runner.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"scaled1":299.98`,
		`"scaled2":299.98`,
		`"raw_items":29998`,
		`"raw_tax":500`,
		`"orig_x":10`,
		`"copy_x":99`,
		`"nested_email":"ada@gopress.dev"`,
		`"auto_xy":"vivified"`,
		`"live_global":"Mechanical Keyboard"`,
		`"callable_yes":true`,
		`"callable_no":false`,
		`"static_call":"wp_custom_ledger"`,
		`"method_ex":true`,
		`"email_ok":"ada@gopress.dev"`,
		`"email_bad":false`,
		`"ids":[5,12,3]`,
		`"rest_prefix":"wp-json"`,
		`"page"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestPhaseDTraitParentCallForceBalanceTagsAndSprintf(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
trait GuardTrait {
	public function is_available($flag = true) {
		if (!$flag) { return false; }
		return parent::is_available();
	}
}
class BaseGateway {
	public $enabled = "yes";
	public function is_available() {
		return $this->enabled === "yes";
	}
}
class CodGateway extends BaseGateway {
	use GuardTrait;
}
class SubCodGateway extends CodGateway {}

$g1 = new CodGateway();
$g2 = new SubCodGateway();
$g3 = new CodGateway();
$g3->enabled = "no";

echo json_encode([
	"cod_ok" => $g1->is_available(true),
	"cod_blocked" => $g1->is_available(false),
	"sub_ok" => $g2->is_available(true),
	"disabled_ok" => $g3->is_available(true),
	"balanced_plain" => force_balance_tags("Cash on delivery"),
	"balanced_html" => force_balance_tags("<b>Pay <i>now"),
	"callable_fbt" => is_callable("force_balance_tags"),
	"fmt_float" => sprintf("%.6F", 1234.5),
	"fmt_pad" => sprintf("%04d-%.2f", 7, 19.9),
]);
`
	astFile, err := parser.ParseSource(ctx, "phased_test.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "phased_test.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "phased_test.ts"), []byte(tsCode), 0o644)

	runner := `import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./phased_test.ts";

const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "twentytwentyone" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "twentytwentyone", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("phased_test.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "runner.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"cod_ok":true`,
		`"cod_blocked":false`,
		`"sub_ok":true`,
		`"disabled_ok":false`,
		`"balanced_plain":"Cash on delivery"`,
		`"balanced_html":"<b>Pay <i>now</i></b>"`,
		`"callable_fbt":true`,
		`"fmt_float":"1234.500000"`,
		`"fmt_pad":"0007-19.90"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestPhaseEDateTimeArrayKeysWordwrapPasswordAndObjectCache(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
class SampleEntity {
	public $id;
	public $label;
	public function __construct($id, $label) {
		$this->id = $id;
		$this->label = $label;
	}
	public function describe() {
		return $this->id . ":" . $this->label;
	}
}

$dt = new DateTime("@1700000000");
$dt_mysql = $dt->format("Y-m-d H:i:s");
$dt->modify("+2 hours");
$dt_mod = $dt->format("Y-m-d H:i:s");
$dt_from = DateTime::createFromFormat("Y-m-d H:i:s", "2026-05-01 09:30:45");
$dt_from_fmt = $dt_from ? $dt_from->format("Y/m/d H:i") : "fail";

$meta = ["a" => "one", "b" => "two", "c" => "one", "d" => 1];
$keys_loose = array_keys($meta, "one", false);
$keys_strict = array_keys($meta, 1, true);
$keys_miss = array_keys($meta, "_nonexistent", true);

$wrapped = wordwrap("The quick brown fox jumps over the lazy dog", 15, "\n");
$pw = wp_generate_password(13, false);
$uuid = wp_generate_uuid4();
$rnd = wp_rand(10, 20);

wp_cache_add_non_persistent_groups(["entities"]);
$ent = new SampleEntity(42, "Keyboard");
wp_cache_set("e42", $ent, "entities");
$cached = wp_cache_get("e42", "entities");

function render_tpl($args) {
	ob_start();
	extract($args);
	include "email_tpl.php";
	return ob_get_clean();
}
$tpl_out = render_tpl(["customer" => "Grace Hopper", "order_obj" => $ent, "plain" => true]);

echo json_encode([
	"dt_mysql" => $dt_mysql,
	"dt_mod" => $dt_mod,
	"dt_from" => $dt_from_fmt,
	"keys_loose" => $keys_loose,
	"keys_strict" => $keys_strict,
	"keys_miss_cnt" => count($keys_miss),
	"wrapped" => $wrapped,
	"pw_len" => strlen($pw),
	"uuid_ok" => preg_match('/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/', $uuid) === 1,
	"rnd_ok" => $rnd >= 10 && $rnd <= 20,
	"cached_is_obj" => $cached instanceof SampleEntity,
	"cached_desc" => $cached instanceof SampleEntity ? $cached->describe() : "bad",
	"tpl_out" => $tpl_out,
]);
`
	tplCode := `<?php echo $customer . "|" . $order_obj->describe() . "|" . ($plain ? "yes" : "no");`
	astFile, err := parser.ParseSource(ctx, "phasee_test.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	tplAst, err := parser.ParseSource(ctx, "email_tpl.php", tplCode)
	if err != nil {
		t.Fatalf("parse tpl: %v", err)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "phasee_test.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "phasee_test.ts"), []byte(tsCode), 0o644)
	tplTs, _ := EmitFile(*tplAst, "email_tpl.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "email_tpl.ts"), []byte(tplTs), 0o644)

	runner := `import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./phasee_test.ts";
import { register as registerTpl } from "./email_tpl.ts";

const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "twentytwentyone" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "twentytwentyone", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
registerTpl(ctx);
ctx.requireFile("phasee_test.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "runner.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"dt_mysql":"2023-11-14 22:13:20"`,
		`"dt_mod":"2023-11-15 00:13:20"`,
		`"dt_from":"2026/05/01 09:30"`,
		`"keys_loose":["a","c"]`,
		`"keys_strict":["d"]`,
		`"keys_miss_cnt":0`,
		`"wrapped":"The quick brown\nfox jumps over\nthe lazy dog"`,
		`"pw_len":13`,
		`"uuid_ok":true`,
		`"rnd_ok":true`,
		`"cached_is_obj":true`,
		`"cached_desc":"42:Keyboard"`,
		`"tpl_out":"Grace Hopper|42:Keyboard|yes"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

// TestLateStaticBindingAndCOWArrays verifies general PHP Late Static Binding (get_called_class,
// 0-arg get_class, static::class, $obj::class, parent::class, instanceof static, instance static::
// method/constant dispatch), namespace-scoped constant fallback, and O(1) Copy-on-Write PhpArray isolation.
func TestLateStaticBindingAndCOWArrays(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
namespace Acme\Widgets;

define('GLOBAL_FALLBACK_CONST', 'global-ok');
define('Acme\\Widgets\\NS_CONST', 'ns-ok');

class BaseElement {
    const KIND = 'base';
    public static function tag() { return 'base-tag'; }
    public function describe() {
        return get_called_class() . '|' . get_class() . '|' . static::class . '|' . static::KIND . '|' . static::tag();
    }
    public function isSameStatic($other) {
        return $other instanceof static;
    }
}

class HeroWidget extends BaseElement {
    const KIND = 'hero';
    public static function tag() { return 'hero-tag'; }
    public function parentName() { return parent::class; }
}

$hero = new HeroWidget();
$base = new BaseElement();

// O(1) Copy-on-Write PhpArray nested mutation isolation
$orig = ['meta' => ['color' => 'navy', 'sizes' => ['sm', 'md']], 'count' => 1];
$copy = $orig;
$copy['meta']['color'] = 'indigo';
$copy['meta']['sizes'][] = 'lg';
$copy['count'] = 2;

echo json_encode([
    'desc' => $hero->describe(),
    'obj_cls' => $hero::class,
    'parent_cls' => $hero->parentName(),
    'inst_hero_in_hero' => $hero->isSameStatic(new HeroWidget()),
    'inst_base_in_hero' => $hero->isSameStatic($base),
    'ns_const' => NS_CONST,
    'global_const' => GLOBAL_FALLBACK_CONST,
    'orig_color' => $orig['meta']['color'],
    'copy_color' => $copy['meta']['color'],
    'orig_sizes' => count($orig['meta']['sizes']),
    'copy_sizes' => count($copy['meta']['sizes']),
    'orig_count' => $orig['count'],
    'copy_count' => $copy['count'],
]);
`
	astFile, err := parser.ParseSource(ctx, "lsb_cow.php", phpCode)
	if err != nil || len(astFile.Errors) > 0 {
		t.Fatalf("parse php: err=%v errs=%v", err, astFile.Errors)
	}

	tmpDir := t.TempDir()
	rtSrcDir := filepath.Join(repoRoot, "runtime", "php-rt")
	entries, _ := os.ReadDir(rtSrcDir)
	_ = os.MkdirAll(filepath.Join(tmpDir, "php-rt"), 0o755)
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
			data, _ := os.ReadFile(filepath.Join(rtSrcDir, ent.Name()))
			_ = os.WriteFile(filepath.Join(tmpDir, "php-rt", ent.Name()), data, 0o644)
		}
	}

	tsCode, rep := EmitFile(*astFile, "lsb_cow.php", "./php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}
	_ = os.WriteFile(filepath.Join(tmpDir, "lsb_cow.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { register } from "./lsb_cow.ts";
const ctx = new PhpContext();
register(ctx);
ctx.requireFile("lsb_cow.php", true, false);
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
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"desc":"Acme\\Widgets\\HeroWidget|Acme\\Widgets\\BaseElement|Acme\\Widgets\\HeroWidget|hero|hero-tag"`,
		`"obj_cls":"Acme\\Widgets\\HeroWidget"`,
		`"parent_cls":"Acme\\Widgets\\BaseElement"`,
		`"inst_hero_in_hero":true`,
		`"inst_base_in_hero":false`,
		`"ns_const":"ns-ok"`,
		`"global_const":"global-ok"`,
		`"orig_color":"navy"`,
		`"copy_color":"indigo"`,
		`"orig_sizes":2`,
		`"copy_sizes":3`,
		`"orig_count":1`,
		`"copy_count":2`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestPhpStrictEqTraitPrecedenceClosureAndWpCompatInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
trait DefaultBehavior {
    public function label() { return 'from-trait'; }
    public function onlyTrait() { return 'trait-only'; }
}
class BaseItem {
    public function label() { return 'from-parent'; }
}
class OverrideItem extends BaseItem {
    use DefaultBehavior;
    public function label() { return 'from-class'; }
}
class InheritTraitItem extends BaseItem {
    use DefaultBehavior;
}
class SecretBox {
    private $secret = 's3cr3t';
    public function reveal() { return $this->secret; }
}

$emptyA = [];
$emptyB = [];
$arr1 = ['a' => 1, 'b' => 2];
$arr2 = ['a' => 1, 'b' => 2];
$arrReordered = ['b' => 2, 'a' => 1];

$box = new SecretBox();
$reader = Closure::bind(function () { return $this->secret; }, $box, SecretBox::class);
$fromCb = Closure::fromCallable([$box, 'reveal']);

$merged = array_merge_recursive(['k' => ['a' => 1]], ['k' => ['b' => 2]]);

wp_register_script('demo-remove', '/demo.js', [], '1.0', false);
wp_enqueue_script('demo-remove');
$wasEnqueued = wp_script_is('demo-remove', 'enqueued');
wp_dequeue_script('demo-remove');
$afterDequeue = wp_script_is('demo-remove', 'enqueued');

$deepCleaned = wp_kses_post_deep(['nonce' => 'abc123', 'nested' => ['html' => '<b>ok</b><script>bad()</script>']]);

echo json_encode([
    'empty_strict_eq' => ($emptyA === $emptyB),
    'empty_strict_neq' => ([] !== $emptyA),
    'arr_strict_eq' => ($arr1 === $arr2),
    'arr_order_neq' => ($arr1 !== $arrReordered),
    'class_overrides_trait' => (new OverrideItem())->label(),
    'trait_overrides_parent' => (new InheritTraitItem())->label(),
    'trait_method' => (new OverrideItem())->onlyTrait(),
    'closure_bind' => $reader(),
    'closure_from_callable' => $fromCb(),
    'ucwords_sep' => ucwords('foo-bar_baz', '-_'),
    'merge_rec_a' => $merged['k']['a'],
    'merge_rec_b' => $merged['k']['b'],
    'has_reveal' => in_array('reveal', get_class_methods(SecretBox::class), true),
    'was_enqueued' => $wasEnqueued,
    'after_dequeue' => $afterDequeue,
    'deep_nonce' => $deepCleaned['nonce'],
    'deep_html' => $deepCleaned['nested']['html'],
]);
`
	astFile, err := parser.ParseSource(ctx, "compat.php", phpCode)
	if err != nil || len(astFile.Errors) > 0 {
		t.Fatalf("parse php: err=%v errs=%v", err, astFile.Errors)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "compat.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "compat.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./compat.ts";
const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "", parentThemeSlug: "" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("compat.php", true, false);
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"empty_strict_eq":true`,
		`"empty_strict_neq":false`,
		`"arr_strict_eq":true`,
		`"arr_order_neq":true`,
		`"class_overrides_trait":"from-class"`,
		`"trait_overrides_parent":"from-trait"`,
		`"trait_method":"trait-only"`,
		`"closure_bind":"s3cr3t"`,
		`"closure_from_callable":"s3cr3t"`,
		`"ucwords_sep":"Foo-Bar_Baz"`,
		`"merge_rec_a":1`,
		`"merge_rec_b":2`,
		`"has_reveal":true`,
		`"was_enqueued":true`,
		`"after_dequeue":false`,
		`"deep_nonce":"abc123"`,
		`"deep_html":"<b>ok</b>bad()"`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestFastRuntimeHelpersAndDirtyTrackerBoxInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
class Box {
    public $val = 10;
    public $items = [];
    public function add($n) {
        $this->val += $n;
        $this->items['k'] = $this->val;
        $this->items['nested']['a'] = 7;
        $this->items['deep']['x']['y'] = 9;
        return $this->val;
    }
    public static function make($v) {
        $x = new self();
        $x->val = $v;
        return $x;
    }
}
$b = new Box();
$sum = $b->add(5);
$chained = Box::make(3)->add(4);
$nestedCall = Box::make(1)->add(Box::make(2)->add(3));
$loopSum = 0;
for ($i = 0; $i < 4; $i++) {
    $loopSum += $i;
}
$list = [1, 2, 3];
$assoc = ['0' => 'zero', '-5' => 'neg', '01' => 'leadzero', 'name' => 'ok'];
$objA = ['type' => 'text', 'tab' => 'content', 'toString' => 'safe-key'];
$objB = ['tab' => 'style', 'label' => 'Heading'];
$mergedObj = array_merge($objA, $objB);
$promoted = $objA;
$promoted[0] = 'promoted-int';
$cowOut = [];
foreach ($list as $v) {
    $list[] = 99;
    $cowOut[] = $v;
}
echo json_encode([
    'sum' => $sum,
    'is_arr' => is_array($list),
    'is_str' => is_string('abc'),
    'is_null' => is_null(null),
    'is_bool' => is_bool(true),
    'is_int' => is_int(42),
    'is_obj' => is_object($b),
    'cnt' => count($list),
    'slen' => strlen('hello'),
    'has_neg' => array_key_exists(-5, $assoc),
    'has_lead' => array_key_exists('01', $assoc),
    'cow_cnt' => count($cowOut),
    'merged_tab' => $mergedObj['tab'],
    'merged_ts' => $mergedObj['toString'],
    'merged_cnt' => count($mergedObj),
    'orig_obj_tab' => $objA['tab'],
    'promoted_0' => $promoted[0],
    'promoted_cnt' => count($promoted),
    'inst_box' => ($b instanceof Box),
    'chained' => $chained,
    'nested_call' => $nestedCall,
    'loop_sum' => $loopSum,
    'deep_val' => $b->items['deep']['x']['y'],
]);
`
	astFile, err := parser.ParseSource(ctx, "fast.php", phpCode)
	if err != nil || len(astFile.Errors) > 0 {
		t.Fatalf("parse php: err=%v errs=%v", err, astFile.Errors)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		entries, _ := os.ReadDir(srcDir)
		_ = os.MkdirAll(filepath.Join(tmpDir, sub), 0o755)
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".ts") {
				data, _ := os.ReadFile(filepath.Join(srcDir, ent.Name()))
				_ = os.WriteFile(filepath.Join(tmpDir, sub, ent.Name()), data, 0o644)
			}
		}
	}
	tsCode, _ := EmitFile(*astFile, "fast.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "fast.ts"), []byte(tsCode), 0o644)

	for _, tok := range []string{"phpList(", "phpObj({ __proto__: null,", "$ctx._f.array_merge(", "phpIsArray(", "phpCount(", "phpKeyExists(", "phpIterVals(", "__cc_0", "phpSet2(", "phpSet3(", "phpMethodFn("} {
		if !strings.Contains(tsCode, tok) {
			t.Errorf("expected emitted TS to contain %q", tok)
		}
	}

	runner := `
import { PhpContext, PhpArray, createDirtyTracker, setActiveDirtyTracker, phpPropSet } from "./php-rt/context.ts";
import { register } from "./fast.ts";
const t1 = createDirtyTracker();
setActiveDirtyTracker(t1);
const trackedObj: any = { x: 1, __gp_tracked: true };
phpPropSet(trackedObj, "x", 2);
phpPropSet(trackedObj, "y", 3);
const trackedArr = new PhpArray();
trackedArr.snapshotRaw();
trackedArr.set("a", 1);

const ctx = new PhpContext();
register(ctx);
ctx.requireFile("fast.php", true, false);
console.log(JSON.stringify({
  php: JSON.parse(ctx.flushRootOutput()),
  tracked_props: t1.propObjs.has(trackedObj),
  tracked_new: t1.newPropObjs.has(trackedObj),
  tracked_arrs: t1.arrs.includes(trackedArr),
}));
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
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	gotStr := strings.TrimSpace(string(outBytes))
	for _, want := range []string{
		`"sum":15`,
		`"is_arr":true`,
		`"is_str":true`,
		`"is_null":true`,
		`"is_bool":true`,
		`"is_int":true`,
		`"is_obj":true`,
		`"cnt":6`,
		`"slen":5`,
		`"has_neg":true`,
		`"has_lead":true`,
		`"cow_cnt":3`,
		`"merged_tab":"style"`,
		`"merged_ts":"safe-key"`,
		`"merged_cnt":4`,
		`"orig_obj_tab":"content"`,
		`"promoted_0":"promoted-int"`,
		`"promoted_cnt":4`,
		`"inst_box":true`,
		`"chained":7`,
		`"nested_call":6`,
		`"loop_sum":6`,
		`"deep_val":9`,
		`"tracked_props":true`,
		`"tracked_new":true`,
		`"tracked_arrs":true`,
	} {
		if !strings.Contains(gotStr, want) {
			t.Errorf("missing %s in output:\n%s", want, gotStr)
		}
	}
}

func TestSelfAndStaticNonStaticCallInsideInstanceMethod(t *testing.T) {
	phpSrc := `<?php
class BaseLoader {
    public $log = array();
    public function record( $tag ) {
        $this->log[] = $tag;
    }
    public function boot() {
        self::on_loaded();
        static::after_boot();
        BaseLoader::explicit_step( 'base' );
        $fn = function() {
            self::explicit_step( 'closure' );
        };
        $fn();
    }
    public function on_loaded() {
        $this->record( 'self_ok' );
    }
    public function after_boot() {
        $this->record( 'base_after' );
    }
    public function explicit_step( $src ) {
        $this->record( 'explicit_' . $src );
    }
}
class ChildLoader extends BaseLoader {
    public function after_boot() {
        $this->record( 'child_after' );
    }
}
$c = new ChildLoader();
$c->boot();
$o1 = (object) array();
$o2 = (object) array( 'x', 'y' );
$o3 = (object) 42;
if ( ! ( $o1 instanceof \stdClass ) || ! ( $o2 instanceof \stdClass ) || $o3->scalar !== 42 ) {
    $c->record( 'cast_fail' );
}
echo json_encode( $c->log );
`
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	ctx := context.Background()
	parser := astbridge.NewNikicParser(repoRoot)
	astFile, err := parser.ParseSource(ctx, "self_nonstatic.php", phpSrc)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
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
	tsCode, _ := EmitFile(*astFile, "self_nonstatic.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "self_nonstatic.ts"), []byte(tsCode), 0o644)
	runner := `import { PhpContext } from "./php-rt/context.ts";
import { register } from "./self_nonstatic.ts";
const ctx = new PhpContext();
// Guard against SliceVM SES Lockdown violations: isInstanceOf/method_exists on JS intrinsics must not mutate Array/Date/Error.
const jsArr: any = [1, 2, 3];
if (ctx.isInstanceOf(jsArr, "stdClass")) throw new Error("unexpected instanceof");
if (ctx.callFn("method_exists", [jsArr, "nonexistent"])) throw new Error("unexpected method_exists");
if (ctx.isInstanceOf(new Date(), "DateTime")) throw new Error("unexpected Date instanceof");
if (!ctx.isInstanceOf({ a: 1 }, "stdClass")) throw new Error("plain object must be instanceof stdClass");
if (ctx.callFn("get_class", [{ a: 1 }]) !== "stdClass") throw new Error("get_class(plainObj) must be stdClass");
const decArr = ctx.callFn("json_decode", ["[]"]);
if (!ctx.callFn("is_array", [decArr])) throw new Error("json_decode('[]', false) must return PhpArray");
const decObj = ctx.callFn("json_decode", ['{"items":[1,2]}']);
if (!ctx.isInstanceOf(decObj, "stdClass") || !ctx.callFn("is_array", [decObj.items])) throw new Error("json_decode object must be stdClass with PhpArray children");
register(ctx);
ctx.requireFile("self_nonstatic.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "run.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, filepath.Join(repoRoot, "bin", "slice.exe"), "run", runnerPath)
	} else {
		cmd = exec.CommandContext(ctx, filepath.Join(repoRoot, "bin", "slice"), "run", runnerPath)
	}
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s", err, string(outBytes))
	}
	got := strings.TrimSpace(string(outBytes))
	want := `["self_ok","child_after","explicit_base","explicit_closure"]`
	if got != want {
		t.Fatalf("got %s, want %s\nGenerated TS:\n%s", got, want, tsCode)
	}
}

func TestConditionalGlobalParamRebind(t *testing.T) {
	ctx := context.Background()
	repoRoot, _ := filepath.Abs("../..")
	parser := astbridge.NewNikicParser(repoRoot)

	phpCode := `<?php
class ProductBox {
	public $name;
	public function __construct($n) { $this->name = $n; }
}
class StructuredHelper {
	public function describe($product = null) {
		if (!is_object($product)) {
			global $product;
		}
		if (!is_a($product, 'ProductBox')) {
			return 'none';
		}
		return $product->name;
	}
}
$GLOBALS['product'] = new ProductBox('GlobalKit');
$h = new StructuredHelper();
$local = new ProductBox('LocalKit');
echo json_encode([
	$h->describe(),
	$h->describe(null),
	$h->describe($local),
	$GLOBALS['product']->name,
]);
`
	astFile, err := parser.ParseSource(ctx, "global_param.php", phpCode)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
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
	tsCode, _ := EmitFile(*astFile, "global_param.php", "./php-rt/context.ts")
	_ = os.WriteFile(filepath.Join(tmpDir, "global_param.ts"), []byte(tsCode), 0o644)
	runner := `import { PhpContext } from "./php-rt/context.ts";
import { register } from "./global_param.ts";
const ctx = new PhpContext();
register(ctx);
ctx.requireFile("global_param.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "run.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)
	sliceBin := filepath.Join(repoRoot, "bin", "slice")
	if runtime.GOOS == "windows" {
		sliceBin += ".exe"
	}
	outBytes, err := exec.CommandContext(ctx, sliceBin, "run", runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\noutput:\n%s\nGenerated TS:\n%s", err, string(outBytes), tsCode)
	}
	got := strings.TrimSpace(string(outBytes))
	want := `["GlobalKit","GlobalKit","LocalKit","GlobalKit"]`
	if got != want {
		t.Fatalf("got %s, want %s\nGenerated TS:\n%s", got, want, tsCode)
	}
}
