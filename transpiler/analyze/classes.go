package analyze

import (
	"strings"

	"github.com/gopress/gopress/transpiler/astbridge"
)

// PropInfo describes a declared PHP class or trait property.
type PropInfo struct {
	Name       string
	IsStatic   bool
	HasDefault bool
	TypeHint   TypeInfo
}

// MethodInfo describes a declared PHP class or trait method.
type MethodInfo struct {
	ExactName      string
	IsStatic       bool
	IsAbstract     bool
	IsByRef        bool
	ReturnType     TypeInfo
	CaseConsistent bool // true iff no class/subclass/ancestor in ModuleIndex declares same lowercase name with different casing
}

// ClassInfo stores whole-module static metadata for one PHP class or trait.
type ClassInfo struct {
	FullName       string
	LowerName      string
	ParentName     string
	ParentResolved bool // true iff ParentName == "" or ParentName exists in ModuleIndex
	IsFinal        bool
	IsAbstract     bool
	IsTrait        bool
	Traits         []string
	DeclaredProps  map[string]PropInfo   // property name -> PropInfo (own + resolved traits + resolved ancestors)
	Methods        map[string]MethodInfo // lowercase method name -> MethodInfo (own + resolved traits + resolved ancestors)
	HasMagicGet    bool                  // __get on class, trait, or ancestor
	HasMagicSet    bool                  // __set on class, trait, or ancestor
	HasMagicIsset  bool                  // __isset
	HasMagicCall   bool                  // __call
	HasMagicCallS  bool                  // __callStatic
	HasArrayAcc    bool                  // implements ArrayAccess
	HasSubclasses  bool                  // at least one class in ModuleIndex extends this class
	SubclassHasSet bool                  // at least one descendant in ModuleIndex defines __set
	UnsetProps     map[string]bool       // properties ever targeted by unset($this->prop) anywhere in hierarchy
	DynamicUnset   bool                  // true iff unset($this->$dyn) occurs anywhere in hierarchy
	CaseAliases    map[string]CaseAlias  // parentExactName -> ownExactName when child overrides parent with different casing
}

// CaseAlias records a case-inconsistent subclass method override so codegen can alias the parent JS method slot.
type CaseAlias struct {
	ParentExact string
	OwnExact    string
	IsStatic    bool
}

// ModuleIndex holds the resolved whole-module class/trait/method/property symbol table for a plugin or theme bundle.
type ModuleIndex struct {
	Classes  map[string]*ClassInfo // lowercase FullName -> ClassInfo
	ShortMap map[string]*ClassInfo // lowercase short name -> ClassInfo (nil if ambiguous)
	Children map[string][]string   // lowercase parent -> slice of lowercase child names
}

// BuildModuleIndex scans all parsed FileASTs in a plugin/theme module and builds a resolved ClassInfo graph.
func BuildModuleIndex(files []astbridge.FileAST) *ModuleIndex {
	idx := &ModuleIndex{
		Classes:  make(map[string]*ClassInfo, 64),
		ShortMap: make(map[string]*ClassInfo, 64),
		Children: make(map[string][]string, 32),
	}
	ambiguousShort := make(map[string]bool)

	registerClass := func(ci *ClassInfo) {
		if ci == nil || ci.FullName == "" {
			return
		}
		if existing, dup := idx.Classes[ci.LowerName]; dup {
			// Duplicate conditional class declaration (e.g. `if (!class_exists(...))`):
			// merge conservatively so we never make an unsound assumption.
			existing.HasMagicGet = existing.HasMagicGet || ci.HasMagicGet
			existing.HasMagicSet = existing.HasMagicSet || ci.HasMagicSet
			existing.HasMagicIsset = existing.HasMagicIsset || ci.HasMagicIsset
			existing.HasMagicCall = existing.HasMagicCall || ci.HasMagicCall
			existing.HasMagicCallS = existing.HasMagicCallS || ci.HasMagicCallS
			existing.DynamicUnset = existing.DynamicUnset || ci.DynamicUnset
			for k := range ci.UnsetProps {
				existing.UnsetProps[k] = true
			}
			// Keep only intersection of declared properties & methods across duplicate definitions
			for k := range existing.DeclaredProps {
				if _, ok := ci.DeclaredProps[k]; !ok {
					delete(existing.DeclaredProps, k)
				}
			}
			for k, m := range existing.Methods {
				other, ok := ci.Methods[k]
				if !ok {
					delete(existing.Methods, k)
				} else if other.ExactName != m.ExactName || other.IsStatic != m.IsStatic {
					m.CaseConsistent = false
					existing.Methods[k] = m
				} else {
					m.ReturnType = Join(m.ReturnType, other.ReturnType)
					m.IsByRef = m.IsByRef || other.IsByRef
					existing.Methods[k] = m
				}
			}
			return
		}
		idx.Classes[ci.LowerName] = ci
		short := ci.LowerName
		if pos := strings.LastIndexByte(short, '\\'); pos >= 0 {
			short = short[pos+1:]
		}
		if !ambiguousShort[short] {
			if _, exists := idx.ShortMap[short]; exists {
				delete(idx.ShortMap, short)
				ambiguousShort[short] = true
			} else {
				idx.ShortMap[short] = ci
			}
		}
	}

	var scanStmts func(stmts []astbridge.Node, ns string)
	scanStmts = func(stmts []astbridge.Node, ns string) {
		for _, st := range stmts {
			if st == nil {
				continue
			}
			switch st.Type() {
			case "Stmt_Namespace":
				subNS := strings.TrimLeft(ExtractName(st["name"]), `\`)
				scanStmts(AsNodeSlice(st["stmts"]), subNS)
			case "Stmt_Class":
				ci := extractClassInfo(st, ns, false)
				registerClass(ci)
			case "Stmt_Trait":
				ci := extractClassInfo(st, ns, true)
				registerClass(ci)
			case "Stmt_If":
				scanStmts(AsNodeSlice(st["stmts"]), ns)
				for _, ei := range AsNodeSlice(st["elseifs"]) {
					scanStmts(AsNodeSlice(ei["stmts"]), ns)
				}
				if el := AsNode(st["else"]); el != nil {
					scanStmts(AsNodeSlice(el["stmts"]), ns)
				}
			}
		}
	}

	for _, f := range files {
		if len(f.Errors) > 0 {
			continue
		}
		scanStmts(f.Stmts, "")
	}

	idx.resolve()
	return idx
}

func extractClassInfo(n astbridge.Node, ns string, isTrait bool) *ClassInfo {
	// Prefer nikic NameResolver's namespacedName if present, otherwise combine ns + name.
	fullName := strings.TrimLeft(ExtractName(n["namespacedName"]), `\`)
	if fullName == "" {
		rawName := ExtractName(n["name"])
		if rawName == "" {
			return nil // anonymous class
		}
		if ns != "" {
			fullName = ns + `\` + rawName
		} else {
			fullName = rawName
		}
	}
	flags := AsInt(n["flags"])
	ci := &ClassInfo{
		FullName:      fullName,
		LowerName:     strings.ToLower(fullName),
		ParentName:    strings.TrimLeft(ExtractName(n["extends"]), `\`),
		IsFinal:       (flags & 32) != 0, // nikic Modifiers::FINAL = 32
		IsAbstract:    (flags & 16) != 0, // nikic Modifiers::ABSTRACT = 16
		IsTrait:       isTrait,
		DeclaredProps: make(map[string]PropInfo),
		Methods:       make(map[string]MethodInfo),
		UnsetProps:    make(map[string]bool),
		CaseAliases:   make(map[string]CaseAlias),
	}

	for _, im := range AsNodeSlice(n["implements"]) {
		if strings.EqualFold(strings.TrimLeft(ExtractName(im), `\`), "ArrayAccess") {
			ci.HasArrayAcc = true
		}
	}

	for _, st := range AsNodeSlice(n["stmts"]) {
		if st == nil {
			continue
		}
		switch st.Type() {
		case "Stmt_Property":
			pFlags := AsInt(st["flags"])
			isStatic := (pFlags & 8) != 0
			pType := ParseTypeHint(AsNode(st["type"]), fullName)
			for _, p := range AsNodeSlice(st["props"]) {
				pname := ExtractName(p["name"])
				if pname == "" {
					continue
				}
				ci.DeclaredProps[pname] = PropInfo{
					Name:       pname,
					IsStatic:   isStatic,
					HasDefault: AsNode(p["default"]) != nil,
					TypeHint:   pType,
				}
			}
		case "Stmt_TraitUse":
			for _, tr := range AsNodeSlice(st["traits"]) {
				if tn := strings.TrimLeft(ExtractName(tr), `\`); tn != "" {
					ci.Traits = append(ci.Traits, tn)
				}
			}
		case "Stmt_ClassMethod":
			mName := ExtractName(st["name"])
			if mName == "" {
				continue
			}
			low := strings.ToLower(mName)
			mFlags := AsInt(st["flags"])
			isStatic := (mFlags & 8) != 0
			isAbstract := (mFlags&16) != 0 || st["stmts"] == nil
			isByRef := AsBool(st["byRef"])
			for _, p := range AsNodeSlice(st["params"]) {
				if AsBool(p["byRef"]) {
					isByRef = true
				}
			}
			switch low {
			case "__get":
				ci.HasMagicGet = true
			case "__set":
				ci.HasMagicSet = true
			case "__isset":
				ci.HasMagicIsset = true
			case "__call":
				ci.HasMagicCall = true
			case "__callstatic":
				ci.HasMagicCallS = true
			}
			ci.Methods[low] = MethodInfo{
				ExactName:      mName,
				IsStatic:       isStatic,
				IsAbstract:     isAbstract,
				IsByRef:        isByRef,
				ReturnType:     ParseTypeHint(AsNode(st["returnType"]), fullName),
				CaseConsistent: true,
			}
			// Scan method body for `unset($this->prop)` or `unset($this->$dyn)`
			scanUnsetThisProps(AsNodeSlice(st["stmts"]), ci)
		}
	}
	return ci
}

func scanUnsetThisProps(stmts []astbridge.Node, ci *ClassInfo) {
	for _, st := range stmts {
		WalkAST(st, true, func(n astbridge.Node) bool {
			if n.Type() == "Stmt_Unset" {
				for _, uv := range AsNodeSlice(n["vars"]) {
					if uv != nil && uv.Type() == "Expr_PropertyFetch" {
						recv := AsNode(uv["var"])
						if recv != nil && recv.Type() == "Expr_Variable" && AsString(recv["name"]) == "this" {
							if pName := StaticIdentifierName(uv["name"]); pName != "" {
								ci.UnsetProps[pName] = true
							} else {
								ci.DynamicUnset = true
							}
						}
					}
				}
			}
			return true
		})
	}
}

func (idx *ModuleIndex) lookupRaw(name string) *ClassInfo {
	if idx == nil || name == "" {
		return nil
	}
	low := strings.ToLower(strings.TrimLeft(name, `\`))
	if ci, ok := idx.Classes[low]; ok {
		return ci
	}
	return nil
}

func (idx *ModuleIndex) resolve() {
	// Step 1: Build parent -> children map and mark ParentResolved / HasSubclasses
	for _, ci := range idx.Classes {
		if ci.ParentName == "" {
			ci.ParentResolved = true
			continue
		}
		if parent := idx.lookupRaw(ci.ParentName); parent != nil {
			ci.ParentResolved = true
			parent.HasSubclasses = true
			idx.Children[parent.LowerName] = append(idx.Children[parent.LowerName], ci.LowerName)
		}
	}

	// Step 2: Merge traits into classes (recursive trait-uses-trait handled via visited set)
	traitResolved := make(map[string]bool, len(idx.Classes))
	var applyTraits func(ci *ClassInfo, stack map[string]bool)
	applyTraits = func(ci *ClassInfo, stack map[string]bool) {
		if ci == nil || traitResolved[ci.LowerName] || stack[ci.LowerName] {
			return
		}
		stack[ci.LowerName] = true
		for _, trName := range ci.Traits {
			tr := idx.lookupRaw(trName)
			if tr == nil {
				// Unresolved external trait: conservatively assume it could define magic methods or unset props
				ci.HasMagicGet = true
				ci.HasMagicSet = true
				ci.HasMagicIsset = true
				ci.HasMagicCall = true
				ci.HasMagicCallS = true
				ci.DynamicUnset = true
				continue
			}
			applyTraits(tr, stack)
			ci.HasMagicGet = ci.HasMagicGet || tr.HasMagicGet
			ci.HasMagicSet = ci.HasMagicSet || tr.HasMagicSet
			ci.HasMagicIsset = ci.HasMagicIsset || tr.HasMagicIsset
			ci.HasMagicCall = ci.HasMagicCall || tr.HasMagicCall
			ci.HasMagicCallS = ci.HasMagicCallS || tr.HasMagicCallS
			ci.DynamicUnset = ci.DynamicUnset || tr.DynamicUnset
			for p := range tr.UnsetProps {
				ci.UnsetProps[p] = true
			}
			for pk, pv := range tr.DeclaredProps {
				if _, exists := ci.DeclaredProps[pk]; !exists {
					ci.DeclaredProps[pk] = pv
				}
			}
			for mk, mv := range tr.Methods {
				if existing, exists := ci.Methods[mk]; !exists {
					ci.Methods[mk] = mv
				} else if existing.ExactName != mv.ExactName {
					existing.CaseConsistent = false
					ci.Methods[mk] = existing
				}
			}
		}
		delete(stack, ci.LowerName)
		traitResolved[ci.LowerName] = true
	}
	for _, ci := range idx.Classes {
		applyTraits(ci, make(map[string]bool))
	}

	// Step 3: Propagate parent -> child (top-down with cycle protection)
	inherited := make(map[string]bool, len(idx.Classes))
	var inheritFromParent func(ci *ClassInfo, stack map[string]bool)
	inheritFromParent = func(ci *ClassInfo, stack map[string]bool) {
		if ci == nil || inherited[ci.LowerName] || stack[ci.LowerName] {
			return
		}
		stack[ci.LowerName] = true
		if ci.ParentName != "" {
			if parent := idx.lookupRaw(ci.ParentName); parent != nil {
				inheritFromParent(parent, stack)
				ci.ParentResolved = parent.ParentResolved
				ci.HasMagicGet = ci.HasMagicGet || parent.HasMagicGet
				ci.HasMagicSet = ci.HasMagicSet || parent.HasMagicSet
				ci.HasMagicIsset = ci.HasMagicIsset || parent.HasMagicIsset
				ci.HasMagicCall = ci.HasMagicCall || parent.HasMagicCall
				ci.HasMagicCallS = ci.HasMagicCallS || parent.HasMagicCallS
				ci.HasArrayAcc = ci.HasArrayAcc || parent.HasArrayAcc
				ci.DynamicUnset = ci.DynamicUnset || parent.DynamicUnset
				for p := range parent.UnsetProps {
					ci.UnsetProps[p] = true
				}
				for pk, pv := range parent.DeclaredProps {
					if _, exists := ci.DeclaredProps[pk]; !exists {
						ci.DeclaredProps[pk] = pv
					}
				}
				for mk, pm := range parent.Methods {
					if own, exists := ci.Methods[mk]; !exists {
						ci.Methods[mk] = pm
					} else {
						if own.ExactName != pm.ExactName || !pm.CaseConsistent {
							own.CaseConsistent = false
							if own.ExactName != pm.ExactName {
								ci.CaseAliases[pm.ExactName] = CaseAlias{
									ParentExact: pm.ExactName,
									OwnExact:    own.ExactName,
									IsStatic:    own.IsStatic,
								}
							}
						}
						own.IsByRef = own.IsByRef || pm.IsByRef
						ci.Methods[mk] = own
					}
				}
			}
		}
		delete(stack, ci.LowerName)
		inherited[ci.LowerName] = true
	}
	for _, ci := range idx.Classes {
		inheritFromParent(ci, make(map[string]bool))
	}

	// Step 4: Propagate child -> ancestors (bottom-up hazards: case-inconsistent overrides, subclass __set, subclass unset($this->prop))
	for _, ci := range idx.Classes {
		if ci.ParentName == "" {
			continue
		}
		seen := map[string]bool{ci.LowerName: true}
		for cur := idx.lookupRaw(ci.ParentName); cur != nil && !seen[cur.LowerName]; cur = idx.lookupRaw(cur.ParentName) {
			seen[cur.LowerName] = true
			if ci.HasMagicSet {
				cur.SubclassHasSet = true
			}
			if ci.DynamicUnset {
				cur.DynamicUnset = true
			}
			for p := range ci.UnsetProps {
				cur.UnsetProps[p] = true
			}
			for mk, cm := range ci.Methods {
				if am, exists := cur.Methods[mk]; exists {
					changed := false
					if am.ExactName != cm.ExactName || !cm.CaseConsistent {
						am.CaseConsistent = false
						changed = true
					}
					if cm.IsByRef && !am.IsByRef {
						am.IsByRef = true
						changed = true
					}
					// Widen ancestor return type if a subclass override has a weaker/different return type
					joined := Join(am.ReturnType, cm.ReturnType)
					if joined != am.ReturnType {
						am.ReturnType = joined
						changed = true
					}
					if changed {
						cur.Methods[mk] = am
					}
				}
			}
		}
	}
}

// LookupClass returns the ClassInfo for a canonical PHP class name, or nil if unknown.
func (idx *ModuleIndex) LookupClass(className string) *ClassInfo {
	return idx.lookupRaw(className)
}

// ResolveInstanceMethod checks if className statically declares (or inherits) an instance method
// with consistent casing across its entire subclass tree, returning its exact JS name and return type.
func (idx *ModuleIndex) ResolveInstanceMethod(className, methodName string) (MethodInfo, bool) {
	ci := idx.lookupRaw(className)
	if ci == nil || ci.IsTrait {
		return MethodInfo{}, false
	}
	m, ok := ci.Methods[strings.ToLower(methodName)]
	if !ok || m.IsStatic || m.IsAbstract || !m.CaseConsistent || m.IsByRef {
		return MethodInfo{}, false
	}
	return m, true
}

// ResolveStaticMethod checks if className statically declares (or inherits) a static method
// with consistent casing across its subclass tree.
func (idx *ModuleIndex) ResolveStaticMethod(className, methodName string) (MethodInfo, bool) {
	ci := idx.lookupRaw(className)
	if ci == nil || ci.IsTrait {
		return MethodInfo{}, false
	}
	m, ok := ci.Methods[strings.ToLower(methodName)]
	if !ok || !m.IsStatic || m.IsAbstract || !m.CaseConsistent || m.IsByRef {
		return MethodInfo{}, false
	}
	return m, true
}

// CanDirectReadProp reports whether reading `$this->propName` inside `className` can safely emit
// direct `__this.<propName>` (guaranteed initialized by `__php_init_props()` and never `unset()`).
func (idx *ModuleIndex) CanDirectReadProp(className, propName string) (PropInfo, bool) {
	ci := idx.lookupRaw(className)
	if ci == nil || ci.IsTrait || ci.DynamicUnset || ci.UnsetProps[propName] {
		return PropInfo{}, false
	}
	p, ok := ci.DeclaredProps[propName]
	if !ok || p.IsStatic {
		return PropInfo{}, false
	}
	return p, true
}

// CanDirectWriteProp reports whether writing `$this->propName = $val` inside `className` can bypass
// `__set` magic guards and `hasOwnProperty` new-prop tracking (still preserving `__gp_tracked`!).
func (idx *ModuleIndex) CanDirectWriteProp(className, propName string) (PropInfo, bool) {
	ci := idx.lookupRaw(className)
	if ci == nil || ci.IsTrait || !ci.ParentResolved || ci.HasMagicSet || ci.SubclassHasSet {
		return PropInfo{}, false
	}
	return idx.CanDirectReadProp(className, propName)
}
