package epl

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 本文件实现「目录模式」：把一个 .e 工程解包为文件夹，按程序集/子程序拆成多个小文本文件，
// 图片/声音等二进制资源以 base64 内联在常量文本里，从而得到可编辑的「完整源码」。
// 目录内同时保存原始 .e 的二进制副本，使得该目录可自包含地反写回 .e（字节级无损）。

const (
	dirManifest = "_清单.txt"
	dirSourceE  = "_原始工程.e"
	// dirSourceB64Legacy 仅用于兼容旧版目录包（不再写出）。
	dirSourceB64Legacy = "_原始工程.e.base64.txt"
	dirTargetDir       = "子程序"
)

// writeFile 写文本文件（UTF-8），自动创建父目录。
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

// DirUnpack 把工程解包为目录。original 为原始 .e 字节，用于自包含反写。
// 返回写出的文件数。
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

	// 原始工程二进制副本（自包含反写的关键；不存 base64，省体积且不再是一大坨编码文本）
	if err := os.WriteFile(filepath.Join(dir, dirSourceE), original, 0644); err != nil {
		return files, err
	}
	files++

	// 清单
	var manifest strings.Builder
	manifest.WriteString("e2txt 目录模式源码包 v1\n")
	manifest.WriteString("由 e2txt-go 从 .e 工程解包生成。\n")
	manifest.WriteString("每个 .txt 可单独编辑（适合 AI 逐文件修改）；")
	manifest.WriteString("二进制资源以 base64 内联在「常量」文件中。\n")
	manifest.WriteString("反写回 .e 使用 " + dirSourceE + " 中的原始工程字节，字节级无损。\n\n")
	if f.SystemInfo != nil {
		fmt.Fprintf(&manifest, "易语言版本: %d.%d\n", f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor)
		fmt.Fprintf(&manifest, "格式版本: %d.%d\n", f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor)
		fmt.Fprintf(&manifest, "语言码: %d\n", f.SystemInfo.Language)
	}
	fmt.Fprintf(&manifest, "原始大小: %d 字节\n", len(original))
	if f.Code != nil {
		fmt.Fprintf(&manifest, "支持库: %d  程序集: %d  子程序: %d  全局变量: %d  结构: %d  DLL命令: %d\n",
			len(f.Code.Libraries), len(f.Code.Classes), len(f.Code.Methods),
			len(f.Code.GlobalVars), len(f.Code.Structs), len(f.Code.DllDeclares))
	}
	if f.Resources != nil {
		fmt.Fprintf(&manifest, "常量: %d  窗口: %d\n", len(f.Resources.Constants), len(f.Resources.Forms))
	}
	if err := write(dirManifest, manifest.String()); err != nil {
		return files, err
	}

	// 00 工程信息 + 支持库
	var info strings.Builder
	info.WriteString("' ============ 工程信息 ============\n")
	if f.SystemInfo != nil {
		fmt.Fprintf(&info, "' 易语言版本 %d.%d，格式版本 %d.%d，语言码 %d\n",
			f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor,
			f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor,
			f.SystemInfo.Language)
	}
	info.WriteString("\n' ============ 支持库引用 ============\n")
	if f.Code != nil {
		for _, l := range f.Code.Libraries {
			fmt.Fprintf(&info, "' 支持库: %s  {%s}  v%d.%d\n", l.Name, l.GuidString, l.VersionMajor, l.VersionMinor)
		}
		if len(f.Code.GlobalVars) > 0 {
			info.WriteString("\n' ============ 全局变量 ============\n")
			for _, v := range f.Code.GlobalVars {
				fmt.Fprintf(&info, ".全局变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
			}
		}
	}
	if err := write("00_工程信息.txt", info.String()); err != nil {
		return files, err
	}

	// 01 常量（含 base64 资源）
	if f.Resources != nil && len(f.Resources.Constants) > 0 {
		var b strings.Builder
		b.WriteString("' ============ 常量（二进制资源以 <资源base64:...> 内联）============\n")
		for _, c := range f.Resources.Constants {
			fmt.Fprintf(&b, "常量 %s = %s\n", c.Name, constValue(c, nm))
		}
		if err := write("01_常量.txt", b.String()); err != nil {
			return files, err
		}
	}

	// 02 数据类型
	if f.Code != nil && len(f.Code.Structs) > 0 {
		var b strings.Builder
		for _, s := range f.Code.Structs {
			fmt.Fprintf(&b, ".数据类型 %s\n", s.Name)
			for _, m := range s.Members {
				fmt.Fprintf(&b, "    .成员 %s, %s\n", m.Name, nm.dataTypeName(m.DataType))
			}
			b.WriteString("\n")
		}
		if err := write("02_数据类型.txt", b.String()); err != nil {
			return files, err
		}
	}

	// 03 DLL 命令
	if f.Code != nil && len(f.Code.DllDeclares) > 0 {
		var b strings.Builder
		for _, d := range f.Code.DllDeclares {
			fmt.Fprintf(&b, ".DLL命令 %s, %s, \"%s\", \"%s\"\n", d.Name, nm.dataTypeName(d.ReturnDataType), d.LibraryName, d.EntryPoint)
			for _, p := range d.Parameters {
				fmt.Fprintf(&b, "    .参数 %s, %s\n", p.Name, nm.dataTypeName(p.DataType))
			}
			b.WriteString("\n")
		}
		if err := write("03_DLL命令.txt", b.String()); err != nil {
			return files, err
		}
	}

	// 05 窗口
	if f.Resources != nil && len(f.Resources.Forms) > 0 {
		var b strings.Builder
		for _, w := range f.Resources.Forms {
			fmt.Fprintf(&b, ".窗口 %s\n", w.Name)
			for _, e := range w.Elements {
				fmt.Fprintf(&b, "    .控件 %s\n", e.Name)
			}
			b.WriteString("\n")
		}
		if err := write("05_窗口.txt", b.String()); err != nil {
			return files, err
		}
	}

	// 子程序：按程序集分目录，每个子程序一个文件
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

		for ci, c := range f.Code.Classes {
			classDir := filepath.Join(dirTargetDir, fmt.Sprintf("%03d_%s", ci+1, safeName(c.Name)))
			var idx strings.Builder
			idx.WriteString(fmt.Sprintf("' 程序集 %s\n", c.Name))
			for _, v := range c.Variables {
				fmt.Fprintf(&idx, ".程序集变量 %s, %s\n", v.Name, nm.dataTypeName(v.DataType))
			}
			idx.WriteString("\n' 本程序集子程序:\n")
			for mi, m := range methodsByClass[c.ID] {
				fn := fmt.Sprintf("%03d_%s.txt", mi+1, safeName(m.Name))
				fmt.Fprintf(&idx, "  %s\n", fn)
				var mb strings.Builder
				fmt.Fprintf(&mb, "' 程序集: %s\n", c.Name)
				writeMethod(&mb, m, nm)
				if err := dirWriteFile(filepath.Join(dir, classDir, fn), mb.String()); err != nil {
					return files, err
				}
				files++
			}
			if err := write(filepath.Join(classDir, "_程序集信息.txt"), idx.String()); err != nil {
				return files, err
			}
		}
		if len(orphan) > 0 {
			classDir := filepath.Join(dirTargetDir, "000_独立子程序")
			var idx strings.Builder
			idx.WriteString("' 未挂到任何程序集的独立子程序\n")
			for mi, m := range orphan {
				fn := fmt.Sprintf("%03d_%s.txt", mi+1, safeName(m.Name))
				fmt.Fprintf(&idx, "  %s\n", fn)
				var mb strings.Builder
				writeMethod(&mb, m, nm)
				if err := dirWriteFile(filepath.Join(dir, classDir, fn), mb.String()); err != nil {
					return files, err
				}
				files++
			}
			if err := write(filepath.Join(classDir, "_程序集信息.txt"), idx.String()); err != nil {
				return files, err
			}
		}
	}
	return files, nil
}

// DirLoad 从目录读回原始 .e 字节并解析为工程。
// 优先读新版二进制副本 _原始工程.e；不存在时兼容旧版 base64 文本。
func DirLoad(dir string) (*EFile, []byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, dirSourceE))
	if err != nil {
		// 兼容 v0.2.2/v0.2.3 生成的旧目录包
		raw, e2 := os.ReadFile(filepath.Join(dir, dirSourceB64Legacy))
		if e2 != nil {
			return nil, nil, fmt.Errorf("缺少 %s（不是有效的 e2txt 目录模式源码包）: %w", dirSourceE, err)
		}
		enc := strings.Join(strings.Fields(string(raw)), "")
		data, err = base64.StdEncoding.DecodeString(enc)
		if err != nil {
			return nil, nil, fmt.Errorf("旧版原始工程 base64 解码失败: %w", err)
		}
	}
	f, err := Load(data)
	if err != nil {
		return nil, nil, err
	}
	return f, data, nil
}

// DirToText 把目录源码包导出为单文件 .e.txt 文本（与 -mode source 输出一致，自包含）。
func DirToText(dir string) (string, error) {
	f, data, err := DirLoad(dir)
	if err != nil {
		return "", err
	}
	return GenerateTextFull(f, data), nil
}

// TextToDir 把「单文件 .e.txt + 原始 .e 字节」转换写为目录源码包。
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
