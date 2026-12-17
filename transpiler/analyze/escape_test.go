package analyze

import "testing"

func TestFindNonEscapingMaps_PositiveAndNegative(t *testing.T) {
	p1, s1 := extractFnNodes(t, `<?php
function lookupMap(string $k) {
    $seen = [];
    $seen['alpha'] = true;
    $seen['__proto__'] = 1;
    $seen['k_' . $k] = 2;
    if (isset($seen['alpha']) && array_key_exists('__proto__', $seen)) {
        unset($seen['alpha']);
    }
    return count($seen) + (empty($seen) ? 0 : $seen['__proto__']);
}
`)
	m1 := PreScanFunc(p1, s1, nil, "", map[string]bool{}, map[string]bool{}, true)
	if !m1.NonEscapingMaps["seen"] {
		t.Fatalf("expected $seen to qualify as a non-escaping local map, got %+v", m1.NonEscapingMaps)
	}

	// Negative case 1: returned array escapes
	p2, s2 := extractFnNodes(t, `<?php
function escapesReturn() {
    $a = [];
    $a['k'] = 1;
    return $a;
}
`)
	m2 := PreScanFunc(p2, s2, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m2.NonEscapingMaps["a"] {
		t.Fatalf("expected returned $a to be disqualified")
	}

	// Negative case 2: dynamic/untyped key ($a[$unknown]) disqualified (could be null/int)
	p3, s3 := extractFnNodes(t, `<?php
function dynKey($k) {
    $a = [];
    $a[$k] = 1;
    return isset($a[$k]);
}
`)
	m3 := PreScanFunc(p3, s3, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m3.NonEscapingMaps["a"] {
		t.Fatalf("expected dynamic untyped key $a[$k] to be disqualified")
	}

	// Negative case 3: push `$a[] = 1` disqualified
	p4, s4 := extractFnNodes(t, `<?php
function pushDisqualified() {
    $a = [];
    $a[] = 1;
    return count($a);
}
`)
	m4 := PreScanFunc(p4, s4, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m4.NonEscapingMaps["a"] {
		t.Fatalf("expected auto-increment push $a[] to be disqualified")
	}

	// Negative case 4: foreach iteration disqualified
	p5, s5 := extractFnNodes(t, `<?php
function foreachDisqualified() {
    $a = ['x' => 1];
    $sum = 0;
    foreach ($a as $v) { $sum += $v; }
    return $sum;
}
`)
	m5 := PreScanFunc(p5, s5, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m5.NonEscapingMaps["a"] {
		t.Fatalf("expected foreach-iterated $a to be disqualified")
	}

	// Negative case 5: arrow function capture disqualified
	p6, s6 := extractFnNodes(t, `<?php
function arrowCapture() {
    $a = ['x' => 1];
    $fn = fn() => $a['x'];
    return $fn();
}
`)
	m6 := PreScanFunc(p6, s6, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m6.NonEscapingMaps["a"] {
		t.Fatalf("expected arrow-captured $a to be disqualified")
	}

	// Negative case 6: closure `use ($a)` capture, conditional-only init, and dynamic unset disqualified
	p7, s7 := extractFnNodes(t, `<?php
function moreNeg($k, $cond) {
    $a = ['x' => 1];
    $cl = function () use ($a) { return $a['x']; };
    if ($cond) { $b = []; }
    $b['k'] = 1;
    $c = [];
    unset($c[$k]);
    $d = [];
    if (!empty($d['x'])) { return 1; }
    $e = [];
    $e['x'] = 1;
    if (empty($e[$k])) { return 2; }
    return $cl();
}
`)
	m7 := PreScanFunc(p7, s7, nil, "", map[string]bool{}, map[string]bool{}, true)
	if m7.NonEscapingMaps["a"] || m7.NonEscapingMaps["b"] || m7.NonEscapingMaps["c"] || m7.NonEscapingMaps["e"] {
		t.Fatalf("expected closure/conditional/dynamic-key maps disqualified, got %+v", m7.NonEscapingMaps)
	}
	if !m7.NonEscapingMaps["d"] {
		t.Fatalf("expected $d with empty($d['x']) to qualify, got %+v", m7.NonEscapingMaps)
	}
}
