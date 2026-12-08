package phpser

import "strings"

// ReplaceStrings performs PHP-serialization-aware string replacement (e.g. URL migration oldURL -> newURL).
// If input is a serialized PHP payload, it recursively replaces inside decoded string values and keys,
// then re-serializes with exact byte lengths (s:len:"...") so serialized options/postmeta never corrupt.
func ReplaceStrings(input, oldStr, newStr string) string {
	if oldStr == "" || oldStr == newStr || !strings.Contains(input, oldStr) {
		return input
	}
	if !IsSerialized(input) {
		return strings.ReplaceAll(input, oldStr, newStr)
	}
	decoded, err := Unserialize(input)
	if err != nil {
		return strings.ReplaceAll(input, oldStr, newStr)
	}
	replaced := replaceRecursive(decoded, oldStr, newStr)
	out, err := Serialize(replaced)
	if err != nil {
		return input
	}
	return out
}

func replaceRecursive(v any, oldStr, newStr string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, oldStr, newStr)
	case *OrderedMap:
		out := &OrderedMap{Entries: make([]Entry, len(x.Entries))}
		for i, e := range x.Entries {
			k := e.Key
			if ks, ok := k.(string); ok {
				k = strings.ReplaceAll(ks, oldStr, newStr)
			}
			out.Entries[i] = Entry{Key: k, Value: replaceRecursive(e.Value, oldStr, newStr)}
		}
		return out
	case *PHPObject:
		return &PHPObject{
			ClassName:  x.ClassName,
			Properties: replaceRecursive(x.Properties, oldStr, newStr).(*OrderedMap),
		}
	default:
		return v
	}
}
