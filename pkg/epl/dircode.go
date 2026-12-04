package epl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"e2txt-go/pkg/gbk"
)

// 本文件实现「目录模式」：把一个 .e 工程拆成按类别分目录的可编辑源码包，
// 并支持从该目录【真实重建】.e（重新编码，不使用任何原始文件副本）。
//
// 目录结构：
//   清单.txt              说明与统计
//   工程信息.txt          版本/支持库等可读信息（只读视图）
//   常量.txt              常量清单（只读视图）
//   常量资源/             二进制资源常量，一个常量一个文件（无后缀，文件名即常量名）
//   窗口/                 每个窗口一个 .txt（只读视图）
//   数据类型/             每个数据类型一个 .txt（只读视图）
//   DLL命令/              每个 DLL 命令一个 .txt（只读视图）
//   全局变量.txt          全局变量清单（只读视图）
//   程序集/<程序集>/      程序集变量 + 每个子程序一个 .txt（子程序 .txt 为可编辑权威来源）
//   _结构/                结构元数据（JSON，重建时权威；保存 ID/标志/注释/未知字节）

const (
	dirManifest   = "清单.txt"
	dirStructDir  = "_结构"
	dirResDir     = "常量资源"
	dirFormDir    = "窗口"
	dirStructTypeDir = "数据类型"
	dirDllDir     = "DLL命令"
	dirClassDir   = "程序集"
	dirConstants  = "常量.txt"
	dirGlobals    = "全局变量.txt"
	dirProjInfo   = "工程信息.txt"

	dirCodeMarker = "' ---- 以下为代码（可编辑）----"
	dirIDPrefix   = "' 子程序ID: "
)

// dirWriteFile 写文本文件（UTF-8），自动创建父目录。
func dirWriteFile(path string, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0644)
}

// safeName 把任意名称转成可作文件名/目录名的形式（兼容 Windows）。
func safeName(s string) string {
	r := strings.NewReplacer("\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\r", "", "\n", "")
	s = r.Replace(strings.TrimSpace(s))
	if s == "" {
		s = "_"
	}
	// 避免 Windows 保留设备名与结尾的点/空格
	upper := strings.ToUpper(s)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5",
		"COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4",
		"LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		s = "_" + s
	}
	return strings.TrimRight(s, ". ")
}

// ---------- 结构元数据文档 ----------

type sectionDoc struct {
	Name       string
	Key        int32
	IsOptional bool
	Kind       string // raw / code / resource / system
	Raw        []byte
}

type systemDoc struct {
	Sys    *SystemInfo
	Lang   int32
	Sections []sectionDoc
}

type constDoc struct {
	Const        *ConstantInfo
	ResourceFile string // 二进制资源常量的文件名（在 常量资源/ 下）
}

type resourceDoc struct {
	Forms     []*FormInfo
	Constants []constDoc
	Tail      []byte
}

// ---------- 解包 ----------

// DirUnpack 把工程解包为按类别分目录的源码包。返回写出的文件数。
func DirUnpack(f *EFile, original []byte, dir string) (int, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	nm := NewNameMap(f)
	files := 0
	write := func(rel, content string) error {
		if err := dirWriteFile(filepath.Join(dir, rel), content); err != nil {
			return err
		}
		files++
		return nil
	}

	for _, sub := range []string{dirStructDir, dirResDir, dirFormDir, dirStructTypeDir, dirDllDir, dirClassDir} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0755); err != nil {
			return files, err
		}
	}
	// ---- 结构元数据（重建的权威来源）----
	sd := systemDoc{Sys: f.SystemInfo, Lang: f.EncodingLanguage}
	for _, s := range f.Sections {
		d := sectionDoc{Name: s.Name, Key: s.Key, IsOptional: s.IsOptional, Kind: "raw", Raw: s.Raw}
		switch s.Key {
		case SecSystemInfo:
			d.Kind, d.Raw = "system", nil
		case SecCode:
			d.Kind, d.Raw = "code", nil
		case SecResource:
			d.Kind, d.Raw = "resource", nil
		}
		sd.Sections = append(sd.Sections, d)
	}
	if err := writeJSON(filepath.Join(dir, dirStructDir, "工程.json"), sd); err != nil {
		return files, err
	}
	files++

	if f.Code != nil {
		cs := *f.Code
		cs.Methods = make([]*MethodInfo, len(f.Code.Methods))
		for i, m := range f.Code.Methods {
			mc := *m
			mc.Code = MethodCodeData{} // 代码由文本重建，不落二进制副本
			cs.Methods[i] = &mc
		}
		if err := writeJSON(filepath.Join(dir, dirStructDir, "程序.json"), &cs); err != nil {
			return files, err
		}
		files++
	}
	if f.Resources != nil {
		rd := resourceDoc{Forms: f.Resources.Forms, Tail: f.Resources.Tail}
		for _, c := range f.Resources.Constants {
			cd := constDoc{Const: c}
			if c.ValueKind == "resource" {
				if raw, ok := c.Value.([]byte); ok {
					name := safeName(c.Name)
					if name == "" {
						name = fmt.Sprintf("常量_%d", c.ID)
					}
					if err := os.WriteFile(filepath.Join(dir, dirResDir, name), raw, 0644); err != nil {
						return files, err
					}
					files++
					cd.ResourceFile = name
					cc := *c
					cc.Value = nil // 资源字节放进 常量资源/，不重复存
					cd.Const = &cc
				}
			}
			rd.Constants = append(rd.Constants, cd)
		}
		if err := writeJSON(filepath.Join(dir, dirStructDir, "资源.json"), rd); err != nil {
			return files, err
		}
		files++
	}

	// ---- 清单 ----
	var manifest strings.Builder
	manifest.WriteString("e2txt 目录模式源码包\n\n")
	manifest.WriteString("可编辑的权威内容：\n")
	manifest.WriteString("  程序集/<程序集>/<子程序>.txt  子程序代码（语句可直接改）\n")
	manifest.WriteString("  常量资源/<常量名>             二进制资源常量（图片/声音等，无后缀，原样字节）\n\n")
	manifest.WriteString("结构元数据（重建时读取，一般不需要改）：\n")
	manifest.WriteString("  _结构/工程.json   段表与系统信息\n")
	manifest.WriteString("  _结构/程序.json   支持库/程序集/子程序/变量/数据类型/DLL 的完整结构\n")
	manifest.WriteString("  _结构/资源.json   常量与窗口控件的完整结构\n\n")
	manifest.WriteString("其余 .txt（工程信息/常量/窗口/数据类型/DLL命令/全局变量）是可读视图，便于查看。\n")
	manifest.WriteString("反写：e2txt-go -mode dir2e <目录> <输出.e>\n\n")
	if f.SystemInfo != nil {
		fmt.Fprintf(&manifest, "易语言版本: %d.%d\n", f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor)
		fmt.Fprintf(&manifest, "格式版本: %d.%d\n", f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor)
	}
	if f.Code != nil {
		fmt.Fprintf(&manifest, "支持库: %d  程序集: %d  子程序: %d  全局变量: %d  数据类型: %d  DLL命令: %d\n",
			len(f.Code.Libraries), len(f.Code.Classes), len(f.Code.Methods),
			len(f.Code.GlobalVars), len(f.Code.Structs), len(f.Code.DllDeclares))
	}
	if f.Resources != nil {
		fmt.Fprintf(&manifest, "常量: %d  窗口: %d\n", len(f.Resources.Constants), len(f.Resources.Forms))
	}
	if err := write(dirManifest, manifest.String()); err != nil {
		return files, err
	}

	// ---- 可读视图：工程信息 ----
	var info strings.Builder
	if f.SystemInfo != nil {
		fmt.Fprintf(&info, "' 易语言版本 %d.%d，格式版本 %d.%d，语言码 %d\n",
			f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor,
			f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor,
			f.SystemInfo.Language)
	}
	if f.Code != nil {
		for _, l := range f.Code.Libraries {
			fmt.Fprintf(&info, "' 支持库: %s  {%s}  v%d.%d\n", l.Name, l.GuidString, l.VersionMajor, l.VersionMinor)
		}
	}
	if err := write(dirProjInfo, info.String()); err != nil {
		return files, err
	}

	// ---- 可读视图：常量 ----
	if f.Resources != nil && len(f.Resources.Constants) > 0 {
		var b strings.Builder
		for _, c := range f.Resources.Constants {
			if c.ValueKind == "resource" {
				fmt.Fprintf(&b, "常量 %s = <资源文件 %s/%s>\n", c.Name, dirResDir, safeName(c.Name))
				continue
			}
			fmt.Fprintf(&b, "常量 %s = %s\n", c.Name, constValue(c, nm))
		}
		if err := write(dirConstants, b.String()); err != nil {
			return files, err
		}
	}

	// ---- 可读视图：全局变量 ----
	if f.Code != nil && len(f.Code.GlobalVars) > 0 {
		var b strings.Builder
		for _, v := range f.Code.GlobalVars {
			fmt.Fprintf(&b, ".全局变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
		}
		if err := write(dirGlobals, b.String()); err != nil {
			return files, err
		}
	}

	// ---- 可读视图：数据类型 ----
	if f.Code != nil && len(f.Code.Structs) > 0 {
		for _, s := range f.Code.Structs {
			var b strings.Builder
			fmt.Fprintf(&b, ".数据类型 %s\n", s.Name)
			for _, m := range s.Members {
				fmt.Fprintf(&b, "    .成员 %s, %s\n", m.Name, nm.dataTypeName(m.DataType))
			}
			if err := write(filepath.Join(dirStructTypeDir, safeName(s.Name)+".txt"), b.String()); err != nil {
				return files, err
			}
		}
	}

	// ---- 可读视图：DLL 命令 ----
	if f.Code != nil && len(f.Code.DllDeclares) > 0 {
		for _, d := range f.Code.DllDeclares {
			var b strings.Builder
			fmt.Fprintf(&b, ".DLL命令 %s, %s, \"%s\", \"%s\"\n", d.Name, nm.dataTypeName(d.ReturnDataType), d.LibraryName, d.EntryPoint)
			for _, p := range d.Parameters {
				fmt.Fprintf(&b, "    .参数 %s, %s\n", p.Name, nm.dataTypeName(p.DataType))
			}
			if err := write(filepath.Join(dirDllDir, safeName(d.Name)+".txt"), b.String()); err != nil {
				return files, err
			}
		}
	}

	// ---- 可读视图：窗口 ----
	if f.Resources != nil && len(f.Resources.Forms) > 0 {
		for _, w := range f.Resources.Forms {
			var b strings.Builder
			fmt.Fprintf(&b, ".窗口 %s\n", w.Name)
			for _, e := range w.Elements {
				fmt.Fprintf(&b, "    .控件 %s\n", e.Name)
			}
			if err := write(filepath.Join(dirFormDir, safeName(w.Name)+".txt"), b.String()); err != nil {
				return files, err
			}
		}
	}

	// ---- 程序集 + 子程序代码 ----
	if f.Code != nil {
		methodByID := map[int32]*MethodInfo{}
		for _, m := range f.Code.Methods {
			methodByID[m.ID] = m
		}
		methodsByClass := map[int32][]*MethodInfo{}
		for _, c := range f.Code.Classes {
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
		for _, m := range f.Code.Methods {
			if !assigned[m.ID] {
				orphan = append(orphan, m)
			}
		}

		writeClass := func(dirName string, title string, vars []*VariableInfo, methods []*MethodInfo) error {
			classDir := filepath.Join(dirClassDir, dirName)
			var idx strings.Builder
			fmt.Fprintf(&idx, "' %s\n", title)
			for _, v := range vars {
				fmt.Fprintf(&idx, ".程序集变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
			}
			for mi, m := range methods {
				fn := fmt.Sprintf("%03d_%s.txt", mi+1, safeName(m.Name))
				if err := dirWriteFile(filepath.Join(dir, classDir, fn), methodCodeText(m, nm)); err != nil {
					return err
				}
				files++
				fmt.Fprintf(&idx, "' %s\n", fn)
			}
			if err := dirWriteFile(filepath.Join(dir, classDir, "_程序集信息.txt"), idx.String()); err != nil {
				return err
			}
			files++
			return nil
		}

		for ci, c := range f.Code.Classes {
			name := fmt.Sprintf("%03d_%s", ci+1, safeName(c.Name))
			if err := writeClass(name, "程序集 "+c.Name, c.Variables, methodsByClass[c.ID]); err != nil {
				return files, err
			}
		}
		if len(orphan) > 0 {
			if err := writeClass("000_独立子程序", "未挂到程序集的独立子程序", nil, orphan); err != nil {
				return files, err
			}
		}
	}
	return files, nil
}

func writeJSON(path string, v interface{}) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0644)
}

// methodCodeText 生成单个子程序的源码文本（含重建所需的 ID 标记）。
func methodCodeText(m *MethodInfo, nm *NameMap) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%d\n", dirIDPrefix, m.ID)
	fmt.Fprintf(&b, "' 程序集ID: %d, 标志: %d, 返回类型: %s\n", m.Class, m.Flags, nm.dataTypeName(m.ReturnDataType))
	if m.Comment != "" {
		fmt.Fprintf(&b, "' 备注: %s\n", m.Comment)
	}
	pub := ""
	if m.IsPublic() {
		pub = ", 公开"
	}
	ret := nm.dataTypeName(m.ReturnDataType)
	if ret != "" {
		ret = ", " + ret
	}
	fmt.Fprintf(&b, ".子程序 %s%s%s\n", m.Name, ret, pub)
	for _, p := range m.Parameters {
		fmt.Fprintf(&b, "    .参数 %s, %s\n", p.Name, nm.dataTypeName(p.DataType))
	}
	for _, v := range m.Variables {
		fmt.Fprintf(&b, "    .局部变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
	}
	b.WriteString(dirCodeMarker + "\n")
	nm.SetScope(m)
	stmts, err := ParseStatementBlock(m.Code.ExpressionData, Decoder(gbk.Decode))
	if err != nil {
		fmt.Fprintf(&b, "    ' [反编译失败: %v]\n", err)
		return b.String()
	}
	writeStmts(&b, stmts, 1, nm)
	return b.String()
}

// ---------- 重建 ----------

// DirLoad 从目录源码包真实重建 .e 字节并解析为工程。
func DirLoad(dir string) (*EFile, []byte, error) {
	var sd systemDoc
	if err := readJSON(filepath.Join(dir, dirStructDir, "工程.json"), &sd); err != nil {
		return nil, nil, fmt.Errorf("读取 %s/工程.json 失败（不是有效的目录源码包）: %w", dirStructDir, err)
	}
	var cs *CodeSection
	if b, err := os.ReadFile(filepath.Join(dir, dirStructDir, "程序.json")); err == nil {
		cs = &CodeSection{}
		if err := json.Unmarshal(b, cs); err != nil {
			return nil, nil, fmt.Errorf("解析 程序.json 失败: %w", err)
		}
	}
	var rd resourceDoc
	if b, err := os.ReadFile(filepath.Join(dir, dirStructDir, "资源.json")); err == nil {
		if err := json.Unmarshal(b, &rd); err != nil {
			return nil, nil, fmt.Errorf("解析 资源.json 失败: %w", err)
		}
	}

	// 组装工程
	f := &EFile{SystemInfo: sd.Sys, Code: cs, EncodingLanguage: sd.Lang}
	if cs != nil || len(rd.Forms) > 0 || len(rd.Constants) > 0 {
		rs := &ResourceSection{Forms: rd.Forms, Tail: rd.Tail}
		for _, cd := range rd.Constants {
			c := cd.Const
			if cd.ResourceFile != "" {
				raw, err := os.ReadFile(filepath.Join(dir, dirResDir, cd.ResourceFile))
				if err != nil {
					return nil, nil, fmt.Errorf("读取资源常量 %q 失败: %w", cd.Const.Name, err)
				}
				c.Value = raw
				c.ValueKind = "resource"
			}
			rs.Constants = append(rs.Constants, c)
		}
		f.Resources = rs
	}
	for _, d := range sd.Sections {
		s := &Section{Name: d.Name, Key: d.Key, IsOptional: d.IsOptional, Raw: d.Raw}
		switch d.Kind {
		case "system":
			s.SysInfo = f.SystemInfo
		case "code":
			s.Code = f.Code
		case "resource":
			s.Res = f.Resources
		}
		f.Sections = append(f.Sections, s)
	}

	// 代码：从各子程序 .txt 重新汇编
	if cs != nil {
		env := buildTextEnv(f)
		byID := map[int32]*MethodInfo{}
		for _, m := range cs.Methods {
			byID[m.ID] = m
		}
		n, err := loadMethodCodes(dir, byID, env)
		if err != nil {
			return nil, nil, err
		}
		if n == 0 && len(cs.Methods) > 0 {
			return nil, nil, fmt.Errorf("未找到任何子程序源码文件（%s/ 下应为 .txt）", dirClassDir)
		}
	}

	out, err := MarshalDocument(f)
	if err != nil {
		return nil, nil, err
	}
	// 用重建后的字节重新解析，返回一致的模型
	f2, err := Load(out)
	if err != nil {
		return nil, nil, err
	}
	return f2, out, nil
}

// loadMethodCodes 遍历 程序集/ 下的子程序 txt，汇编回字节码。
func loadMethodCodes(dir string, byID map[int32]*MethodInfo, env *TextEnv) (int, error) {
	root := filepath.Join(dir, dirClassDir)
	var files []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && strings.HasSuffix(strings.ToLower(info.Name()), ".txt") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	sort.Strings(files)
	n := 0
	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			return n, err
		}
		id, body, ok := splitMethodText(string(raw))
		if !ok {
			continue
		}
		m, exist := byID[id]
		if !exist {
			return n, fmt.Errorf("%s: 未知子程序 ID %d", p, id)
		}
		env.CurMethod, env.CurClass = m.ID, m.Class
		stmts, err := ParseStmtText(body, env)
		if err != nil {
			return n, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		code, err := AssembleCode(stmts)
		if err != nil {
			return n, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		m.Code = code
		n++
	}
	return n, nil
}

// splitMethodText 从子程序 txt 中取出 ID 与代码段。
func splitMethodText(s string) (int32, string, bool) {
	lines := strings.Split(s, "\n")
	var id int32
	found := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, dirIDPrefix) {
			var v int64
			if _, err := fmt.Sscanf(strings.TrimSpace(t[len(dirIDPrefix):]), "%d", &v); err == nil {
				id = int32(v)
				found = true
			}
			break
		}
	}
	if !found {
		return 0, "", false
	}
	idx := strings.Index(s, dirCodeMarker)
	if idx < 0 {
		return id, "", true
	}
	return id, s[idx+len(dirCodeMarker):], true
}

func readJSON(path string, v interface{}) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// DirToText 把目录源码包导出为单文件文本。
func DirToText(dir string) (string, error) {
	f, data, err := DirLoad(dir)
	if err != nil {
		return "", err
	}
	return GenerateTextFull(f, data), nil
}

// TextToDir 把一个 .e 转成目录源码包。
func TextToDir(original []byte, dir string) (int, error) {
	f, err := Load(original)
	if err != nil {
		return 0, err
	}
	return DirUnpack(f, original, dir)
}

// ListTextFiles 列出目录内所有 .txt 文件（相对路径，排序），供查看。
func ListTextFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(strings.ToLower(info.Name()), ".txt") {
			rel, e := filepath.Rel(dir, p)
			if e == nil {
				out = append(out, rel)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}
