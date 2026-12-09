package epl

// 本文件实现「目录模式」的布局：一个实体一个文本文件，文本是唯一可编辑来源；
// _结构/*.json 只保存文本无法表达的机器数据（ID、内存地址、未知字节、
// 控件原始载荷、段表），同一份内容不再在两处重复出现。
//
// 目录结构：
//   清单.txt                说明
//   工程信息.txt            版本 / 语言 / 支持库
//   常量.txt                常量表（可编辑）
//   常量资源/<常量名>        二进制资源常量（图片/声音，原样字节，无后缀）
//   窗口/NNN_名.txt         窗口 + 控件（可编辑：名称/类型/位置/大小）
//   数据类型/NNN_名.txt     数据类型 + 成员
//   DLL命令/NNN_名.txt      DLL 命令 + 参数
//   全局变量.txt            全局变量
//   程序集/NNN_名/           _程序集信息.txt + 每个子程序一个 txt
//   _结构/工程.json         段表与系统信息（不要改）
//   _结构/程序.json         程序集/子程序/变量/数据类型/DLL 的 ID 与未知字节（不要改）
//   _结构/资源.json         常量与窗口控件的原始载荷（不要改）
//   _结构/辅助流.json       未改动子程序的辅助引用表（不要改）

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"e2txt-go/pkg/gbk"
)

const (
	dxManifest  = "清单.txt"
	dxMetaDir   = "_结构"
	dxProjJSON  = "工程.json"
	dxCodeJSON  = "程序.json"
	dxResJSON   = "资源.json"
	dxInfoFile  = "工程信息.txt"
	dxConstFile = "常量.txt"
	dxGlobals   = "全局变量.txt"

	dxResDir   = "常量资源"
	dxFormDir  = "窗口"
	dxTypeDir  = "数据类型"
	dxDllDir   = "DLL命令"
	dxClassDir = "程序集"

	dxCodeMarker = "' ---- 以下为代码（可编辑）----"
	dxIDPrefix   = "' 子程序ID: "
)

// ---------- 机器数据 ----------

type dxSectionMeta struct {
	Name string `json:"名"`
	Key  int32  `json:"键"`
	Opt  bool   `json:"可选,omitempty"`
	Kind string `json:"类型"` // raw/system/code/resource
	Raw  []byte `json:"原始,omitempty"`
	// 段头那 30 字节原名。原件里有几个段（如结束段）这个字段是垃圾字节，
	// 不原样写回就没法逐字节一致，所以照抄。
	RawName []byte `json:"原名,omitempty"`
}

type dxSysMeta struct {
	U1   int32  `json:"未知1,omitempty"`
	U2   int32  `json:"未知2,omitempty"`
	Tail []byte `json:"尾部,omitempty"`
}

type dxClassMeta struct {
	ID      int32    `json:"ID"`
	Mem     int32    `json:"内存,omitempty"`
	Form    int32    `json:"窗口,omitempty"`
	Base    int32    `json:"基类,omitempty"`
	Methods []int32  `json:"方法,omitempty"`
	VarIDs  []int32  `json:"变量ID,omitempty"`
	VarTail [][]byte `json:"变量尾,omitempty"`
}

type dxMethodMeta struct {
	ID      int32    `json:"ID"`
	Mem     int32    `json:"内存,omitempty"`
	Class   int32    `json:"程序集,omitempty"`
	ParamID []int32  `json:"参数ID,omitempty"`
	LocalID []int32  `json:"局部ID,omitempty"`
	ParamT  [][]byte `json:"参数尾,omitempty"`
	LocalT  [][]byte `json:"局部尾,omitempty"`
	Code    *dxCode  `json:"代码,omitempty"`    // 仅文本无法表达的代码（未改动时按原件写回）
	Unparse bool     `json:"未解析,omitempty"`  // 文本无法完整表达
	TextCRC uint32   `json:"文本CRC,omitempty"` // 导出时该 txt 的 CRC，用于判断是否被修改过
}

type dxCode struct {
	Line []byte `json:"行号"`
	Blk  []byte `json:"块"`
	MRef []byte `json:"方法引用"`
	VRef []byte `json:"变量引用"`
	CRef []byte `json:"常量引用"`
	Expr []byte `json:"表达式"`
}

type dxVarMeta struct {
	ID   int32  `json:"ID"`
	Tail []byte `json:"尾,omitempty"`
}

type dxStructMeta struct {
	ID      int32    `json:"ID"`
	Mem     int32    `json:"内存,omitempty"`
	MemIDs  []int32  `json:"成员ID,omitempty"`
	MemTail [][]byte `json:"成员尾,omitempty"`
}

type dxDllMeta struct {
	ID      int32    `json:"ID"`
	Mem     int32    `json:"内存,omitempty"`
	ParamID []int32  `json:"参数ID,omitempty"`
	ParamT  [][]byte `json:"参数尾,omitempty"`
}

type dxLibMin struct {
	Cmd   int32 `json:"命令,omitempty"`
	Type  int16 `json:"类型,omitempty"`
	Const int16 `json:"常量,omitempty"`
}

type dxCodeMeta struct {
	AllocID int32          `json:"分配ID"`
	LibMin  []dxLibMin     `json:"支持库需求,omitempty"`
	Flag    int32          `json:"标志,omitempty"`
	FlagX   []byte         `json:"标志附加,omitempty"`
	Main    int32          `json:"主子程序,omitempty"`
	Icon    []byte         `json:"图标,omitempty"`
	Debug   string         `json:"调试参数,omitempty"`
	Tail    []byte         `json:"尾部,omitempty"`
	Classes []dxClassMeta  `json:"程序集,omitempty"`
	Methods []dxMethodMeta `json:"子程序,omitempty"`
	Globals []dxVarMeta    `json:"全局变量,omitempty"`
	Structs []dxStructMeta `json:"数据类型,omitempty"`
	Dlls    []dxDllMeta    `json:"DLL命令,omitempty"`
}

type dxConstMeta struct {
	ID   int32  `json:"ID"`
	File string `json:"资源,omitempty"` // 常量资源/ 下的文件名
	Tail []byte `json:"尾,omitempty"`
	// 布尔常量在原件里有 2 字节和 4 字节两种写法，必须留着才知道按哪种写回。
	ValueSize int `json:"值宽,omitempty"`
}

type dxElemMeta struct {
	ID   int32  `json:"ID"`
	Body []byte `json:"原始,omitempty"` // 控件完整原始载荷
}

type dxFormMeta struct {
	ID      int32        `json:"ID"`
	Mem     int32        `json:"内存,omitempty"`
	Unknown int32        `json:"未知,omitempty"`
	Class   int32        `json:"类,omitempty"`
	Elems   []dxElemMeta `json:"控件,omitempty"`
}

type dxResMeta struct {
	Tail    []byte        `json:"尾部,omitempty"`
	Consts  []dxConstMeta `json:"常量,omitempty"`
	Forms   []dxFormMeta  `json:"窗口,omitempty"`
}

// dxMeta 是重建时用的聚合视图（三个 json 拼起来）。
type dxMeta struct {
	Sections []dxSectionMeta
	System   dxSysMeta
	Code     *dxCodeMeta
	Res      *dxResMeta
}

// dxProjDoc 是 _结构/工程.json：段表与系统信息的未知字段。
type dxProjDoc struct {
	Sections []dxSectionMeta `json:"段表"`
	System   dxSysMeta       `json:"系统信息"`
}

// ---------- 通用文本工具 ----------

// quoteText 把任意文本写成一行可读的字面量（转义 \ " 换行 等）。
func quoteText(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// unquoteText 解析 quoteText 写出的字面量。
func unquoteText(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", fmt.Errorf("不是合法字符串: %s", s)
	}
	body := s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			b.WriteByte(c)
			continue
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		default:
			b.WriteByte(body[i])
		}
	}
	return b.String(), nil
}

// renderName 名称需要加引号时（含逗号/引号/首尾空格/为空）加引号。
func renderName(s string) string {
	if s == "" || strings.TrimSpace(s) != s || strings.ContainsAny(s, ",\"|") {
		return quoteText(s)
	}
	return s
}

// splitFields 按逗号切分参数，尊重引号内的逗号。
func splitFields(s string) []string {
	var out []string
	var cur strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			if inStr && i > 0 && s[i-1] == '\\' {
				cur.WriteByte(c)
				continue
			}
			inStr = !inStr
			cur.WriteByte(c)
		case c == ',' && !inStr:
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

// atoiS 解析带符号整数（atoi 只认无符号）。
func atoiS(s string) int64 {
	s = strings.TrimSpace(s)
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// fmtFloat 用最短往返表示写小数（整数不带小数点）。
func fmtFloat(v float64) string {
	if v == float64(int64(v)) && v >= -1e15 && v <= 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// constTypeName 常量值类型 → 文本里的类型词。
func constTypeName(kind string, id int32) string {
	switch kind {
	case "null":
		return "空"
	case "number":
		return "数值"
	case "bool":
		return "逻辑"
	case "date":
		return "日期"
	case "string":
		return "文本"
	case "resource":
		switch uint32(id) >> 28 {
		case 2:
			return "图片"
		case 3:
			return "声音"
		}
		return "资源"
	}
	return kind
}

func constKindOf(id int32) string {
	switch uint32(id) >> 28 {
	case 1:
		return "const"
	case 2:
		return "picture"
	case 3:
		return "sound"
	}
	return "const"
}

// ---------- 工程信息 ----------

func renderInfo(f *EFile) string {
	var b strings.Builder
	b.WriteString("' 工程信息（可编辑）\n")
	b.WriteString("' .版本/.格式 = 主版本, 次版本；.语言 2052 = 简体中文；.支持库 用 | 分隔\n\n")
	if f.SystemInfo != nil {
		si := f.SystemInfo
		fmt.Fprintf(&b, ".版本 %d, %d\n", si.ESystemVersion.Major, si.ESystemVersion.Minor)
		fmt.Fprintf(&b, ".格式 %d, %d\n", si.EProjectFormatVer.Major, si.EProjectFormatVer.Minor)
		fmt.Fprintf(&b, ".语言 %d\n", si.Language)
		fmt.Fprintf(&b, ".文件类型 %d\n", si.FileType)
		fmt.Fprintf(&b, ".工程类型 %d\n", si.ProjectType)
	}
	if f.Code != nil && len(f.Code.Libraries) > 0 {
		b.WriteString("\n' 支持库：文件名 | GUID | 主版本 | 次版本 | 名称\n")
		for _, l := range f.Code.Libraries {
			parts := strings.Split(libRefLine(l), "\r")
			fmt.Fprintf(&b, ".支持库 %s\n", strings.Join(parts, " | "))
		}
	}
	return b.String()
}

func parseInfo(text string) (*SystemInfo, []*LibraryRef, error) {
	si := &SystemInfo{}
	var libs []*LibraryRef
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		key := ""
		rest := ""
		if i := strings.IndexByte(t, ' '); i > 0 {
			key, rest = t[:i], strings.TrimSpace(t[i+1:])
		} else {
			key = t
		}
		switch key {
		case ".版本":
			fs := splitFields(rest)
			if len(fs) >= 2 {
				si.ESystemVersion = Version{int16(atoi(fs[0])), int16(atoi(fs[1]))}
			}
		case ".格式":
			fs := splitFields(rest)
			if len(fs) >= 2 {
				si.EProjectFormatVer = Version{int16(atoi(fs[0])), int16(atoi(fs[1]))}
			}
		case ".语言":
			si.Language = int32(atoi(rest))
		case ".文件类型":
			si.FileType = int32(atoi(rest))
		case ".工程类型":
			si.ProjectType = int32(atoi(rest))
		case ".支持库":
			var partsRaw []string
			for _, x := range strings.Split(rest, "|") {
				partsRaw = append(partsRaw, strings.TrimSpace(x))
			}
			raw := strings.Join(partsRaw, "\r")
			parts := strings.Split(raw, "\r")
			l := &LibraryRef{Raw: raw}
			if len(parts) > 0 {
				l.FileName = parts[0]
			}
			if len(parts) > 1 {
				l.GuidString = parts[1]
			}
			if len(parts) > 2 {
				l.VersionMajor = atoi(parts[2])
			}
			if len(parts) > 3 {
				l.VersionMinor = atoi(parts[3])
			}
			if len(parts) > 4 {
				l.Name = parts[4]
			}
			libs = append(libs, l)
		}
	}
	return si, libs, nil
}

// ---------- 常量 ----------

func renderConstants(f *EFile) (string, []dirFileBin) {
	var b strings.Builder
	b.WriteString("' 常量表（可编辑）\n")
	b.WriteString("' 写法：.常量 名称, 类型, 值 [, 标志=数字] [, 备注=\"...\"]\n")
	b.WriteString("' 类型：文本 / 数值 / 逻辑 / 日期 / 图片 / 声音；资源类写 常量资源/<文件名>\n")
	b.WriteString("' 文本里的换行写成 \\n，引号写成 \\\"\n\n")
	var bins []dirFileBin
	if f.Resources == nil {
		return b.String(), bins
	}
	for _, c := range f.Resources.Constants {
		typeName := constTypeName(c.ValueKind, c.ID)
		var val string
		switch c.ValueKind {
		case "null":
			val = ""
		case "number", "date":
			val = fmtFloat(asFloat(c.Value))
		case "bool":
			if v, _ := c.Value.(bool); v {
				val = "真"
			} else {
				val = "假"
			}
		case "string":
			s, _ := c.Value.(string)
			val = quoteText(s)
		case "resource":
			name := safeName(c.Name)
			if name == "" || name == "_" {
				name = fmt.Sprintf("常量_%d", c.ID)
			}
			bins = append(bins, dirFileBin{rel: dxResDir + "/" + name, raw: c.Value.([]byte), constName: c.Name})
			val = dxResDir + "/" + name
		}
		line := fmt.Sprintf(".常量 %s", renderName(c.Name))
		if typeName != "" {
			line += ", " + typeName
			if val != "" {
				line += ", " + val
			}
		}
		if c.Flags != 0 {
			line += fmt.Sprintf(", 标志=%d", c.Flags)
		}
		if c.Comment != "" {
			line += ", 备注=" + quoteText(c.Comment)
		}
		b.WriteString(line + "\n")
	}
	return b.String(), bins
}

// dirFileBin 待写出的二进制文件。
type dirFileBin struct {
	rel       string
	raw       []byte
	constName string
}

func parseConstants(text string) ([]*constantText, error) {
	var out []*constantText
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		if !strings.HasPrefix(t, ".常量") {
			continue
		}
		fields := splitFields(strings.TrimSpace(t[len(".常量"):]))
		if len(fields) == 0 {
			continue
		}
		name, nerr := unquoteLoose(fields[0])
		if nerr != nil {
			return nil, nerr
		}
		c := &constantText{Name: name}
		if len(fields) > 1 {
			c.TypeName = fields[1]
		}
		// 值可能被省略（例如 空 类型），所以不能只看第 3 个字段：
		// 逐个往后看，先认 标志= / 备注=，剩下的第一个字段才是值。
		seenValue := false
		for _, opt := range tailFrom(fields, 2) {
			if strings.HasPrefix(opt, "标志=") {
				c.Flags = int16(atoiS(opt[len("标志="):]))
				c.HasFlags = true
			} else if strings.HasPrefix(opt, "备注=") {
				s, err := unquoteText(opt[len("备注="):])
				if err != nil {
					return nil, err
				}
				c.Comment = s
			} else if !seenValue {
				c.Value = opt
				seenValue = true
			}
		}
		out = append(out, c)
	}
	return out, nil
}

type constantText struct {
	Name     string
	TypeName string
	Value    string
	Flags    int16
	HasFlags bool
	Comment  string
}

// ---------- 变量行 ----------

func renderVarLine(kw, indent string, v *VariableInfo, nm *NameMap) string {
	var b strings.Builder
	name := renderName(v.Name)
	fmt.Fprintf(&b, "%s.%s %s, %s", indent, kw, name, nm.dataTypeName(v.DataType))
	if len(v.UBound) > 0 {
		parts := make([]string, len(v.UBound))
		for i, u := range v.UBound {
			parts[i] = strconv.Itoa(int(u))
		}
		// 多维数组写成 数组="8,3"：维度之间的逗号必须包在引号里，
		// 否则会被当成字段分隔符切断（曾经因此把维度丢掉一维）。
		fmt.Fprintf(&b, ", 数组=%s", quoteText(strings.Join(parts, ",")))
	}
	if v.Flags != 0 {
		fmt.Fprintf(&b, ", 标志=%d", v.Flags)
	}
	if v.Comment != "" {
		fmt.Fprintf(&b, ", 备注=%s", quoteText(v.Comment))
	}
	return b.String()
}

// varText 是解析出来的变量行。
type varText struct {
	Name    string
	TypeName string
	UBound  []int32
	Flags   int16
	HasFlags bool
	Comment string
}

func parseVarLine(line, kw string) (*varText, bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "."+kw) {
		return nil, false
	}
	rest := strings.TrimSpace(t[len(kw)+1:])
	fields := splitFields(rest)
	if len(fields) == 0 {
		return nil, false
	}
	name, nerr := unquoteLoose(fields[0])
	if nerr != nil {
		return nil, false
	}
	v := &varText{Name: name}
	if len(fields) > 1 {
		v.TypeName = fields[1]
	}
	for _, opt := range tailFrom(fields, 2) {
		switch {
		case strings.HasPrefix(opt, "数组="):
			raw := opt[len("数组="):]
			if s, err := unquoteText(strings.TrimSpace(raw)); err == nil {
				raw = s
			}
			for _, p := range strings.Split(raw, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				v.UBound = append(v.UBound, int32(atoiS(p)))
			}
		case strings.HasPrefix(opt, "标志="):
			v.Flags = int16(atoiS(opt[len("标志="):]))
			v.HasFlags = true
		case strings.HasPrefix(opt, "备注="):
			if s, err := unquoteText(opt[len("备注="):]); err == nil {
				v.Comment = s
			}
		}
	}
	return v, true
}

// builtinTypeID 内置数据类型名 → ID。
var builtinTypeID = map[string]uint32{
	"通用型":     0x80000000,
	"字节型":     0x80000101,
	"短整数型":    0x80000201,
	"整数型":     0x80000301,
	"长整数型":    0x80000401,
	"小数型":     0x80000501,
	"双精度小数型":  0x80000601,
	"逻辑型":     0x80000002,
	"日期时间型":   0x80000003,
	"文本型":     0x80000004,
	"字节集":     0x80000005,
	"子程序指针":   0x80000006,
}

// resolveType 把文本里的类型名解析回数据类型 ID。
func resolveType(name string, structs map[string]int32) (int32, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, nil
	}
	if id, ok := builtinTypeID[name]; ok {
		return int32(id), nil
	}
	if id, ok := structs[name]; ok {
		return id, nil
	}
	if strings.HasPrefix(name, "数据类型_") {
		if v, err := strconv.ParseUint(name[len("数据类型_"):], 16, 32); err == nil {
			return int32(uint32(v)), nil
		}
	}
	if v, err := strconv.ParseUint(name, 16, 32); err == nil && len(name) == 8 {
		return int32(uint32(v)), nil
	}
	return 0, fmt.Errorf("未知数据类型 %q", name)
}

// ---------- 窗口 ----------

// skipCStr 跳过以 0 结尾的字符串。
func skipCStr(r *Reader) bool {
	for r.Pos < len(r.Data) {
		if r.ReadByte() == 0 {
			return true
		}
	}
	return false
}

// elemGeomOffset 返回控件几何字段（左/上/宽/高）在载荷中的偏移。
func elemGeomOffset(body []byte) (int, bool) {
	r := NewReader(body)
	if len(body) < 4+20+2 {
		return 0, false
	}
	r.ReadInt32()
	r.ReadBytes(20)
	if !skipCStr(r) {
		return 0, false
	}
	if !skipCStr(r) {
		return 0, false
	}
	r.ReadInt32() // 样式/标志
	if r.Pos+16 > len(body) {
		return 0, false
	}
	return r.Pos, true
}

func elemGeom(body []byte) (l, t, w, h int32, ok bool) {
	off, ok := elemGeomOffset(body)
	if !ok {
		return 0, 0, 0, 0, false
	}
	r := NewReader(body)
	r.Seek(off)
	return r.ReadInt32(), r.ReadInt32(), r.ReadInt32(), r.ReadInt32(), true
}

func patchElemGeom(body []byte, l, t, w, h int32) bool {
	off, ok := elemGeomOffset(body)
	if !ok {
		return false
	}
	putInt32(body[off:], l)
	putInt32(body[off+4:], t)
	putInt32(body[off+8:], w)
	putInt32(body[off+12:], h)
	return true
}

func putInt32(b []byte, v int32) {
	u := uint32(v)
	b[0], b[1], b[2], b[3] = byte(u), byte(u>>8), byte(u>>16), byte(u>>24)
}

// elemTextFields 读出控件载荷里的名称与备注原始字节。
func elemTextFields(body []byte) (name, comment []byte, ok bool) {
	if len(body) < 24 {
		return nil, nil, false
	}
	r := NewReader(body)
	r.Seek(24)
	name = readCStrBytesAt(r)
	comment = readCStrBytesAt(r)
	return name, comment, true
}

func readCStrBytesAt(r *Reader) []byte {
	start := r.Pos
	for r.Pos < len(r.Data) {
		if r.Data[r.Pos] == 0 {
			s := r.Data[start:r.Pos]
			r.Pos++
			return s
		}
		r.Pos++
	}
	return r.Data[start:]
}

// patchElemTextIfChanged 只在名称/备注与载荷里的不同时才改写。
// 没改动就原样返回，保证「原样导出再写回」逐字节一致。
func patchElemTextIfChanged(body []byte, name, comment string) []byte {
	curName, curComment, ok := elemTextFields(body)
	if !ok {
		return body
	}
	nb, err1 := gbkEncode(name)
	cb, err2 := gbkEncode(comment)
	if err1 == nil && err2 == nil && string(nb) == string(curName) && string(cb) == string(curComment) {
		return body
	}
	if out, ok := patchElemText(body, name, comment); ok {
		return out
	}
	return body
}

// patchElemText 把控件名与备注写回载荷。名称/备注都是 CStr、长度可变，
// 只替换这两段，样式、几何和其余扩展字节原样保留；返回新的载荷。
func patchElemText(body []byte, name, comment string) ([]byte, bool) {
	off, ok := elemGeomOffset(body)
	if !ok {
		return body, false
	}
	head := 4 + 20 // DataType + 未知头
	styleAt := off - 4
	if head > styleAt {
		return body, false
	}
	nb, err := gbkEncode(name)
	if err != nil {
		return body, false
	}
	cb, err := gbkEncode(comment)
	if err != nil {
		return body, false
	}
	out := make([]byte, 0, head+len(nb)+1+len(cb)+1+(len(body)-styleAt))
	out = append(out, body[:head]...)
	out = append(out, nb...)
	out = append(out, 0)
	out = append(out, cb...)
	out = append(out, 0)
	out = append(out, body[styleAt:]...)
	return out, true
}

func renderForm(idx int, w *FormInfo) string {
	var b strings.Builder
	b.WriteString("' 窗口（可编辑）：名称 / 备注 / 左边顶边宽高 都能改\n")
	b.WriteString("' 不支持在这里新增或删除控件（控件要跟原有数据一一对应），增删请用易语言 IDE\n")
	fmt.Fprintf(&b, ".窗口 %s", renderName(w.Name))
	if w.Class != 0 {
		fmt.Fprintf(&b, ", 类=%d", w.Class)
	}
	start := 0
	if len(w.Elements) > 0 && w.Elements[0] != nil && uint32(w.Elements[0].DataType) == 0x00010001 && w.Elements[0].Name == "" {
		e := w.Elements[0]
		if l, t, wd, h, ok := elemGeom(e.RawBody); ok {
			fmt.Fprintf(&b, ", 左边=%d, 顶边=%d, 宽度=%d, 高度=%d", l, t, wd, h)
		}
		if w.Comment != "" {
			fmt.Fprintf(&b, ", 备注=%s", quoteText(w.Comment))
		}
		start = 1
	} else if w.Comment != "" {
		fmt.Fprintf(&b, ", 备注=%s", quoteText(w.Comment))
	}
	b.WriteString("\n")
	for _, e := range w.Elements[start:] {
		if e == nil {
			continue
		}
		fmt.Fprintf(&b, "    .控件 %s, 类型=%d", renderName(e.Name), e.DataType)
		if !e.IsMenu {
			if l, t, wd, h, ok := elemGeom(e.RawBody); ok {
				fmt.Fprintf(&b, ", 左边=%d, 顶边=%d, 宽度=%d, 高度=%d", l, t, wd, h)
			}
		}
		if e.Comment != "" {
			fmt.Fprintf(&b, ", 备注=%s", quoteText(e.Comment))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// formText 解析出来的窗口行。
type formText struct {
	Name    string
	Class   int32
	HasGeom bool
	L, T, W, H int32
	Comment string
	Elems   []elemText
}

type elemText struct {
	Name    string
	Type    int32
	HasGeom bool
	L, T, W, H int32
	Comment string
}

func parseFormText(text string) (*formText, error) {
	ft := &formText{}
	found := false
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		switch {
		case strings.HasPrefix(t, ".窗口"):
			fields := splitFields(strings.TrimSpace(t[len(".窗口"):]))
			if len(fields) == 0 {
				continue
			}
			ft.Name, _ = unquoteLoose(fields[0])
			for _, opt := range tailFrom(fields, 1) {
				if err := parseGeomOpt(opt, &ft.Class, &ft.HasGeom, &ft.L, &ft.T, &ft.W, &ft.H, &ft.Comment); err != nil {
					return nil, err
				}
			}
			found = true
		case strings.HasPrefix(t, ".控件"):
			fields := splitFields(strings.TrimSpace(t[len(".控件"):]))
			if len(fields) == 0 {
				continue
			}
			e := elemText{}
			e.Name, _ = unquoteLoose(fields[0])
			for _, opt := range tailFrom(fields, 1) {
				if err := parseGeomOpt(opt, &e.Type, &e.HasGeom, &e.L, &e.T, &e.W, &e.H, &e.Comment); err != nil {
					return nil, err
				}
			}
			ft.Elems = append(ft.Elems, e)
		}
	}
	if !found {
		return nil, fmt.Errorf("缺少 .窗口 行")
	}
	return ft, nil
}

func parseGeomOpt(opt string, class *int32, hasGeom *bool, l, t, w, h *int32, comment *string) error {
	switch {
	case strings.HasPrefix(opt, "类="):
		*class = int32(atoiS(opt[len("类="):]))
	case strings.HasPrefix(opt, "类型="):
		*class = int32(atoiS(opt[len("类型="):]))
	case strings.HasPrefix(opt, "左边="):
		*l = int32(atoiS(opt[len("左边="):]))
		*hasGeom = true
	case strings.HasPrefix(opt, "顶边="):
		*t = int32(atoiS(opt[len("顶边="):]))
	case strings.HasPrefix(opt, "宽度="):
		*w = int32(atoiS(opt[len("宽度="):]))
	case strings.HasPrefix(opt, "高度="):
		*h = int32(atoiS(opt[len("高度="):]))
	case strings.HasPrefix(opt, "备注="):
		s, err := unquoteText(opt[len("备注="):])
		if err != nil {
			return err
		}
		*comment = s
	}
	return nil
}

// ---------- 数据类型 / DLL / 程序集 ----------

func renderStruct(s *StructInfo, nm *NameMap) string {
	var b strings.Builder
	fmt.Fprintf(&b, ".数据类型 %s", renderName(s.Name))
	if s.Flags != 0 {
		fmt.Fprintf(&b, ", 标志=%d", s.Flags)
	}
	if s.Comment != "" {
		fmt.Fprintf(&b, ", 备注=%s", quoteText(s.Comment))
	}
	b.WriteString("\n")
	for _, m := range s.Members {
		b.WriteString(renderVarLine("成员", "    ", m, nm) + "\n")
	}
	return b.String()
}

type structText struct {
	Name    string
	Flags   int32
	Comment string
	Members []*varText
}

func parseStructText(text string) (*structText, error) {
	st := &structText{}
	found := false
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		if strings.HasPrefix(t, ".数据类型") {
			fields := splitFields(strings.TrimSpace(t[len(".数据类型"):]))
			if len(fields) == 0 {
				continue
			}
			st.Name, _ = unquoteLoose(fields[0])
			for _, opt := range fields[1:] {
				switch {
				case strings.HasPrefix(opt, "标志="):
					st.Flags = int32(atoiS(opt[len("标志="):]))
				case strings.HasPrefix(opt, "备注="):
					if s, err := unquoteText(opt[len("备注="):]); err == nil {
						st.Comment = s
					}
				}
			}
			found = true
			continue
		}
		if v, ok := parseVarLine(t, "成员"); ok {
			st.Members = append(st.Members, v)
		}
	}
	if !found {
		return nil, fmt.Errorf("缺少 .数据类型 行")
	}
	return st, nil
}

func renderDll(d *DllDeclareInfo, nm *NameMap) string {
	var b strings.Builder
	fmt.Fprintf(&b, ".DLL命令 %s, %s, %s, %s", renderName(d.Name), nm.dataTypeName(d.ReturnDataType), quoteText(d.LibraryName), quoteText(d.EntryPoint))
	if d.Flags != 0 {
		fmt.Fprintf(&b, ", 标志=%d", d.Flags)
	}
	if d.Comment != "" {
		fmt.Fprintf(&b, ", 备注=%s", quoteText(d.Comment))
	}
	b.WriteString("\n")
	for _, p := range d.Parameters {
		b.WriteString(renderVarLine("参数", "    ", p, nm) + "\n")
	}
	return b.String()
}

type dllText struct {
	Name      string
	Return    string
	Library   string
	Entry     string
	Flags     int32
	Comment   string
	Params    []*varText
}

func parseDllText(text string) (*dllText, error) {
	dt := &dllText{}
	found := false
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		if strings.HasPrefix(t, ".DLL命令") {
			fields := splitFields(strings.TrimSpace(t[len(".DLL命令"):]))
			if len(fields) < 1 {
				continue
			}
			dt.Name, _ = unquoteLoose(fields[0])
			if len(fields) > 1 {
				dt.Return = fields[1]
			}
			if len(fields) > 2 {
				dt.Library, _ = unquoteLoose(fields[2])
			}
			if len(fields) > 3 {
				dt.Entry, _ = unquoteLoose(fields[3])
			}
			for _, opt := range tailFrom(fields, 4) {
				switch {
				case strings.HasPrefix(opt, "标志="):
					dt.Flags = int32(atoiS(opt[len("标志="):]))
				case strings.HasPrefix(opt, "备注="):
					if s, err := unquoteText(opt[len("备注="):]); err == nil {
						dt.Comment = s
					}
				}
			}
			found = true
			continue
		}
		if v, ok := parseVarLine(t, "参数"); ok {
			dt.Params = append(dt.Params, v)
		}
	}
	if !found {
		return nil, fmt.Errorf("缺少 .DLL命令 行")
	}
	return dt, nil
}

// unquoteLoose 解析可能带引号的字段（没有引号就原样返回）。
func unquoteLoose(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "\"") {
		return unquoteText(s)
	}
	return s, nil
}

func renderClassInfo(c *ClassInfo, vars []*VariableInfo, fileNames []string, nm *NameMap) string {
	var b strings.Builder
	fmt.Fprintf(&b, "' 程序集 %s\n", c.Name)
	fmt.Fprintf(&b, ".程序集 %s", renderName(c.Name))
	if c.BaseClass != 0 {
		fmt.Fprintf(&b, ", 基类=%d", c.BaseClass)
	}
	if c.Form != 0 {
		fmt.Fprintf(&b, ", 窗口=%d", c.Form)
	}
	if c.Comment != "" {
		fmt.Fprintf(&b, ", 备注=%s", quoteText(c.Comment))
	}
	b.WriteString("\n")
	for _, v := range vars {
		b.WriteString(renderVarLine("程序集变量", "", v, nm) + "\n")
	}
	if len(fileNames) > 0 {
		b.WriteString("\n' 子程序文件（顺序即定义顺序）\n")
		for _, fn := range fileNames {
			fmt.Fprintf(&b, "' %s\n", fn)
		}
	}
	return b.String()
}

type classText struct {
	Name    string
	Base    int32
	Form    int32
	Comment string
	Vars    []*varText
}

func parseClassText(text string) (*classText, error) {
	ct := &classText{}
	found := false
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "'") {
			continue
		}
		if strings.HasPrefix(t, ".程序集 ") || t == ".程序集" {
			fields := splitFields(strings.TrimSpace(t[len(".程序集"):]))
			if len(fields) == 0 {
				continue
			}
			ct.Name, _ = unquoteLoose(fields[0])
			for _, opt := range fields[1:] {
				switch {
				case strings.HasPrefix(opt, "基类="):
					ct.Base = int32(atoiS(strings.TrimSpace(opt[len("基类="):])))
				case strings.HasPrefix(opt, "窗口="):
					ct.Form = int32(atoiS(strings.TrimSpace(opt[len("窗口="):])))
				case strings.HasPrefix(opt, "备注="):
					if s, err := unquoteText(opt[len("备注="):]); err == nil {
						ct.Comment = s
					}
				}
			}
			found = true
			continue
		}
		if v, ok := parseVarLine(t, "程序集变量"); ok {
			ct.Vars = append(ct.Vars, v)
		}
	}
	if !found {
		return nil, fmt.Errorf("缺少 .程序集 行")
	}
	return ct, nil
}

// ---------- 子程序文本 ----------

func renderMethod(m *MethodInfo, nm *NameMap, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%d\n", dxIDPrefix, m.ID)
	if m.Comment != "" {
		fmt.Fprintf(&b, "' 备注: %s\n", quoteText(m.Comment))
	}
	fmt.Fprintf(&b, ".子程序 %s", renderName(m.Name))
	if ret := nm.dataTypeName(m.ReturnDataType); ret != "" {
		fmt.Fprintf(&b, ", %s", ret)
	}
	if m.Flags == 0x8 {
		b.WriteString(", 公开")
	} else if m.Flags != 0 {
		fmt.Fprintf(&b, ", 标志=%d", m.Flags)
	}
	b.WriteString("\n")
	for _, p := range m.Parameters {
		b.WriteString(renderVarLine("参数", "    ", p, nm) + "\n")
	}
	for _, v := range m.Variables {
		b.WriteString(renderVarLine("局部变量", "    ", v, nm) + "\n")
	}
	b.WriteString(dxCodeMarker + "\n")
	b.WriteString(body)
	return b.String()
}

// methodHead 是子程序 txt 头部解析结果。
type methodHead struct {
	ID      int32
	Name    string
	Ret     string
	Public  bool
	Flags   int32
	HasFlag bool
	Comment string
	Params  []*varText
	Locals  []*varText
	Body    string
}

func parseMethodFile(text string) (*methodHead, error) {
	mh := &methodHead{}
	lines := strings.Split(text, "\n")
	codeIdx := -1
	for i, ln := range lines {
		if strings.Contains(ln, dxCodeMarker) {
			codeIdx = i
			break
		}
	}
	head := lines
	if codeIdx >= 0 {
		head = lines[:codeIdx]
		mh.Body = strings.Join(lines[codeIdx+1:], "\n")
	}
	seen := false
	hasID := false
	for _, ln := range head {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, dxIDPrefix) {
			mh.ID = int32(atoiS(strings.TrimSpace(t[len(dxIDPrefix):])))
			hasID = true
			continue
		}
		if strings.HasPrefix(t, "' 备注:") {
			if v, err := unquoteText(strings.TrimSpace(t[len("' 备注:"):])); err == nil {
				mh.Comment = v
			} else {
				mh.Comment = strings.TrimSpace(t[len("' 备注:"):])
			}
			continue
		}
		if strings.HasPrefix(t, "'") {
			continue
		}
		if strings.HasPrefix(t, ".子程序") {
			fields := splitFields(strings.TrimSpace(t[len(".子程序"):]))
			if len(fields) == 0 {
				return nil, fmt.Errorf("子程序名为空")
			}
			mh.Name, _ = unquoteLoose(fields[0])
			for _, opt := range fields[1:] {
				switch {
				case opt == "公开":
					mh.Public = true
				case strings.HasPrefix(opt, "标志="):
					mh.Flags = int32(atoiS(strings.TrimSpace(opt[len("标志="):])))
					mh.HasFlag = true
				default:
					mh.Ret = opt
				}
			}
			seen = true
			continue
		}
		if v, ok := parseVarLine(t, "参数"); ok {
			mh.Params = append(mh.Params, v)
			continue
		}
		if v, ok := parseVarLine(t, "局部变量"); ok {
			mh.Locals = append(mh.Locals, v)
		}
	}
	if !seen {
		return nil, fmt.Errorf("缺少 .子程序 行")
	}
	if !hasID {
		return nil, fmt.Errorf("缺少第一行「%sN」；这行是子程序的定位标记，删掉就不知道这是哪个子程序了，请恢复",
			dxIDPrefix)
	}
	return mh, nil
}

// ---------- 导出 ----------

// dirExport 把工程拆成文本源码包写到 sink。
func dirExport(f *EFile, sink dirSink) (int, error) {
	nm := NewNameMap(f)
	files := 0
	write := func(rel, content string) error {
		if err := sink.put(rel, []byte(content)); err != nil {
			return err
		}
		files++
		return nil
	}

	proj := dxProjDoc{}
	var cm *dxCodeMeta
	var rm *dxResMeta
	for _, s := range f.Sections {
		m := dxSectionMeta{Name: s.Name, Key: s.Key, Opt: s.IsOptional, Kind: "raw", Raw: s.Raw}
		if s.Extra != nil {
			m.RawName = s.Extra.RawName
		}
		switch s.Key {
		case SecSystemInfo:
			m.Kind, m.Raw = "system", nil
		case SecCode:
			m.Kind, m.Raw = "code", nil
		case SecResource:
			m.Kind, m.Raw = "resource", nil
		}
		proj.Sections = append(proj.Sections, m)
	}
	if f.SystemInfo != nil {
		proj.System = dxSysMeta{U1: f.SystemInfo.Unknown1, U2: f.SystemInfo.Unknown2, Tail: f.SystemInfo.Tail}
	}

	var bulk []dirFile
	var auxList []*methodAux

	// ---- 程序集 / 子程序 ----
	if f.Code != nil {
		cs := f.Code
		cm = &dxCodeMeta{AllocID: cs.AllocatedIDNum, Flag: cs.Flag, FlagX: cs.FlagExtra,
			Main: cs.MainMethod, Icon: cs.IconData, Debug: cs.DebugParams, Tail: cs.Tail}
		for _, l := range cs.Libraries {
			cm.LibMin = append(cm.LibMin, dxLibMin{Cmd: l.MinRequiredCmd, Type: l.MinRequiredType, Const: l.MinRequiredConst})
		}
		methodByID := map[int32]*MethodInfo{}
		for _, m := range cs.Methods {
			methodByID[m.ID] = m
			mm := dxMethodMeta{ID: m.ID, Mem: m.MemoryAddr, Class: m.Class}
			for _, p := range m.Parameters {
				mm.ParamID = append(mm.ParamID, p.ID)
				mm.ParamT = append(mm.ParamT, p.Tail)
			}
			for _, v := range m.Variables {
				mm.LocalID = append(mm.LocalID, v.ID)
				mm.LocalT = append(mm.LocalT, v.Tail)
			}
			cm.Methods = append(cm.Methods, mm)
		}
		for _, v := range cs.GlobalVars {
			cm.Globals = append(cm.Globals, dxVarMeta{ID: v.ID, Tail: v.Tail})
		}
		for _, s := range cs.Structs {
			sm := dxStructMeta{ID: s.ID, Mem: s.MemoryAddr}
			for _, v := range s.Members {
				sm.MemIDs = append(sm.MemIDs, v.ID)
				sm.MemTail = append(sm.MemTail, v.Tail)
			}
			cm.Structs = append(cm.Structs, sm)
		}
		for _, d := range cs.DllDeclares {
			dm := dxDllMeta{ID: d.ID, Mem: d.MemoryAddr}
			for _, p := range d.Parameters {
				dm.ParamID = append(dm.ParamID, p.ID)
				dm.ParamT = append(dm.ParamT, p.Tail)
			}
			cm.Dlls = append(cm.Dlls, dm)
		}

		methodsByClass := map[int32][]*MethodInfo{}
		for _, c := range cs.Classes {
			for _, mid := range c.Methods {
				if m, ok := methodByID[mid]; ok {
					methodsByClass[c.ID] = append(methodsByClass[c.ID], m)
				}
			}
		}
		assigned := map[int32]bool{}
		for _, ms := range methodsByClass {
			for _, m := range ms {
				assigned[m.ID] = true
			}
		}
		var orphan []*MethodInfo
		for _, m := range cs.Methods {
			if !assigned[m.ID] {
				orphan = append(orphan, m)
			}
		}

		// 与 dir2code 的重建走同一条解析路径（ParseStmtText），
		// 这样「导出时的判定」与「反写时的结果」必然一致：
		// 表达式字节流对不上就判为无法用文本表达，辅助表对不上就记进 辅助流.json。
		env := buildTextEnv(f)
		writeClass := func(dirName, className string, c *ClassInfo, methods []*MethodInfo) error {
			classDir := filepath.Join(dxClassDir, dirName)
			var names []string
			for mi, m := range methods {
				fn := fmt.Sprintf("%05d_%s.txt", mi+1, safeName(m.Name))
				body, code2, unparsed := methodBodyText(m, nm)
				if !unparsed {
					env.CurMethod, env.CurClass = m.ID, m.Class
					if stmts2, perr := ParseStmtText(body, env); perr != nil {
						unparsed = true
					} else if c3, aerr := AssembleCode(stmts2); aerr != nil {
						unparsed = true
					} else if !bytesEqual(c3.ExpressionData, m.Code.ExpressionData) {
						unparsed = true
					} else {
						code2 = c3
					}
				}
				if !unparsed && !auxEqual(code2, m.Code) {
					auxList = append(auxList, newMethodAux(m, code2))
				}
				txt := renderMethod(m, nm, body)
				if unparsed {
					// 文本无法逐字节表达：代码留在 _结构/程序.json，
					// 记下 txt 的 CRC —— 用户没改这个 txt 时按原件写回（逐字节一致），
					// 改了就以文本重新汇编（改动生效）。
					for i := range cm.Methods {
						if cm.Methods[i].ID == m.ID {
							cm.Methods[i].Code = &dxCode{
								Line: m.Code.LineOffset, Blk: m.Code.BlockOffset,
								MRef: m.Code.MethodRef, VRef: m.Code.VariableRef,
								CRef: m.Code.ConstantRef, Expr: m.Code.ExpressionData,
							}
							cm.Methods[i].Unparse = true
							cm.Methods[i].TextCRC = exprCRC([]byte(txt))
						}
					}
				}
				bulk = append(bulk, dirFile{filepath.Join(classDir, fn), txt})
				names = append(names, fn)
			}
			var vars []*VariableInfo
			info := ""
			if c != nil {
				vars = c.Variables
				info = renderClassInfo(c, vars, names, nm)
			} else {
				var b strings.Builder
				fmt.Fprintf(&b, "' %s\n.程序集 %s\n\n' 子程序文件（顺序即定义顺序）\n", className, className)
				for _, fn := range names {
					fmt.Fprintf(&b, "' %s\n", fn)
				}
				info = b.String()
			}
			bulk = append(bulk, dirFile{filepath.Join(classDir, "_程序集信息.txt"), info})
			return nil
		}

		for ci, c := range cs.Classes {
			cmm := dxClassMeta{ID: c.ID, Mem: c.MemoryAddr, Form: c.Form, Base: c.BaseClass, Methods: c.Methods}
			for _, v := range c.Variables {
				cmm.VarIDs = append(cmm.VarIDs, v.ID)
				cmm.VarTail = append(cmm.VarTail, v.Tail)
			}
			cm.Classes = append(cm.Classes, cmm)
			dirName := fmt.Sprintf("%05d_%s", ci+1, safeName(c.Name))
			if err := writeClass(dirName, c.Name, c, methodsByClass[c.ID]); err != nil {
				return files, err
			}
		}
		if len(orphan) > 0 {
			if err := writeClass("000_独立子程序", "独立子程序", nil, orphan); err != nil {
				return files, err
			}
		}

	}

	// ---- 常量 / 窗口 ----
	if f.Resources != nil {
		rm = &dxResMeta{Tail: f.Resources.Tail}
		constText, bins := renderConstants(f)
		for _, b := range bins {
			if err := sink.putBin(b.rel, b.raw); err != nil {
				return files, err
			}
			files++
		}
		for _, c := range f.Resources.Constants {
			cmc := dxConstMeta{ID: c.ID, Tail: c.Tail, ValueSize: c.ValueSize}
			if c.ValueKind == "resource" {
				name := safeName(c.Name)
				if name == "" || name == "_" {
					name = fmt.Sprintf("常量_%d", c.ID)
				}
				cmc.File = name
			}
			rm.Consts = append(rm.Consts, cmc)
		}
		if err := write(dxConstFile, constText); err != nil {
			return files, err
		}
		for i, w := range f.Resources.Forms {
			fm := dxFormMeta{ID: w.ID, Mem: w.MemoryAddr, Unknown: w.UnknownBeforeCls, Class: w.Class}
			for _, e := range w.Elements {
				if e == nil {
					continue
				}
				fm.Elems = append(fm.Elems, dxElemMeta{ID: e.ID, Body: e.RawBody})
			}
			rm.Forms = append(rm.Forms, fm)
			rel := filepath.Join(dxFormDir, fmt.Sprintf("%05d_%s.txt", i+1, safeName(w.Name)))
			bulk = append(bulk, dirFile{rel, renderForm(i, w)})
		}
		if len(f.Resources.Forms) > 0 {
			// 常量表放在常量资源之前已写；这里只补资源段元数据
		}

	}

	// ---- 全局变量 ----
	if f.Code != nil && len(f.Code.GlobalVars) > 0 {
		var b strings.Builder
		b.WriteString("' 全局变量（可编辑）\n")
		for _, v := range f.Code.GlobalVars {
			b.WriteString(renderVarLine("全局变量", "", v, nm) + "\n")
		}
		if err := write(dxGlobals, b.String()); err != nil {
			return files, err
		}
	}

	// ---- 数据类型 ----
	if f.Code != nil {
		for i, s := range f.Code.Structs {
			rel := filepath.Join(dxTypeDir, fmt.Sprintf("%05d_%s.txt", i+1, safeName(s.Name)))
			bulk = append(bulk, dirFile{rel, renderStruct(s, nm)})
		}
		for i, d := range f.Code.DllDeclares {
			rel := filepath.Join(dxDllDir, fmt.Sprintf("%05d_%s.txt", i+1, safeName(d.Name)))
			bulk = append(bulk, dirFile{rel, renderDll(d, nm)})
		}
	}

	// ---- 工程信息 / 清单 ----
	if err := write(dxInfoFile, renderInfo(f)); err != nil {
		return files, err
	}
	if err := write(dxMetaDir+"/"+dxProjJSON, mustJSON(proj)); err != nil {
		return files, err
	}
	if cm != nil {
		if err := write(dxMetaDir+"/"+dxCodeJSON, mustJSON(cm)); err != nil {
			return files, err
		}
	}
	if rm != nil {
		if err := write(dxMetaDir+"/"+dxResJSON, mustJSON(rm)); err != nil {
			return files, err
		}
	}
	if len(auxList) > 0 {
		if err := write(dxMetaDir+"/"+dirAuxFile, mustJSON(auxDoc{
			Note:    "辅助引用表：仅代码未改动时沿用原件，改了代码自动按语句重新生成",
			Methods: auxList,
		})); err != nil {
			return files, err
		}
	}
	if err := write(dxManifest, renderManifest(f)); err != nil {
		return files, err
	}

	if err := sink.putMany(bulk); err != nil {
		return files, err
	}
	files += len(bulk)
	return files, nil
}

func mustJSON(v interface{}) string {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func renderManifest(f *EFile) string {
	var b strings.Builder
	b.WriteString("e2txt 目录模式源码包\n\n")
	b.WriteString("【可以改，改了反写就生效】\n")
	b.WriteString("  工程信息.txt                易语言版本 / 格式版本 / 支持库\n")
	b.WriteString("  常量.txt                    常量的 名称 / 类型 / 值 / 备注\n")
	b.WriteString("  常量资源/<常量名>            图片、声音等资源（原样字节，直接替换文件）\n")
	b.WriteString("  窗口/NNN_名.txt             窗口与控件的 名称 / 备注 / 左边 顶边 宽度 高度\n")
	b.WriteString("  数据类型/NNN_名.txt         数据类型及其成员（名称 / 类型 / 数组 / 标志 / 备注）\n")
	b.WriteString("  DLL命令/NNN_名.txt          DLL 命令（名称 / 返回类型 / 库 / 入口 / 参数）\n")
	b.WriteString("  全局变量.txt                全局变量的 名称 / 类型 / 备注\n")
	b.WriteString("  程序集/NNN_名/_程序集信息.txt   程序集本身与程序集变量\n")
	b.WriteString("  程序集/NNN_名/NNNN_名.txt       子程序：头部声明 + 代码（子程序可以增删）\n\n")
	b.WriteString("【不支持在这里增删】\n")
	b.WriteString("  窗口、控件、常量、数据类型、DLL 命令、全局变量、程序集变量都与原有数据一一对应，\n")
	b.WriteString("  数量对不上会直接报错（不会悄悄写坏文件）。增删这些请用易语言 IDE。\n")
	b.WriteString("  子程序例外：每个 txt 第一行带自己的 ID，删掉这个文件就是删掉子程序\n")
	b.WriteString("  （记得同步改掉调用它的地方）。\n\n")
	b.WriteString("【_结构/ 是机器数据，内容与 txt 不重复，一般不用动】\n")
	b.WriteString("  工程.json    段表与系统信息\n")
	b.WriteString("  程序.json    程序集 / 子程序 / 变量 / 数据类型 / DLL 的 ID 与未知字节\n")
	b.WriteString("  资源.json    常量与控件的原始载荷（名称、备注、坐标以 txt 为准，这里只是底板）\n")
	b.WriteString("  辅助流.json  未改动子程序的辅助引用表（保证未改动时逐字节一致）\n\n")
	b.WriteString("子程序代码里会出现几种由字节码直接还原的写法（可改参数，但请保持格式）：\n")
	b.WriteString("  __调用目标(对象, 命令号, 参数...)   支持库命令（未载入库表时用命令号表示）\n")
	b.WriteString("  __库常量(库序号, 常量号)            支持库常量\n")
	b.WriteString("  __变量(ID).__成员(...)              数组 / 类成员访问\n")
	b.WriteString("  __空命令(N, M, F)                   带标志位的空语句（很少见，原样保留就行）\n\n")
	b.WriteString("极少数子程序的原始字节还带文本表达不了的细节（例如行尾注释标志位）：\n")
	b.WriteString("这类文件没改过就按原件原样写回，改了则以文本内容为准重新生成。\n\n")
	b.WriteString("反写：e2txt-go -mode dir2e <目录> <输出.e>\n\n")
	if f.SystemInfo != nil {
		fmt.Fprintf(&b, "易语言版本: %d.%d    格式版本: %d.%d\n",
			f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor,
			f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor)
	}
	if f.Code != nil {
		fmt.Fprintf(&b, "支持库: %d  程序集: %d  子程序: %d  全局变量: %d  数据类型: %d  DLL命令: %d\n",
			len(f.Code.Libraries), len(f.Code.Classes), len(f.Code.Methods),
			len(f.Code.GlobalVars), len(f.Code.Structs), len(f.Code.DllDeclares))
	}
	if f.Resources != nil {
		fmt.Fprintf(&b, "常量: %d  窗口: %d\n", len(f.Resources.Constants), len(f.Resources.Forms))
	}
	return b.String()
}

// methodBodyText 生成子程序代码段文本；第二个返回值为 true 表示文本无法表达该代码。
func methodBodyText(m *MethodInfo, nm *NameMap) (string, MethodCodeData, bool) {
	nm.SetScope(m)
	stmts, err := ParseStatementBlock(m.Code.ExpressionData, Decoder(gbk.Decode))
	if err != nil {
		return "    " + dirUnparsedMarker + "\n", MethodCodeData{}, true
	}
	var b strings.Builder
	writeStmts(&b, stmts, 1, nm)
	code2, aerr := AssembleCode(stmts)
	if aerr != nil || !bytesEqual(code2.ExpressionData, m.Code.ExpressionData) {
		return "    " + dirUnparsedMarker + "\n", MethodCodeData{}, true
	}
	return b.String(), code2, false
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sortFiles(list []string) { sort.Strings(list) }

// tailFrom 安全取 fields[n:]（n 越界时返回空）。
func tailFrom(fields []string, n int) []string {
	if n >= len(fields) {
		return nil
	}
	return fields[n:]
}
