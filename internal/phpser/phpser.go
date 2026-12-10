package phpser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	// MaxDepth prevents stack-overflow DoS from maliciously nested serialized payloads.
	MaxDepth = 128
	// MaxElements prevents memory-exhaustion DoS from spoofed array lengths (e.g. a:999999999:{...}).
	MaxElements = 100_000
)

var (
	ErrSyntax      = errors.New("phpser: invalid serialized PHP syntax")
	ErrMaxDepth    = errors.New("phpser: maximum nesting depth exceeded")
	ErrMaxElements = errors.New("phpser: maximum element count exceeded")
	ErrUnsupported = errors.New("phpser: unsupported value type for serialization")
)

// OrderedMap represents a PHP associative/indexed array preserving exact insertion order.
type OrderedMap struct {
	Entries []Entry
}

// Entry is a key-value pair inside a PHP array (keys are int64 or string).
type Entry struct {
	Key   any
	Value any
}

// NewOrderedMap creates an empty OrderedMap.
func NewOrderedMap() *OrderedMap {
	return &OrderedMap{}
}

// Set sets or updates a key in the OrderedMap while preserving insertion order.
func (m *OrderedMap) Set(key, val any) {
	for i := range m.Entries {
		if m.Entries[i].Key == key {
			m.Entries[i].Value = val
			return
		}
	}
	m.Entries = append(m.Entries, Entry{Key: key, Value: val})
}

// Get retrieves a key from the OrderedMap.
func (m *OrderedMap) Get(key any) (any, bool) {
	for _, e := range m.Entries {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// ToStringMap converts keys to strings into a standard Go map for convenient lookups.
func (m *OrderedMap) ToStringMap() map[string]any {
	out := make(map[string]any, len(m.Entries))
	for _, e := range m.Entries {
		out[fmt.Sprint(e.Key)] = e.Value
	}
	return out
}

// ToSlice returns values as a slice if the array is 0..N-1 sequentially indexed.
func (m *OrderedMap) ToSlice() ([]any, bool) {
	out := make([]any, len(m.Entries))
	for i, e := range m.Entries {
		idx, ok := e.Key.(int64)
		if !ok || idx != int64(i) {
			return nil, false
		}
		out[i] = e.Value
	}
	return out, true
}

// MarshalJSON encodes a PHP OrderedMap as a proper JSON array (for 0..N-1 lists) or
// key-ordered JSON object (for associative arrays), never leaking internal Entries structs.
func (m *OrderedMap) MarshalJSON() ([]byte, error) {
	if m == nil || len(m.Entries) == 0 {
		return []byte("[]"), nil
	}
	if slice, ok := m.ToSlice(); ok {
		return json.Marshal(slice)
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, e := range m.Entries {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(fmt.Sprint(e.Key))
		if err != nil {
			return nil, err
		}
		vb, err := json.Marshal(e.Value)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// PHPObject is a safe, passive representation of a serialized PHP object (O:len:"Class":count:{...}).
// Security: GoPress NEVER dynamically instantiates executable classes from untrusted serialized data,
// completely eliminating PHP object-injection / POP gadget-chain vulnerabilities.
type PHPObject struct {
	ClassName  string
	Properties *OrderedMap
}

// IsSerialized mimics WordPress's is_serialized() check.
func IsSerialized(data string) bool {
	data = strings.TrimSpace(data)
	if data == "N;" {
		return true
	}
	if len(data) < 4 || data[1] != ':' {
		return false
	}
	last := data[len(data)-1]
	if last != ';' && last != '}' {
		return false
	}
	switch data[0] {
	case 's':
		if len(data) < 6 || data[len(data)-2] != '"' {
			return false
		}
		return true
	case 'a', 'O', 'E':
		return last == '}'
	case 'b', 'i', 'd':
		return last == ';'
	}
	return false
}

// MaybeUnserialize mimics WordPress's maybe_unserialize(): returns decoded value if serialized,
// otherwise returns the original string untouched.
func MaybeUnserialize(data string) any {
	if !IsSerialized(data) {
		return data
	}
	val, err := Unserialize(data)
	if err != nil {
		return data
	}
	return val
}

// MaybeSerialize mimics WordPress's maybe_serialize().
func MaybeSerialize(v any) (string, error) {
	switch val := v.(type) {
	case string:
		if IsSerialized(val) {
			return Serialize(val)
		}
		return val, nil
	case int, int64, float64, bool:
		return fmt.Sprint(val), nil
	default:
		return Serialize(v)
	}
}

// Unserialize parses a PHP serialized byte string into Go types:
// nil, bool, int64, float64, string, *OrderedMap, or *PHPObject.
func Unserialize(input string) (any, error) {
	p := &parser{data: input}
	val, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	return val, nil
}

type parser struct {
	data  string
	pos   int
	refs  []any
	elems int
}

func (p *parser) parseValue(depth int) (any, error) {
	if depth > MaxDepth {
		return nil, ErrMaxDepth
	}
	if p.pos >= len(p.data) {
		return nil, fmt.Errorf("%w: unexpected EOF at %d", ErrSyntax, p.pos)
	}

	typ := p.data[p.pos]
	p.pos++

	// Record slot for PHP 1-based reference table (r:/R:).
	refIdx := len(p.refs)
	p.refs = append(p.refs, nil)

	switch typ {
	case 'N':
		if err := p.expect(';'); err != nil {
			return nil, err
		}
		return nil, nil

	case 'b':
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		tok, err := p.readUntil(';')
		if err != nil {
			return nil, err
		}
		var b bool
		if tok == "1" {
			b = true
		} else if tok != "0" {
			return nil, fmt.Errorf("%w: invalid bool %q", ErrSyntax, tok)
		}
		p.refs[refIdx] = b
		return b, nil

	case 'i':
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		tok, err := p.readUntil(';')
		if err != nil {
			return nil, err
		}
		n, err := strconv.ParseInt(tok, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid int %q", ErrSyntax, tok)
		}
		p.refs[refIdx] = n
		return n, nil

	case 'd':
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		tok, err := p.readUntil(';')
		if err != nil {
			return nil, err
		}
		var f float64
		switch tok {
		case "INF":
			f = math.Inf(1)
		case "-INF":
			f = math.Inf(-1)
		case "NAN":
			f = math.NaN()
		default:
			var err error
			f, err = strconv.ParseFloat(tok, 64)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid float %q", ErrSyntax, tok)
			}
		}
		p.refs[refIdx] = f
		return f, nil

	case 's':
		s, err := p.parseStringBody()
		if err != nil {
			return nil, err
		}
		if err := p.expect(';'); err != nil {
			return nil, err
		}
		p.refs[refIdx] = s
		return s, nil

	case 'a':
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		countStr, err := p.readUntil(':')
		if err != nil {
			return nil, err
		}
		count, err := strconv.Atoi(countStr)
		if err != nil || count < 0 {
			return nil, fmt.Errorf("%w: invalid array length %q", ErrSyntax, countStr)
		}
		if p.elems+count > MaxElements {
			return nil, ErrMaxElements
		}
		if err := p.expect('{'); err != nil {
			return nil, err
		}
		m := &OrderedMap{Entries: make([]Entry, 0, min(count, 1024))}
		p.refs[refIdx] = m
		for i := 0; i < count; i++ {
			p.elems++
			if p.elems > MaxElements {
				return nil, ErrMaxElements
			}
			k, err := p.parseKey()
			if err != nil {
				return nil, err
			}
			v, err := p.parseValue(depth + 1)
			if err != nil {
				return nil, err
			}
			m.Entries = append(m.Entries, Entry{Key: k, Value: v})
		}
		if err := p.expect('}'); err != nil {
			return nil, err
		}
		return m, nil

	case 'O':
		className, err := p.parseStringBody()
		if err != nil {
			return nil, err
		}
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		countStr, err := p.readUntil(':')
		if err != nil {
			return nil, err
		}
		count, err := strconv.Atoi(countStr)
		if err != nil || count < 0 {
			return nil, fmt.Errorf("%w: invalid object prop count %q", ErrSyntax, countStr)
		}
		if p.elems+count > MaxElements {
			return nil, ErrMaxElements
		}
		if err := p.expect('{'); err != nil {
			return nil, err
		}
		props := &OrderedMap{Entries: make([]Entry, 0, min(count, 256))}
		obj := &PHPObject{ClassName: className, Properties: props}
		p.refs[refIdx] = obj
		for i := 0; i < count; i++ {
			p.elems++
			if p.elems > MaxElements {
				return nil, ErrMaxElements
			}
			k, err := p.parseKey()
			if err != nil {
				return nil, err
			}
			v, err := p.parseValue(depth + 1)
			if err != nil {
				return nil, err
			}
			props.Entries = append(props.Entries, Entry{Key: k, Value: v})
		}
		if err := p.expect('}'); err != nil {
			return nil, err
		}
		return obj, nil

	case 'r', 'R':
		// Remove self slot for reference node
		p.refs = p.refs[:refIdx]
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		tok, err := p.readUntil(';')
		if err != nil {
			return nil, err
		}
		idx, err := strconv.Atoi(tok)
		if err != nil || idx < 1 || idx > len(p.refs) {
			return nil, fmt.Errorf("%w: invalid ref index %q", ErrSyntax, tok)
		}
		return p.refs[idx-1], nil

	default:
		return nil, fmt.Errorf("%w: unknown type tag %q at %d", ErrSyntax, typ, p.pos-1)
	}
}

func (p *parser) parseKey() (any, error) {
	if p.pos >= len(p.data) {
		return nil, fmt.Errorf("%w: unexpected EOF reading key", ErrSyntax)
	}
	typ := p.data[p.pos]
	p.pos++
	switch typ {
	case 'i':
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		tok, err := p.readUntil(';')
		if err != nil {
			return nil, err
		}
		return strconv.ParseInt(tok, 10, 64)
	case 's':
		s, err := p.parseStringBody()
		if err != nil {
			return nil, err
		}
		if err := p.expect(';'); err != nil {
			return nil, err
		}
		return s, nil
	default:
		return nil, fmt.Errorf("%w: invalid array key type %q", ErrSyntax, typ)
	}
}

func (p *parser) parseStringBody() (string, error) {
	if err := p.expect(':'); err != nil {
		return "", err
	}
	lenStr, err := p.readUntil(':')
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(lenStr)
	if err != nil || n < 0 {
		return "", fmt.Errorf("%w: invalid string length %q", ErrSyntax, lenStr)
	}
	if err := p.expect('"'); err != nil {
		return "", err
	}
	if p.pos+n > len(p.data) {
		return "", fmt.Errorf("%w: string exceeds input length", ErrSyntax)
	}
	s := p.data[p.pos : p.pos+n]
	p.pos += n
	if err := p.expect('"'); err != nil {
		return "", err
	}
	return s, nil
}

func (p *parser) expect(ch byte) error {
	if p.pos >= len(p.data) || p.data[p.pos] != ch {
		return fmt.Errorf("%w: expected %q at %d", ErrSyntax, ch, p.pos)
	}
	p.pos++
	return nil
}

func (p *parser) readUntil(delim byte) (string, error) {
	idx := strings.IndexByte(p.data[p.pos:], delim)
	if idx < 0 {
		return "", fmt.Errorf("%w: missing delimiter %q", ErrSyntax, delim)
	}
	out := p.data[p.pos : p.pos+idx]
	p.pos += idx + 1
	return out, nil
}

// Serialize encodes Go values into PHP serialize() format.
func Serialize(v any) (string, error) {
	var buf bytes.Buffer
	if err := serializeValue(&buf, v, 0); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func serializeValue(buf *bytes.Buffer, v any, depth int) error {
	if depth > MaxDepth {
		return ErrMaxDepth
	}
	switch val := v.(type) {
	case nil:
		buf.WriteString("N;")
	case bool:
		if val {
			buf.WriteString("b:1;")
		} else {
			buf.WriteString("b:0;")
		}
	case int:
		fmt.Fprintf(buf, "i:%d;", val)
	case int32:
		fmt.Fprintf(buf, "i:%d;", val)
	case int64:
		fmt.Fprintf(buf, "i:%d;", val)
	case uint64:
		fmt.Fprintf(buf, "i:%d;", val)
	case float64:
		if math.IsInf(val, 1) {
			buf.WriteString("d:INF;")
		} else if math.IsInf(val, -1) {
			buf.WriteString("d:-INF;")
		} else if math.IsNaN(val) {
			buf.WriteString("d:NAN;")
		} else {
			fmt.Fprintf(buf, "d:%s;", strconv.FormatFloat(val, 'g', -1, 64))
		}
	case string:
		fmt.Fprintf(buf, `s:%d:"%s";`, len(val), val)
	case []string:
		fmt.Fprintf(buf, "a:%d:{", len(val))
		for i, item := range val {
			fmt.Fprintf(buf, `i:%d;s:%d:"%s";`, i, len(item), item)
		}
		buf.WriteByte('}')
	case []any:
		fmt.Fprintf(buf, "a:%d:{", len(val))
		for i, item := range val {
			fmt.Fprintf(buf, "i:%d;", i)
			if err := serializeValue(buf, item, depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case map[string]string:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(buf, "a:%d:{", len(keys))
		for _, k := range keys {
			v := val[k]
			fmt.Fprintf(buf, `s:%d:"%s";s:%d:"%s";`, len(k), k, len(v), v)
		}
		buf.WriteByte('}')
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(buf, "a:%d:{", len(keys))
		for _, k := range keys {
			fmt.Fprintf(buf, `s:%d:"%s";`, len(k), k)
			if err := serializeValue(buf, val[k], depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case *OrderedMap:
		fmt.Fprintf(buf, "a:%d:{", len(val.Entries))
		for _, e := range val.Entries {
			switch k := e.Key.(type) {
			case int:
				fmt.Fprintf(buf, "i:%d;", k)
			case int64:
				fmt.Fprintf(buf, "i:%d;", k)
			case string:
				fmt.Fprintf(buf, `s:%d:"%s";`, len(k), k)
			default:
				ks := fmt.Sprint(k)
				fmt.Fprintf(buf, `s:%d:"%s";`, len(ks), ks)
			}
			if err := serializeValue(buf, e.Value, depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case *PHPObject:
		fmt.Fprintf(buf, `O:%d:"%s":%d:{`, len(val.ClassName), val.ClassName, len(val.Properties.Entries))
		for _, e := range val.Properties.Entries {
			ks := fmt.Sprint(e.Key)
			fmt.Fprintf(buf, `s:%d:"%s";`, len(ks), ks)
			if err := serializeValue(buf, e.Value, depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("%w: %T", ErrUnsupported, v)
	}
	return nil
}
