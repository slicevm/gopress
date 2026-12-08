package phpser

import (
	"errors"
	"strings"
	"testing"
)

func TestUnserializeAndSerializeWordPressPayloads(t *testing.T) {
	activePlugins := `a:4:{i:0;s:19:"akismet/akismet.php";i:1;s:9:"hello.php";i:2;s:36:"contact-form-7/wp-contact-form-7.php";i:3;s:30:"advanced-custom-fields/acf.php";}`

	val, err := Unserialize(activePlugins)
	if err != nil {
		t.Fatalf("unserialize active_plugins failed: %v", err)
	}
	om, ok := val.(*OrderedMap)
	if !ok {
		t.Fatalf("expected *OrderedMap, got %T", val)
	}
	slice, isList := om.ToSlice()
	if !isList || len(slice) != 4 || slice[0] != "akismet/akismet.php" || slice[3] != "advanced-custom-fields/acf.php" {
		t.Fatalf("unexpected decoded list: %#v", slice)
	}
	reencoded, err := Serialize(om)
	if err != nil {
		t.Fatalf("re-serialize failed: %v", err)
	}
	if reencoded != activePlugins {
		t.Fatalf("round-trip mismatch:\nwant: %s\ngot:  %s", activePlugins, reencoded)
	}
}

func TestUTF8ByteLengthsAndObjects(t *testing.T) {
	// PHP counts UTF-8 bytes, not runes ("héllo" is 6 bytes)
	raw := `O:8:"stdClass":2:{s:5:"title";s:6:"héllo";s:5:"count";i:42;}`
	val, err := Unserialize(raw)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	obj, ok := val.(*PHPObject)
	if !ok {
		t.Fatalf("expected *PHPObject, got %T", val)
	}
	if obj.ClassName != "stdClass" {
		t.Fatalf("unexpected class %q", obj.ClassName)
	}
	title, _ := obj.Properties.Get("title")
	if title != "héllo" {
		t.Fatalf("expected héllo, got %v", title)
	}
	out, err := Serialize(obj)
	if err != nil || out != raw {
		t.Fatalf("round-trip failed: err=%v out=%s", err, out)
	}
}

func TestSecurityDoSGuards(t *testing.T) {
	// 1. Spoofed huge element count bomb
	if _, err := Unserialize(`a:999999999:{i:0;i:1;}`); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("expected ErrMaxElements, got %v", err)
	}

	// 2. Deeply nested array bomb
	deep := strings.Repeat("a:1:{i:0;", MaxDepth+5) + "N;" + strings.Repeat("}", MaxDepth+5)
	if _, err := Unserialize(deep); !errors.Is(err, ErrMaxDepth) {
		t.Fatalf("expected ErrMaxDepth, got %v", err)
	}
}

func TestMaybeUnserialize(t *testing.T) {
	if got := MaybeUnserialize("plain text"); got != "plain text" {
		t.Fatalf("expected plain text, got %#v", got)
	}
	if got := MaybeUnserialize(`a:1:{s:1:"a";b:1;}`); got == nil {
		t.Fatalf("expected decoded map")
	}
}

func TestSerializationSafeURLReplace(t *testing.T) {
	raw := `a:2:{s:4:"home";s:19:"https://oldsite.com";s:4:"logo";s:36:"https://oldsite.com/uploads/logo.png";}`
	got := ReplaceStrings(raw, "https://oldsite.com", "http://localhost:8080")
	// Verify the result is STILL valid PHP serialized data with updated byte lengths!
	val, err := Unserialize(got)
	if err != nil {
		t.Fatalf("corrupted serialized output %q: %v", got, err)
	}
	om := val.(*OrderedMap)
	home, _ := om.Get("home")
	logo, _ := om.Get("logo")
	if home != "http://localhost:8080" || logo != "http://localhost:8080/uploads/logo.png" {
		t.Fatalf("unexpected replaced values: home=%v logo=%v", home, logo)
	}
}

func TestOrderedMapMarshalJSON(t *testing.T) {
	m := NewOrderedMap()
	m.Set("database", "4.2")
	m.Set("og_tags", int64(1))
	raw, err := m.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	want := `{"database":"4.2","og_tags":1}`
	if string(raw) != want {
		t.Fatalf("OrderedMap MarshalJSON mismatch:\nwant: %s\ngot:  %s", want, string(raw))
	}

	list := NewOrderedMap()
	list.Set(int64(0), "a")
	list.Set(int64(1), "b")
	rawList, err := list.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON list: %v", err)
	}
	if string(rawList) != `["a","b"]` {
		t.Fatalf("expected JSON array, got %s", string(rawList))
	}
}
