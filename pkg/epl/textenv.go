package epl

import (
	"fmt"
	"strings"
)

// 本文件把工程模型编译成「文本解析环境」：名称 → 内部 ID。
// 目录模式反写时，靠它把 .txt 里的名字解析回真实 ID。

// buildTextEnv 构建解析环境。
func buildTextEnv(f *EFile) *TextEnv {
	env := NewTextEnv()
	if f.Code == nil {
		return env
	}
	cs := f.Code
	env.MethodByClass = map[int32]map[string]int32{}
	bareSeen := map[string]int{}
	// 支持库
	for i, l := range cs.Libraries {
		if l.Name != "" {
			env.LibIndex[l.Name] = int32(i)
		}
		if l.FileName != "" {
			env.LibIndex[l.FileName] = int32(i)
		}
		// 名称 → 命令号：同名对应多个命令号时取最小号（结果稳定，不受 map 遍历顺序影响）。
		// 这类歧义名在渲染端会退化为「库名.命令#N」，不会用于反查。
		best := map[string]int32{}
		for mid, name := range libCommandTable(l) {
			if name == "" {
				continue
			}
			if prev, ok := best[name]; !ok || mid < prev {
				best[name] = mid
			}
		}
		for name, mid := range best {
			key := l.FileName + "." + name
			if _, ok := env.LibCmds[key]; !ok {
				env.LibCmds[key] = [2]int32{int32(i), mid}
			}
			key2 := l.Name + "." + name
			if _, ok := env.LibCmds[key2]; !ok {
				env.LibCmds[key2] = [2]int32{int32(i), mid}
			}
			// 全库唯一的命令名可以不写库前缀（与渲染端一致）
			bareSeen[name]++
			if bareSeen[name] == 1 {
				env.BareCmds[name] = [2]int32{int32(i), mid}
			} else {
				delete(env.BareCmds, name)
			}
		}
	}
	// 子程序（按程序集分组）
	for _, m := range cs.Methods {
		env.Methods[m.Name] = m.ID
		if m.Class != 0 {
			if env.MethodByClass[m.Class] == nil {
				env.MethodByClass[m.Class] = map[string]int32{}
			}
			env.MethodByClass[m.Class][m.Name] = m.ID
		}
		loc := map[string]int32{}
		for _, v := range m.Variables {
			loc[v.Name] = v.ID
		}
		for _, v := range m.Parameters {
			loc[v.Name] = v.ID
		}
		env.Locals[m.ID] = loc
		for k, v := range loc {
			if _, ok := env.AllVars[k]; !ok {
				env.AllVars[k] = v
			}
		}
	}
	// 全局变量
	for _, v := range cs.GlobalVars {
		env.Globals[v.Name] = v.ID
	}
	// DLL 命令
	for _, d := range cs.DllDeclares {
		env.Dlls[d.Name] = d.ID
	}
	// 数据类型及成员
	for _, s := range cs.Structs {
		env.Structs[s.Name] = s.ID
		for _, m := range s.Members {
			env.Members[m.Name] = m.ID
			if _, ok := env.MemberRefs[m.Name]; !ok {
				env.MemberRefs[m.Name] = [2]int32{s.ID, m.ID}
			}
		}
	}
	for _, c := range cs.Classes {
		if env.ClassVars[c.ID] == nil {
			env.ClassVars[c.ID] = map[string]int32{}
		}
		for _, v := range c.Variables {
			env.ClassVars[c.ID][v.Name] = v.ID
			if _, ok := env.MemberRefs[v.Name]; !ok {
				env.MemberRefs[v.Name] = [2]int32{c.ID, v.ID}
			}
		}
	}
	// 常量、窗口与控件
	if f.Resources != nil {
		for _, c := range f.Resources.Constants {
			env.Consts[c.Name] = c.ID
		}
		for _, w := range f.Resources.Forms {
			env.Objects[w.Name] = w.ID
			for _, e := range w.Elements {
				if e.Name != "" {
					env.Objects[e.Name] = e.ID
				}
			}
		}
	}
	return env
}

// findRegisteredLib 找到与工程支持库引用对应的已注册库（内置表或 .fne）。
func findRegisteredLib(ref *LibraryRef) *FneLib {
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(ref.FileName, ".fnr"), ".fne"))
	for _, fl := range fneLibs {
		if fl.Guid != "" && ref.GuidString != "" && strings.EqualFold(fl.Guid, ref.GuidString) {
			return fl
		}
		fb := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(fl.FileName, ".fnr"), ".fne"))
		if fb == base && base != "" {
			return fl
		}
	}
	return nil
}

// resolveMethod 解析子程序名（优先当前程序集）。
func (e *TextEnv) resolveMethod(name string) (int32, bool) {
	if e.CurClass != 0 {
		if m, ok := e.MethodByClass[e.CurClass]; ok {
			if id, ok := m[name]; ok {
				return id, true
			}
		}
	}
	id, ok := e.Methods[name]
	return id, ok
}

// describeEnv 输出环境规模（调试用）。
func (e *TextEnv) describeEnv() string {
	return fmt.Sprintf("methods=%d consts=%d dlls=%d globals=%d libcmds=%d",
		len(e.Methods), len(e.Consts), len(e.Dlls), len(e.Globals), len(e.LibCmds))
}

// BuildTextEnvForTest 供调试工具使用。
func BuildTextEnvForTest(f *EFile) *TextEnv { return buildTextEnv(f) }
