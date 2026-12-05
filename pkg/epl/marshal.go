package epl

import (
	"fmt"
	"sort"
)

// 本文件是 document.go 的逆过程：把结构化模型重新编码为段数据字节。
// 这是「从源码重建 .e」的基础 —— 不依赖任何原始文件副本。

// ---------- 基础写入 ----------

func writeBytesPref(w *Writer, b []byte) { w.WriteBytesWithLengthPrefix(b) }

func writeInt32sPref(w *Writer, v []int32) {
	w.WriteInt32(int32(len(v) * 4))
	for _, x := range v {
		w.WriteInt32(x)
	}
}

func writeInt16sPref(w *Writer, v []int16) {
	w.WriteInt32(int32(len(v) * 2))
	for _, x := range v {
		w.WriteInt16(x)
	}
}

// writeStringsList 对应 ReadStringsAsList 的逆过程（u16 计数；>=0xFFFF 用 0xFFFF+i32）。
func writeStringsList(w *Writer, list []string) {
	if len(list) >= 0xFFFF {
		w.WriteUInt16(0xFFFF)
		w.WriteInt32(int32(len(list)))
	} else {
		w.WriteUInt16(uint16(len(list)))
	}
	for _, s := range list {
		b, _ := gbkEncode(s)
		w.WriteInt32(int32(len(b)))
		w.WriteBytes(b)
	}
}

func writeCStr(w *Writer, s string) {
	b, _ := gbkEncode(s)
	w.WriteBytes(b)
	w.WriteByte(0)
}

// ---------- 变量块（WithIDAndOffset） ----------

// marshalVarBlock 写出 ReadBlocksWithIDAndOffset 结构：
// i32 count; i32 size; i32[count] ids; i32[count] offsets; payloads
// payload 每项：i32 length; body
func marshalVarBlock(vars []*VariableInfo) []byte {
	bodies := make([][]byte, len(vars))
	for i, v := range vars {
		bw := NewWriter()
		bw.WriteInt32(v.DataType)
		bw.WriteInt16(v.Flags)
		if len(v.UBound) > 255 {
			bw.WriteByte(255)
		} else {
			bw.WriteByte(byte(len(v.UBound)))
		}
		for _, u := range v.UBound {
			bw.WriteInt32(u)
		}
		writeCStr(bw, v.Name)
		writeCStr(bw, v.Comment)
		if len(v.Tail) > 0 {
			bw.WriteBytes(v.Tail)
		}
		body := bw.Bytes()
		ew := NewWriter()
		ew.WriteInt32(int32(len(body)))
		ew.WriteBytes(body)
		bodies[i] = ew.Bytes()
	}
	return marshalIDOffsetBlock(vars, bodies, func(i int) int32 { return vars[i].ID })
}

// marshalIDOffsetBlock 通用：ids + offsets + payload(含自身长度前缀)
func marshalIDOffsetBlock(items interface{}, bodies [][]byte, idOf func(i int) int32) []byte {
	n := len(bodies)
	payload := 0
	for _, b := range bodies {
		payload += len(b)
	}
	w := NewWriter()
	w.WriteInt32(int32(n))
	w.WriteInt32(int32(n*8 + payload)) // size：ids+offsets+payload，从 size 字段之后起算
	ids := make([]int32, n)
	for i := 0; i < n; i++ {
		ids[i] = idOf(i)
		w.WriteInt32(ids[i])
	}
	off := 0
	for _, b := range bodies {
		w.WriteInt32(int32(off))
		off += len(b)
	}
	for _, b := range bodies {
		w.WriteBytes(b)
	}
	return w.Bytes()
}

// ---------- 代码段 ----------

// MarshalCode 重新编码程序段。
func MarshalCode(cs *CodeSection) []byte {
	w := NewWriter()
	w.WriteInt32(cs.AllocatedIDNum)
	w.WriteInt32(51113791)

	minCmds := make([]int32, len(cs.Libraries))
	minTypes := make([]int16, len(cs.Libraries))
	minConsts := make([]int16, len(cs.Libraries))
	for i, l := range cs.Libraries {
		minCmds[i] = l.MinRequiredCmd
		minTypes[i] = l.MinRequiredType
		minConsts[i] = l.MinRequiredConst
	}
	writeInt32sPref(w, minCmds)
	writeInt16sPref(w, minTypes)
	writeInt16sPref(w, minConsts)

	lines := make([]string, len(cs.Libraries))
	for i, l := range cs.Libraries {
		lines[i] = libRefLine(l)
	}
	writeStringsList(w, lines)

	w.WriteInt32(cs.Flag)
	w.WriteInt32(cs.MainMethod)
	if cs.Flag&1 != 0 {
		extra := cs.FlagExtra
		if len(extra) != 16 {
			extra = make([]byte, 16)
			copy(extra, cs.FlagExtra)
		}
		w.WriteBytes(extra)
	}
	writeBytesPref(w, cs.IconData)
	{
		b, _ := gbkEncode(cs.DebugParams)
		w.WriteInt32(int32(len(b)))
		w.WriteBytes(b)
	}

	// 类
	w.WriteBytes(marshalClasses(cs.Classes))
	// 方法
	w.WriteBytes(marshalMethods(cs.Methods))
	// 全局变量
	w.WriteBytes(marshalVarBlock(cs.GlobalVars))
	// 结构体
	w.WriteBytes(marshalStructs(cs.Structs))
	// DLL 命令
	w.WriteBytes(marshalDlls(cs.DllDeclares))
	w.WriteBytes(cs.Tail)
	return w.Bytes()
}

func libRefLine(l *LibraryRef) string {
	if l.Raw != "" {
		return l.Raw
	}
	return fmt.Sprintf("%s\r%s\r%d\r%d\r%s", l.FileName, l.GuidString, l.VersionMajor, l.VersionMinor, l.Name)
}

// marshalIDMemBlock 写出 ReadBlocksWithIDAndMemAddr 结构：
// i32 headerSize(=count*8); i32[count] ids; i32[count] addrs; payloads
func marshalIDMemBlock(ids, addrs []int32, bodies [][]byte) []byte {
	w := NewWriter()
	w.WriteInt32(int32(len(ids) * 8))
	for _, id := range ids {
		w.WriteInt32(id)
	}
	for _, a := range addrs {
		w.WriteInt32(a)
	}
	for _, b := range bodies {
		w.WriteBytes(b)
	}
	return w.Bytes()
}

func marshalClasses(list []*ClassInfo) []byte {
	ids := make([]int32, len(list))
	addrs := make([]int32, len(list))
	bodies := make([][]byte, len(list))
	for i, c := range list {
		ids[i], addrs[i] = c.ID, c.MemoryAddr
		bw := NewWriter()
		bw.WriteInt32(c.Form)
		bw.WriteInt32(c.BaseClass)
		writeStrPref(bw, c.Name)
		writeStrPref(bw, c.Comment)
		bw.WriteInt32(int32(len(c.Methods) * 4))
		for _, m := range c.Methods {
			bw.WriteInt32(m)
		}
		bw.WriteBytes(marshalVarBlock(c.Variables))
		bodies[i] = bw.Bytes()
	}
	return marshalIDMemBlock(ids, addrs, bodies)
}

func writeStrPref(w *Writer, s string) {
	b, _ := gbkEncode(s)
	w.WriteInt32(int32(len(b)))
	w.WriteBytes(b)
}

func marshalMethods(list []*MethodInfo) []byte {
	ids := make([]int32, len(list))
	addrs := make([]int32, len(list))
	bodies := make([][]byte, len(list))
	for i, m := range list {
		ids[i], addrs[i] = m.ID, m.MemoryAddr
		bw := NewWriter()
		bw.WriteInt32(m.Class)
		bw.WriteInt32(m.Flags)
		bw.WriteInt32(m.ReturnDataType)
		writeStrPref(bw, m.Name)
		writeStrPref(bw, m.Comment)
		bw.WriteBytes(marshalVarBlock(m.Variables))
		bw.WriteBytes(marshalVarBlock(m.Parameters))
		writeBytesPref(bw, m.Code.LineOffset)
		writeBytesPref(bw, m.Code.BlockOffset)
		writeBytesPref(bw, m.Code.MethodRef)
		writeBytesPref(bw, m.Code.VariableRef)
		writeBytesPref(bw, m.Code.ConstantRef)
		writeBytesPref(bw, m.Code.ExpressionData)
		bodies[i] = bw.Bytes()
	}
	return marshalIDMemBlock(ids, addrs, bodies)
}

func marshalStructs(list []*StructInfo) []byte {
	ids := make([]int32, len(list))
	addrs := make([]int32, len(list))
	bodies := make([][]byte, len(list))
	for i, s := range list {
		ids[i], addrs[i] = s.ID, s.MemoryAddr
		bw := NewWriter()
		bw.WriteInt32(s.Flags)
		writeStrPref(bw, s.Name)
		writeStrPref(bw, s.Comment)
		bw.WriteBytes(marshalVarBlock(s.Members))
		bodies[i] = bw.Bytes()
	}
	return marshalIDMemBlock(ids, addrs, bodies)
}

func marshalDlls(list []*DllDeclareInfo) []byte {
	ids := make([]int32, len(list))
	addrs := make([]int32, len(list))
	bodies := make([][]byte, len(list))
	for i, d := range list {
		ids[i], addrs[i] = d.ID, d.MemoryAddr
		bw := NewWriter()
		bw.WriteInt32(d.Flags)
		bw.WriteInt32(d.ReturnDataType)
		writeStrPref(bw, d.Name)
		writeStrPref(bw, d.Comment)
		writeStrPref(bw, d.LibraryName)
		writeStrPref(bw, d.EntryPoint)
		bw.WriteBytes(marshalVarBlock(d.Parameters))
		bodies[i] = bw.Bytes()
	}
	return marshalIDMemBlock(ids, addrs, bodies)
}

// ---------- 资源段 ----------

// MarshalResource 重新编码程序资源段（窗口 + 常量）。
func MarshalResource(rs *ResourceSection) []byte {
	w := NewWriter()
	w.WriteBytes(marshalForms(rs.Forms))
	w.WriteBytes(marshalConstants(rs.Constants))
	w.WriteBytes(rs.Tail)
	return w.Bytes()
}

func marshalForms(list []*FormInfo) []byte {
	ids := make([]int32, len(list))
	addrs := make([]int32, len(list))
	bodies := make([][]byte, len(list))
	for i, f := range list {
		ids[i], addrs[i] = f.ID, f.MemoryAddr
		bw := NewWriter()
		bw.WriteInt32(f.UnknownBeforeCls)
		bw.WriteInt32(f.Class)
		writeStrPref(bw, f.Name)
		writeStrPref(bw, f.Comment)
		bw.WriteBytes(marshalFormElements(f.Elements))
		bodies[i] = bw.Bytes()
	}
	return marshalIDMemBlock(ids, addrs, bodies)
}

func marshalFormElements(list []*FormElement) []byte {
	bodies := make([][]byte, len(list))
	for i, e := range list {
		body := e.RawBody
		if body == nil {
			bw := NewWriter()
			bw.WriteInt32(e.DataType)
			bw.WriteBytes(e.RawDetail)
			body = bw.Bytes()
		}
		ew := NewWriter()
		ew.WriteInt32(int32(len(body)))
		ew.WriteBytes(body)
		bodies[i] = ew.Bytes()
	}
	return marshalIDOffsetBlock(list, bodies, func(i int) int32 { return list[i].ID })
}

func marshalConstants(list []*ConstantInfo) []byte {
	bodies := make([][]byte, len(list))
	for i, c := range list {
		bw := NewWriter()
		bw.WriteInt16(c.Flags)
		writeCStr(bw, c.Name)
		writeCStr(bw, c.Comment)
		switch c.ValueKind {
		case "null":
			bw.WriteByte(22)
		case "number":
			bw.WriteByte(23)
			bw.WriteUInt64(float64bits(asFloat(c.Value)))
		case "bool":
			bw.WriteByte(24)
			v, _ := c.Value.(bool)
			if c.ValueSize == 2 {
				if v {
					bw.WriteInt16(-1)
				} else {
					bw.WriteInt16(0)
				}
			} else if v {
				bw.WriteInt32(-1)
			} else {
				bw.WriteInt32(0)
			}
		case "date":
			bw.WriteByte(25)
			bw.WriteUInt64(float64bits(asFloat(c.Value)))
		case "string":
			bw.WriteByte(26)
			s, _ := c.Value.(string)
			b, _ := gbkEncode(s)
			bw.WriteInt32(int32(len(b) + 1))
			bw.WriteBytes(b)
			bw.WriteByte(0)
		case "resource":
			b, _ := c.Value.([]byte)
			bw.WriteBytesWithLengthPrefix(b)
		}
		if len(c.Tail) > 0 {
			bw.WriteBytes(c.Tail)
		}
		body := bw.Bytes()
		ew := NewWriter()
		ew.WriteInt32(int32(len(body)))
		ew.WriteBytes(body)
		bodies[i] = ew.Bytes()
	}
	return marshalIDOffsetBlock(list, bodies, func(i int) int32 { return list[i].ID })
}

func asFloat(v interface{}) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

// ---------- 系统信息段 ----------

// MarshalSystemInfo 重新编码系统信息段。
func MarshalSystemInfo(si *SystemInfo) []byte {
	w := NewWriter()
	w.WriteInt16(si.ESystemVersion.Major)
	w.WriteInt16(si.ESystemVersion.Minor)
	w.WriteInt32(si.Unknown1)
	w.WriteInt32(si.Language)
	w.WriteInt16(si.EProjectFormatVer.Major)
	w.WriteInt16(si.EProjectFormatVer.Minor)
	w.WriteInt32(si.FileType)
	w.WriteInt32(si.Unknown2)
	w.WriteInt32(si.ProjectType)
	w.WriteBytes(si.Tail)
	return w.Bytes()
}

// MarshalDocument 从模型重新编码整份 .e。
// 可编辑段（系统信息/程序/资源）由模型重新生成，其余段原样保留。
func MarshalDocument(f *EFile) ([]byte, error) {
	if len(f.Sections) == 0 {
		return nil, fmt.Errorf("没有可写出的段")
	}
	for _, s := range f.Sections {
		switch s.Key {
		case SecSystemInfo:
			if s.SysInfo != nil {
				s.Raw = MarshalSystemInfo(s.SysInfo)
			}
		case SecCode:
			if s.Code != nil {
				s.Raw = MarshalCode(s.Code)
			}
		case SecResource:
			if s.Res != nil {
				s.Raw = MarshalResource(s.Res)
			}
		}
	}
	return Save(f)
}

// SortByID 按 ID 排序（供重建时保持稳定顺序）。
func SortByID(ids []int32) []int32 {
	out := append([]int32(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
