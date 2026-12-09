package epl

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"e2txt-go/pkg/gbk"
)

// 本文件把结构化模型还原为易语言文本代码。

// NameMap 负责把 ID 映射到可读名称（对应 IdToNameMap 的简化版）。
type NameMap struct {
	methods   map[int32]string
	vars      map[int32]string
	consts    map[int32]string
	classes   map[int32]string
	libs      []*LibraryRef
	structs   map[int32]string
	structDup map[string]bool // 同名数据类型（名称有歧义，渲染成 数据类型_XXXXXXXX）
	dlls      map[int32]string // DLL命令 ID -> 名称
	memberDup   map[string]bool  // 成员名重复（需显式写法）
	memberKnown map[int32]bool   // 真正属于数据类型/程序集的成员 ID
	constDup    map[string]bool  // 常量名重复（需显式写法）
	dllDup      map[string]bool  // DLL 命令名重复（需显式写法）
	methodDup   map[string]bool  // 子程序名重复（需显式写法）
	ambig       map[string]bool  // 跨类别同名（子程序/常量/DLL/数据类型/类）
	memberName  map[[2]int32]string // (结构ID, 成员ID) → 成员名
	varDup      map[string]bool  // 变量名在同一作用域内重复
	varNames    map[string]bool  // 任意变量/控件用过的名字
	varAmbiguous map[int32]bool  // 名字有歧义的变量 ID（须写成 __变量(id)）
	bareCmd      map[string][2]int32 // 全库唯一的命令名 → (库序号, 命令号)
	bareDup      map[string]bool     // 命令名重名或与用户标识符冲突，必须带库前缀
	file        *EFile
}

func NewNameMap(f *EFile) *NameMap {
	nm := &NameMap{
		methods: map[int32]string{}, vars: map[int32]string{},
		consts: map[int32]string{}, classes: map[int32]string{}, structs: map[int32]string{},
		dlls: map[int32]string{}, structDup: map[string]bool{}, memberDup: map[string]bool{}, memberKnown: map[int32]bool{}, constDup: map[string]bool{}, dllDup: map[string]bool{}, methodDup: map[string]bool{}, memberName: map[[2]int32]string{}, varDup: map[string]bool{}, varNames: map[string]bool{}, varAmbiguous: map[int32]bool{},
	}
	if f.Code == nil { return nm }
	nm.file = f
	nm.libs = f.Code.Libraries
	dseen := map[string]bool{}
	for _, d := range f.Code.DllDeclares {
		if dseen[d.Name] { nm.dllDup[d.Name] = true }
		dseen[d.Name] = true
	}
	for _, d := range f.Code.DllDeclares { nm.dlls[d.ID] = d.Name }
	mseen := map[string]bool{}
	for _, m := range f.Code.Methods {
		if mseen[m.Name] {
			nm.methodDup[m.Name] = true
		}
		mseen[m.Name] = true
		nm.methods[m.ID] = m.Name
	}
	for _, c := range f.Code.Classes { nm.classes[c.ID] = c.Name }
	for _, s := range f.Code.Structs { nm.structs[s.ID] = s.Name }
	{
		seen := map[string]bool{}
		for _, s := range f.Code.Structs {
			if s.Name == "" {
				continue
			}
			if seen[s.Name] {
				nm.structDup[s.Name] = true
			}
			seen[s.Name] = true
		}
	}
	addVars := func(vs []*VariableInfo) {
		for _, v := range vs {
			nm.vars[v.ID] = v.Name
			nm.varNames[v.Name] = true
		}
	}
	addVars(f.Code.GlobalVars)
	for _, m := range f.Code.Methods { addVars(m.Variables); addVars(m.Parameters) }
	for _, c := range f.Code.Classes { addVars(c.Variables) }
	for _, d := range f.Code.DllDeclares { addVars(d.Parameters) }
	for _, s := range f.Code.Structs { addVars(s.Members) }
	// 成员名去重统计（自定义数据类型成员 + 程序集成员变量）
	seen := map[string]bool{}
	note := func(name string) {
		if name == "" { return }
		if seen[name] { nm.memberDup[name] = true }
		seen[name] = true
	}
	for _, s := range f.Code.Structs {
		for _, m := range s.Members {
			note(m.Name)
			nm.memberKnown[m.ID] = true
			nm.memberName[[2]int32{s.ID, m.ID}] = m.Name
		}
	}
	for _, c := range f.Code.Classes {
		for _, v := range c.Variables {
			note(v.Name)
			nm.memberKnown[v.ID] = true
			nm.memberName[[2]int32{c.ID, v.ID}] = v.Name
		}
	}
	if f.Resources != nil {
		cseen := map[string]bool{}
		for _, c := range f.Resources.Constants {
			if cseen[c.Name] { nm.constDup[c.Name] = true }
			cseen[c.Name] = true
		}
		for _, c := range f.Resources.Constants { nm.consts[c.ID] = c.Name }
		// 窗口与控件 ID 纳入名称映射，提升字节码还原可读性。
		for _, w := range f.Resources.Forms {
			nm.methods[w.ID] = w.Name
			for _, e := range w.Elements {
				if e.Name != "" {
					nm.vars[e.ID] = e.Name
					nm.varNames[e.Name] = true
				}
			}
		}
	}
	nm.initBareCmds()
	nm.computeAmbiguity()
	nm.computeVarAmbiguity()
	return nm
}

// initBareCmds 统计「不带库前缀也能唯一定位」的命令名。
// 重名（不同库/不同命令号）或与子程序、DLL、常量、数据类型、变量撞名的，一律保留库前缀。
func (nm *NameMap) initBareCmds() {
	nm.bareCmd = map[string][2]int32{}
	nm.bareDup = map[string]bool{}
	for i, lib := range nm.libs {
		for mid, name := range libCommandTable(lib) {
			if name == "" {
				continue
			}
			pair := [2]int32{int32(i), mid}
			if prev, ok := nm.bareCmd[name]; ok && prev != pair {
				nm.bareDup[name] = true
				continue
			}
			nm.bareCmd[name] = pair
		}
	}
	taken := map[string]bool{}
	for _, n := range nm.methods { taken[n] = true }
	for _, n := range nm.dlls { taken[n] = true }
	for _, n := range nm.consts { taken[n] = true }
	for _, n := range nm.structs { taken[n] = true }
	for _, n := range nm.classes { taken[n] = true }
	for n := range nm.varNames { taken[n] = true }
	for n := range taken {
		if _, ok := nm.bareCmd[n]; ok {
			nm.bareDup[n] = true
		}
	}
}

// varScopeEntry 记录变量名所属的可见性分组，用于判断「同名不同变量」是否真的冲突。
type varScopeEntry struct {
	name  string
	group string
	id    int32
}

// computeVarAmbiguity 找出必须写成 __变量(id) 的变量：
// 局部变量之间跨方法同名不冲突，局部与全局/程序集/窗口控件同名才冲突。
func (nm *NameMap) computeVarAmbiguity() {
	nm.varAmbiguous = map[int32]bool{}
	if nm.file == nil || nm.file.Code == nil {
		return
	}
	cs := nm.file.Code
	var entries []varScopeEntry
	add := func(vs []*VariableInfo, group string) {
		for _, v := range vs {
			if v.Name == "" {
				continue
			}
			entries = append(entries, varScopeEntry{v.Name, group, v.ID})
		}
	}
	add(cs.GlobalVars, "global")
	for _, m := range cs.Methods {
		add(m.Variables, fmt.Sprintf("m:%d", m.ID))
		add(m.Parameters, fmt.Sprintf("m:%d", m.ID))
	}
	for _, c := range cs.Classes {
		add(c.Variables, fmt.Sprintf("class:%d", c.ID))
	}
	if nm.file.Resources != nil {
		for _, w := range nm.file.Resources.Forms {
			for _, e := range w.Elements {
				if e.Name == "" {
					continue
				}
				entries = append(entries, varScopeEntry{e.Name, fmt.Sprintf("win:%d", w.ID), e.ID})
			}
		}
	}
	byName := map[string][]varScopeEntry{}
	for _, e := range entries {
		byName[e.name] = append(byName[e.name], e)
	}
	for _, list := range byName {
		for i, a := range list {
			for j, b := range list {
				if i == j || a.id == b.id {
					continue
				}
				if strings.HasPrefix(a.group, "m:") && strings.HasPrefix(b.group, "m:") && a.group != b.group {
					continue // 不同方法的局部变量不互相遮蔽
				}
				nm.varAmbiguous[a.id] = true
			}
		}
	}
}

// computeAmbiguity 统计「同名不同 ID」的标识（子程序/常量/DLL/数据类型/类）。
// 这些类别共享同一个名字空间，名字撞车时必须写成显式形式才能无损还原。
func (nm *NameMap) computeAmbiguity() {
	ids := map[string]map[int32]bool{}
	note := func(name string, id int32) {
		if name == "" {
			return
		}
		if ids[name] == nil {
			ids[name] = map[int32]bool{}
		}
		ids[name][id] = true
	}
	for id, n := range nm.methods { note(n, id) }
	for id, n := range nm.consts { note(n, id) }
	for id, n := range nm.dlls { note(n, id) }
	for id, n := range nm.structs { note(n, id) }
	for id, n := range nm.classes { note(n, id) }
	nm.ambig = map[string]bool{}
	for name, set := range ids {
		if len(set) > 1 {
			nm.ambig[name] = true
			nm.memberDup[name] = true
			nm.constDup[name] = true
			nm.dllDup[name] = true
			nm.methodDup[name] = true
		}
	}
}

// SetScope 计算某方法可见作用域内「同名不同 ID」的变量，这些变量必须写成 __变量(id)。
func (nm *NameMap) SetScope(m *MethodInfo) {
	nm.varDup = map[string]bool{}
	if nm.file == nil || nm.file.Code == nil {
		return
	}
	cs := nm.file.Code
	seen := map[string]int32{}
	note := func(name string, id int32) {
		if name == "" {
			return
		}
		if prev, ok := seen[name]; ok && prev != id {
			nm.varDup[name] = true
		}
		seen[name] = id
	}
	for _, v := range cs.GlobalVars { note(v.Name, v.ID) }
	if m != nil {
		for _, c := range cs.Classes {
			if c.ID != m.Class { continue }
			for _, v := range c.Variables { note(v.Name, v.ID) }
		}
		for _, v := range m.Parameters { note(v.Name, v.ID) }
		for _, v := range m.Variables { note(v.Name, v.ID) }
	}
	if nm.file.Resources != nil {
		for _, w := range nm.file.Resources.Forms {
			if m != nil && w.ID != m.Class { continue }
			for _, e := range w.Elements { note(e.Name, e.ID) }
		}
	}
}

func (nm *NameMap) name(id int32) string {
	if v, ok := nm.methods[id]; ok { return v }
	if v, ok := nm.vars[id]; ok { return v }
	if v, ok := nm.consts[id]; ok { return v }
	if v, ok := nm.classes[id]; ok { return v }
	if v, ok := nm.structs[id]; ok { return v }
	if v, ok := nm.dlls[id]; ok { return v }
	return fmt.Sprintf("__标识_%08X", uint32(id))
}

// libCommandName 还原支持库命令名：优先用内置命令表查真实名称，
// 未收录的命令退化为「支持库名.命令#N」占位。
func (nm *NameMap) libCommandName(libID, methodID int32) string {
	if libID >= 0 && int(libID) < len(nm.libs) {
		lib := nm.libs[libID]
		prefix := lib.Name
		if lib.FileName != "" {
			prefix = lib.FileName
		} else if prefix == "" {
			prefix = fmt.Sprintf("库%d", libID)
		}
		if real := uniqueLibCommandName(lib, methodID); real != "" {
			if _, ok := nm.bareCmd[real]; ok && !nm.bareDup[real] {
				return real
			}
			return prefix + "." + real
		}
		return fmt.Sprintf("%s.命令#%d", prefix, methodID)
	}
	return fmt.Sprintf("支持库命令#%d", methodID)
}

// dataTypeName 对应 IdToNameMap.GetDataTypeName。
func (nm *NameMap) dataTypeName(dt int32) string {
	switch uint32(dt) {
	case 0x00000000: return ""
	case 0x80000000: return "通用型"
	case 0x80000101: return "字节型"
	case 0x80000201: return "短整数型"
	case 0x80000301: return "整数型"
	case 0x80000401: return "长整数型"
	case 0x80000501: return "小数型"
	case 0x80000601: return "双精度小数型"
	case 0x80000002: return "逻辑型"
	case 0x80000003: return "日期时间型"
	case 0x80000004: return "文本型"
	case 0x80000005: return "字节集"
	case 0x80000006: return "子程序指针"
	}
	if v, ok := nm.structs[dt]; ok {
		if !nm.structDup[v] {
			return v
		}
	}
	return fmt.Sprintf("数据类型_%08X", uint32(dt))
}

// operatorMap 对应 CallExpression.OperatorMap。
var operatorMap = map[int32]struct{ sym string; prec, kind int }{
	15: {"×", 2, 2}, 16: {"÷", 2, 2}, 17: {"＼", 3, 2}, 18: {"％", 4, 2},
	19: {"＋", 5, 2}, 20: {"－", 5, 2}, 21: {"-", 1, 1},
	38: {"＝", 6, 3}, 39: {"≠", 6, 3}, 40: {"＜", 6, 3}, 41: {"＞", 6, 3},
	42: {"≤", 6, 3}, 43: {"≥", 6, 3}, 44: {"?=", 6, 3},
	45: {"且", 7, 2}, 46: {"或", 8, 2}, 52: {"＝", 9, 3},
}

// GenerateText 生成完整的易语言源码文本。
func GenerateText(f *EFile) string {
	nm := NewNameMap(f)
	var b strings.Builder
	if f.Resources != nil && len(f.Resources.Constants) > 0 {
		b.WriteString("' ============ 常量 ============\n")
		for _, c := range f.Resources.Constants {
			b.WriteString("常量 " + c.Name + " = " + constValue(c, nm) + "\n")
		}
		b.WriteString("\n")
	}
	if f.Code == nil { return b.String() }
	cs := f.Code
	if len(cs.Libraries) > 0 {
		b.WriteString("' ============ 支持库引用 ============\n")
		for _, l := range cs.Libraries {
			fmt.Fprintf(&b, "' 支持库: %s  {%s}  v%d.%d\n", l.Name, l.GuidString, l.VersionMajor, l.VersionMinor)
		}
		b.WriteString("\n")
	}
	// 结构体
	if len(cs.Structs) > 0 {
		b.WriteString("' ============ 数据类型 ============\n")
		for _, s := range cs.Structs {
			fmt.Fprintf(&b, ".数据类型 %s\n", s.Name)
			for _, m := range s.Members {
				fmt.Fprintf(&b, "    .成员 %s, %s\n", m.Name, nm.dataTypeName(m.DataType))
			}
			b.WriteString("\n")
		}
	}
	// DLL 命令
	if len(cs.DllDeclares) > 0 {
		b.WriteString("' ============ DLL命令 ============\n")
		for _, d := range cs.DllDeclares {
			fmt.Fprintf(&b, ".DLL命令 %s, %s, \"%s\", \"%s\"\n", d.Name, nm.dataTypeName(d.ReturnDataType), d.LibraryName, d.EntryPoint)
			for _, p := range d.Parameters {
				fmt.Fprintf(&b, "    .参数 %s, %s\n", p.Name, nm.dataTypeName(p.DataType))
			}
			b.WriteString("\n")
		}
	}
	// 程序集 + 方法
	methodsByClass := map[int32][]*MethodInfo{}
	methodByID := map[int32]*MethodInfo{}
	for _, m := range cs.Methods { methodByID[m.ID] = m }
	for _, c := range cs.Classes {
		for _, mid := range c.Methods {
			if m, ok := methodByID[mid]; ok { methodsByClass[c.ID] = append(methodsByClass[c.ID], m) }
		}
	}
	// 未挂到任何程序集的方法
	assigned := map[int32]bool{}
	for _, ms := range methodsByClass { for _, m := range ms { assigned[m.ID] = true } }
	var orphan []*MethodInfo
	for _, m := range cs.Methods { if !assigned[m.ID] { orphan = append(orphan, m) } }

	for _, c := range cs.Classes {
		fmt.Fprintf(&b, "程序集 %s\n", c.Name)
		for _, v := range c.Variables {
			fmt.Fprintf(&b, "    .程序集变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
		}
		for _, m := range methodsByClass[c.ID] {
			b.WriteString("\n")
			writeMethod(&b, m, nm)
		}
		b.WriteString("\n")
	}
	if len(orphan) > 0 {
		b.WriteString("' ============ 独立子程序 ============\n")
		for _, m := range orphan { writeMethod(&b, m, nm); b.WriteString("\n") }
	}
	return b.String()
}

func writeMethod(b *strings.Builder, m *MethodInfo, nm *NameMap) {
	pub := ""
	if m.IsPublic() { pub = ", 公开" }
	ret := nm.dataTypeName(m.ReturnDataType)
	if ret != "" { ret = ", " + ret }
	fmt.Fprintf(b, ".子程序 %s%s%s\n", m.Name, ret, pub)
	for _, p := range m.Parameters {
		fmt.Fprintf(b, "    .参数 %s, %s\n", p.Name, nm.dataTypeName(p.DataType))
	}
	for _, v := range m.Variables {
		fmt.Fprintf(b, "    .局部变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
	}
	nm.SetScope(m)
	stmts, err := ParseStatementBlock(m.Code.ExpressionData, Decoder(gbk.Decode))
	if err != nil {
		fmt.Fprintf(b, "    ' [反编译失败: %v]\n", err)
	} else {
		writeStmts(b, stmts, 1, nm)
	}
}

// unexaminedText 渲染「未审查代码」语句：普通文本直接输出，含引号时改用 base64 形式。
func unexaminedText(st *UnexaminedStmt) string {
	head := ""
	if st.MethodID != 0 || st.LibraryID != -1 || st.Flags != 0 {
		head = fmt.Sprintf("(%d, %d, %d, ", st.LibraryID, st.MethodID, st.Flags)
	} else {
		head = "("
	}
	if strings.ContainsAny(st.Code, "“”\n") {
		return "__未审查B64" + head + fmt.Sprintf("“%s”)", base64.StdEncoding.EncodeToString([]byte(st.Code)))
	}
	return "__未审查" + head + "“" + st.Code + "”)"
}

func writeStmts(b *strings.Builder, stmts []Stmt, indent int, nm *NameMap) {
	pad := strings.Repeat("    ", indent)
	for _, s := range stmts {
		switch st := s.(type) {
		case *ExprStmt:
			if st.Expr == nil {
				// 纯注释语句：直接写注释行，和易语言源码一致。
				// 带额外标志位的空语句必须保留显式写法，否则字节码会丢东西。
				if st.EmptyLib == -1 && st.EmptyMid == 0 && st.EmptyFlags == 0 {
					if st.Comment != "" {
						b.WriteString(pad + "' " + st.Comment + "\n")
					}
					continue
				}
				b.WriteString(fmt.Sprintf("%s__空命令(%d, %d, %d)%s\n", pad, st.EmptyLib, st.EmptyMid, st.EmptyFlags, trailingComment(st.Comment)))
				continue
			}
			code := exprText(st.Expr, nm, 0)
			if st.Comment != "" { code += "  '" + st.Comment }
			if st.Mask { code = "'@屏蔽 " + code }
			b.WriteString(pad + code + "\n")
		case *UnexaminedStmt:
			b.WriteString(pad + unexaminedText(st) + "\n")
		case *IfStmt:
			b.WriteString(pad + ".如果真 (" + exprText(st.Condition, nm, 0) + ")" + trailingComment(st.Comment) + "\n")
			writeStmts(b, st.Block, indent+1, nm)
			b.WriteString(pad + ".如果真结束\n")
		case *IfElseStmt:
			b.WriteString(pad + ".如果 (" + exprText(st.Condition, nm, 0) + ")" + trailingComment(st.Comment) + "\n")
			writeStmts(b, st.BlockTrue, indent+1, nm)
			b.WriteString(pad + ".否则\n")
			writeStmts(b, st.BlockFalse, indent+1, nm)
			b.WriteString(pad + ".如果结束\n")
		case *LoopStmt:
			b.WriteString(pad + loopHeader(st, nm) + trailingComment(st.Comment) + "\n")
			writeStmts(b, st.Block, indent+1, nm)
			b.WriteString(pad + loopFooter(st, nm) + "\n")
		case *SwitchStmt:
			// 易语言写法：.判断开始 (条件1) / .判断 (条件2) / .默认 / .判断结束
			for i, c := range st.Cases {
				cond := exprText(c.Condition, nm, 0)
				if c.Flags != 0 {
					cond = fmt.Sprintf("__标记(%d, %s)", c.Flags, cond)
				}
				if i == 0 {
					b.WriteString(pad + ".判断开始 (" + cond + ")" + trailingComment(c.Comment) + "\n")
				} else {
					b.WriteString(pad + ".判断 (" + cond + ")" + trailingComment(c.Comment) + "\n")
				}
				writeStmts(b, c.Block, indent+1, nm)
			}
			b.WriteString(pad + ".默认\n")
			writeStmts(b, st.DefaultBlock, indent+1, nm)
			b.WriteString(pad + ".判断结束\n")
		}
	}
}

func loopHeader(l *LoopStmt, nm *NameMap) string {
	switch l.Kind {
	case "while": return ".判断循环首 (" + exprText(l.Condition, nm, 0) + ")"
	case "dowhile": return ".循环判断首 ()"
	case "counter": return ".计次循环首 (" + exprText(l.Count, nm, 0) + ", " + exprText(l.Var, nm, 0) + ")"
	case "for": return ".变量循环首 (" + exprText(l.Start, nm, 0) + ", " + exprText(l.End, nm, 0) + ", " + exprText(l.Step, nm, 0) + ", " + exprText(l.Var, nm, 0) + ")"
	}
	return ".循环首"
}

// trailingComment 把注释拼到语句尾部。
func trailingComment(c string) string {
	if c == "" {
		return ""
	}
	return "  '" + c
}

func loopFooter(l *LoopStmt, nm *NameMap) string {
	switch l.Kind {
	case "while":
		return ".判断循环尾 ()"
	case "dowhile":
		return ".循环判断尾 (" + exprText(l.Condition, nm, 0) + ")"
	case "counter":
		return ".计次循环尾 ()"
	case "for":
		return ".变量循环尾 ()"
	}
	return ".循环尾 ()"
}

// exprText 把表达式转回易语言文本（含运算符中缀）。
// precAtom 是「原子位置」的伪优先级：成员访问目标、数组下标等位置上的运算符表达式必须加括号。
const precAtom = 10

func exprText(e Expr, nm *NameMap, parentPrec int) string {
	switch x := e.(type) {
	case nil:
		return ""
	case *NumberLit:
		if x.IsInt {
			return strconv.FormatInt(int64(x.IntVal), 10)
		}
		return formatFloat(x.Value)
	case *BoolLit:
		if x.Value { return "真" }
		return "假"
	case *DateTimeLit:
		if x.OADate == float64(int64(x.OADate)) {
			t := oadateToTime(x.OADate)
			return fmt.Sprintf("[%s]", t.Format("2006年01月02日"))
		}
		return fmt.Sprintf("[@%s]", strconv.FormatFloat(x.OADate, 'g', -1, 64))
	case *StringLit:
		return "“" + x.Value + "”"
	case *DefaultValue:
		return ""
	case *ParamListEnd, *ArrayLiteralEnd:
		return ""
	case *Variable:
		n := nm.name(x.ID)
		if nm.varDup[n] || nm.varAmbiguous[x.ID] || strings.HasPrefix(n, "__标识_") {
			return fmt.Sprintf("__变量(%d)", x.ID)
		}
		return n
	case *MethodPtr:
		if n := nm.name(x.MethodID); nm.methodDup[n] || nm.varDup[n] {
			return "__方法指针(" + fmt.Sprintf("%d", x.MethodID) + ")"
		} else {
			return "&" + n
		}
	case *ConstantRef:
		name := nm.name(x.ConstantID)
		if x.LibraryID == -2 && (nm.constDup[name] || nm.varNames[name] || strings.HasPrefix(name, "__标识_")) {
			return fmt.Sprintf("__常量(%d)", x.ConstantID)
		}
		if x.LibraryID != -2 {
			return fmt.Sprintf("__库常量(%d,%d)", x.LibraryID, x.ConstantID)
		}
		return name
	case *EnumConstant:
		return fmt.Sprintf("枚举_%d_%d_%d", x.StructID, x.LibraryID, x.MemberID)
	case *ArrayLit:
		parts := make([]string, len(x.Items))
		for i, it := range x.Items { parts[i] = exprText(it, nm, 0) }
		return "{" + strings.Join(parts, ", ") + "}"
	case *AccessMember:
		if x.IsLib {
			return exprText(x.Target, nm, precAtom) + fmt.Sprintf(".__成员(%d,%d,%d)", x.LibraryID, x.StructID, x.MemberID)
		}
		name := nm.memberName[[2]int32{x.StructID, x.MemberID}]
		if name == "" || nm.memberDup[name] {
			return exprText(x.Target, nm, precAtom) + fmt.Sprintf(".__字段(%d,%d)", x.StructID, x.MemberID)
		}
		return exprText(x.Target, nm, precAtom) + "." + name
	case *AccessArray:
		return exprText(x.Target, nm, precAtom) + "[" + exprText(x.Index, nm, 0) + "]"
	case *NaVRef:
		return "__本对象(" + exprText(x.Inner, nm, 0) + ")"
	case *Call:
		return callText(x, nm, parentPrec)
	}
	return "?"
}

// callText 渲染调用；带额外标志位（如 0x0001）时用 __标记(N, ...) 裹住，保证可逆。
func callText(c *Call, nm *NameMap, parentPrec int) string {
	body := callText0(c, nm, parentPrec)
	if c.ExtraFlags != 0 {
		return fmt.Sprintf("__标记(%d, %s)", c.ExtraFlags, body)
	}
	return body
}

func callText0(c *Call, nm *NameMap, parentPrec int) string {
	// 运算符
	if c.Target == nil && c.LibraryID == 0 {
		if op, ok := operatorMap[c.MethodID]; ok {
			// precAtom 表示「原子位置」（成员/下标的目标），任何运算符都要加括号。
			needParen := parentPrec != 0 && (parentPrec >= precAtom || op.prec >= parentPrec)
			var s string
			switch op.kind {
			case 1: // 一元
				s = op.sym + exprText(firstOr(c.Params, 0), nm, op.prec)
			case 2, 3: // 二元/多目
				parts := make([]string, len(c.Params))
				for i, p := range c.Params { parts[i] = exprText(p, nm, op.prec) }
				s = strings.Join(parts, " "+op.sym+" ")
			}
			if needParen { return "(" + s + ")" }
			return s
		}
	}
	// 普通调用 / 子程序
	var name string
	switch {
	case c.LibraryID == -3: // 外部 DLL 命令（methodID 实为 DLL 声明 ID）
		name = nm.name(c.MethodID)
		if nm.dllDup[name] || strings.HasPrefix(name, "__标识_") {
			args := make([]string, len(c.Params))
			for i, p := range c.Params {
				args[i] = exprText(p, nm, 0)
			}
			all := append([]string{fmt.Sprintf("%d", c.MethodID)}, args...)
			return "__DLL(" + strings.Join(all, ", ") + ")"
		}
	case c.LibraryID >= 0: // 支持库命令（命令表需本地 .fne，离线用占位）
		name = nm.libCommandName(c.LibraryID, c.MethodID)
	default: // -2 用户子程序 / -1 空
		name = nm.name(c.MethodID)
		if c.Target == nil && (nm.methodDup[name] || strings.HasPrefix(name, "__标识_")) {
			args := make([]string, len(c.Params))
			for i, p := range c.Params {
				args[i] = exprText(p, nm, 0)
			}
			all := append([]string{fmt.Sprintf("%d", c.MethodID)}, args...)
			return "__子程序(" + strings.Join(all, ", ") + ")"
		}
	}
	args := make([]string, len(c.Params))
	for i, p := range c.Params { args[i] = exprText(p, nm, 0) }
	if len(c.Params) == 1 {
		if _, ok := c.Params[0].(*DefaultValue); ok { args[0] = "__默认值" }
	}
	call := name + " (" + strings.Join(args, ", ") + ")"
	if c.Target != nil {
		// 目标调用：库号/命令号显式写出，避免重解析时丢失绑定
		all := append([]string{fmt.Sprintf("%d", c.LibraryID), fmt.Sprintf("%d", c.MethodID), exprText(c.Target, nm, 0)}, args...)
		return "__调用目标(" + strings.Join(all, ", ") + ")"
	}
	return call
}

func firstOr(ps []Expr, i int) Expr {
	if i < len(ps) { return ps[i] }
	return nil
}

// resourceMarker / resourceMarkerEnd 标记常量里的二进制资源（字节集/图片/声音等）。
// 采用 base64 内联，使导出的文本成为「完整源码」：外部工具/AI 可直接读出并还原原始字节。
const (
	resourceMarker    = "<资源base64:"
	resourceMarkerEnd = ">"
)

// encodeResource 把二进制资源编码为可内联的 base64 文本。
func encodeResource(b []byte) string {
	return resourceMarker + base64.StdEncoding.EncodeToString(b) + resourceMarkerEnd
}

// DecodeResource 把「<资源base64:...>」还原为原始字节；不是资源标记时返回 nil, false。
func DecodeResource(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, resourceMarker) || !strings.HasSuffix(s, resourceMarkerEnd) {
		return nil, false
	}
	inner := s[len(resourceMarker) : len(s)-len(resourceMarkerEnd)]
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(inner))
	if err != nil { return nil, false }
	return b, true
}

func constValue(c *ConstantInfo, nm *NameMap) string {
	switch v := c.Value.(type) {
	case nil: return ""
	case string: return "“" + v + "”"
	case bool: if v { return "真" }; return "假"
	case float64: return fmt.Sprintf("%g", v)
	case []byte: return encodeResource(v)
	}
	return ""
}

// OADate: .NET DateTime.ToOADate 的基准是 1899-12-30。
func oadateToTime(oa float64) time.Time {
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	days := int(oa)
	frac := oa - float64(days)
	nsec := int64(frac * 24 * 60 * 60 * 1e9)
	return base.AddDate(0, 0, days).Add(time.Duration(nsec))
}

// formatFloat 输出可无损回读的浮点数文本（整数值补 .0，与整数常量区分）。
// 不用科学计数法：易语言源码里 99999999 就是 99999999，不是 9.9999999e+07。
func formatFloat(v float64) string {
	switch {
	case v > -1e15 && v < 1e15 && v == float64(int64(v)):
		// 整数值直接写整数：易语言源码里就是 0、500、99999999，不写 0.0
		return strconv.FormatFloat(v, 'f', 0, 64)
	case v > -1e15 && v < 1e15:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
}
