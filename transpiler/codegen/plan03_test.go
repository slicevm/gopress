package codegen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPlan03_ThreeModePhpArrayHooksAndIntrinsicsInSliceVM(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}

	phpCode := `<?php
// 1. 3-mode PhpArray: _list -> unset -> push MUST preserve PHP nextInt (NOT reuse deleted index!)
$list = [10, 20, 30];
unset($list[2]);
$list[] = 40;
$listKeys = array_keys($list); // MUST be [0, 1, 3]

// 2. 3-mode PhpArray: nested CoW detach on _list and _obj
$inner = ['x' => 1, 'y' => 2];
$outerList = [$inner, ['z' => 3]];
$outerListCopy = $outerList;
$outerListCopy[0]['x'] = 99;

$outerObj = ['a' => $inner, 'b' => 'plain'];
$outerObjCopy = $outerObj;
$outerObjCopy['a']['y'] = 77;
$outerObjCopy['b'] = 'changed';

// 3. array_merge: numeric reindexing + string overwrite + packed list concat
$m1 = array_merge([1, 2], [3, 4]);
$m2 = array_merge([10 => 'a', 'k' => 'old'], [20 => 'b', 'k' => 'new']);

// 4. usort / uasort / array_reduce / array_map / array_filter with [obj, method] + closure
class Sorter {
    public function cmp($a, $b) { return $b - $a; }
    public function add($acc, $v) { return $acc + $v; }
    public function dbl($v) { return $v * 2; }
    public function isEven($v) { return ($v % 2) === 0; }
    public function CaseMethod() { return 'ok'; }
}
$s = new Sorter();
$nums = [3, 1, 4, 2];
usort($nums, [$s, 'cmp']);
$sum = array_reduce($nums, [$s, 'add'], 0);
$doubled = array_map([$s, 'dbl'], [1, 2, 3]);
$evens = array_values(array_filter([1, 2, 3, 4, 5], [$s, 'isEven']));
$assocFilt = array_filter(['a' => 1, 'b' => 2, 'c' => 3], fn($v, $k) => $k !== 'b', ARRAY_FILTER_USE_BOTH);

// 5. method_exists: exact, case-insensitive, missing, and class-name string
$meExact = method_exists($s, 'cmp');
$meCase = method_exists($s, 'casemethod');
$meMiss = method_exists($s, 'nonexistent');
$meStr = method_exists('Sorter', 'CaseMethod');

// 6. Crypto native SHA-NI & HMAC & base64 raw binary parity
$shaHex = hash('sha256', 'gopress');
$shaBinLen = strlen(hash('sha256', 'gopress', true));
$hmacHex = hash_hmac('sha256', 'payload', 'secret');
$b64 = base64_encode("hello\x00world");
$b64Dec = base64_decode($b64);

echo json_encode([
    'list_keys' => $listKeys,
    'list_val3' => $list[3],
    'cow_list_orig' => $outerList[0]['x'],
    'cow_list_copy' => $outerListCopy[0]['x'],
    'cow_obj_orig' => $outerObj['a']['y'],
    'cow_obj_copy' => $outerObjCopy['a']['y'],
    'cow_obj_b_orig' => $outerObj['b'],
    'm1' => $m1,
    'm2' => $m2,
    'm2_keys' => array_keys($m2),
    'usort' => $nums,
    'reduce' => $sum,
    'map' => $doubled,
    'evens' => $evens,
    'assoc_filt' => $assocFilt,
    'me' => [$meExact, $meCase, $meMiss, $meStr],
    'sha_ok' => ($shaHex === hash('sha256', 'gopress') && strlen($shaHex) === 64 && $shaBinLen === 32),
    'hmac_ok' => (strlen($hmacHex) === 64),
    'b64_ok' => ($b64Dec === "hello\x00world"),
    'is_list_true' => array_is_list([1, 2, 3]),
    'is_list_false' => array_is_list($list),
]);
`

	out, _ := runPHPInSliceVM(t, repoRoot, phpCode, true)
	for _, want := range []string{
		`"list_keys":[0,1,3]`,
		`"list_val3":40`,
		`"cow_list_orig":1`,
		`"cow_list_copy":99`,
		`"cow_obj_orig":2`,
		`"cow_obj_copy":77`,
		`"cow_obj_b_orig":"plain"`,
		`"m1":[1,2,3,4]`,
		`"m2":{"0":"a","1":"b","k":"new"}`,
		`"m2_keys":[0,"k",1]`,
		`"usort":[4,3,2,1]`,
		`"reduce":10`,
		`"map":[2,4,6]`,
		`"evens":[2,4]`,
		`"assoc_filt":{"a":1,"c":3}`,
		`"me":[true,true,false,true]`,
		`"sha_ok":true`,
		`"hmac_ok":true`,
		`"b64_ok":true`,
		`"is_list_true":true`,
		`"is_list_false":false`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Plan 03 SliceVM test missing %s in:\n%s", want, out)
		}
	}
}
