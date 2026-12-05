package epl

// 程序段的反向重建：程序集 / 子程序 / 全局变量 / 数据类型 / DLL 命令。

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// loadCodeFromDir 读取程序集目录、全局变量、数据类型、DLL 命令，重建程序段骨架。
func loadCodeFromDir(src dirSrc, meta *dxMeta, libs []*LibraryRef, f *EFile) (*CodeSection, error) {
	cs := &CodeSection{Libraries: libs}
	if meta.Code != nil {
		cs.AllocatedIDNum = meta.Code.AllocID
		cs.Flag = meta.Code.Flag
		cs.FlagExtra = meta.Code.FlagX
		cs.MainMethod = meta.Code.Main
		cs.IconData = meta.Code.Icon
		cs.DebugParams = meta.Code.Debug
		cs.Tail = meta.Code.Tail
		for i := range libs {
			if i < len(meta.Code.LibMin) {
				libs[i].MinRequiredCmd = meta.Code.LibMin[i].Cmd
				libs[i].MinRequiredType = meta.Code.LibMin[i].Type
				libs[i].MinRequiredConst = meta.Code.LibMin[i].Const
			}
		}
	}

	// ---- 数据类型：先读全部，拿到名字 → ID，再解析成员类型 ----
	structFiles := txtFiles(src.list(dxTypeDir))
	if meta.Code != nil && len(structFiles) != len(meta.Code.Structs) {
		return nil, fmt.Errorf("%s: 数据类型数量从 %d 变成 %d，本工具不支持增删数据类型（请在易语言 IDE 里做）",
			dxTypeDir, len(meta.Code.Structs), len(structFiles))
	}
	structRaws, err := src.getMany(structFiles)
	if err != nil {
		return nil, err
	}
	structTexts := make([]*structText, len(structFiles))
	structsByName := map[string]int32{}
	for i, p := range structFiles {
		st, perr := parseStructText(string(structRaws[i]))
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", p, perr)
		}
		structTexts[i] = st
		if meta.Code != nil && i < len(meta.Code.Structs) {
			structsByName[st.Name] = meta.Code.Structs[i].ID
		}
	}
	for i, st := range structTexts {
		var sm *dxStructMeta
		if meta.Code != nil && i < len(meta.Code.Structs) {
			sm = &meta.Code.Structs[i]
		}
		s := &StructInfo{Name: st.Name, Flags: st.Flags, Comment: st.Comment}
		if sm != nil {
			s.ID, s.MemoryAddr = sm.ID, sm.Mem
			if len(st.Members) != len(sm.MemIDs) {
				return nil, fmt.Errorf("%s: 成员数量从 %d 变成 %d，本工具不支持增删数据类型成员（请在易语言 IDE 里做），改名和改类型可以",
					structFiles[i], len(sm.MemIDs), len(st.Members))
			}
		}
		for j, mv := range st.Members {
			dt, terr := resolveType(mv.TypeName, structsByName)
			if terr != nil {
				return nil, fmt.Errorf("%s: 成员 %s: %w", structFiles[i], mv.Name, terr)
			}
			v := &VariableInfo{Name: mv.Name, DataType: dt, Flags: mv.Flags, UBound: mv.UBound, Comment: mv.Comment, Kind: "structmember"}
			if sm != nil && j < len(sm.MemIDs) {
				v.ID = sm.MemIDs[j]
			}
			if sm != nil && j < len(sm.MemTail) {
				v.Tail = sm.MemTail[j]
			}
			s.Members = append(s.Members, v)
		}
		cs.Structs = append(cs.Structs, s)
	}

	// ---- DLL 命令 ----
	dllFiles := txtFiles(src.list(dxDllDir))
	if meta.Code != nil && len(dllFiles) != len(meta.Code.Dlls) {
		return nil, fmt.Errorf("%s: DLL 命令数量从 %d 变成 %d，本工具不支持增删 DLL 命令（请在易语言 IDE 里做）",
			dxDllDir, len(meta.Code.Dlls), len(dllFiles))
	}
	dllRaws, err := src.getMany(dllFiles)
	if err != nil {
		return nil, err
	}
	for i, p := range dllFiles {
		dtText, perr := parseDllText(string(dllRaws[i]))
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", p, perr)
		}
		var dm *dxDllMeta
		if meta.Code != nil && i < len(meta.Code.Dlls) {
			dm = &meta.Code.Dlls[i]
		}
		d := &DllDeclareInfo{Name: dtText.Name, Flags: dtText.Flags, Comment: dtText.Comment,
			LibraryName: dtText.Library, EntryPoint: dtText.Entry}
		if dm != nil {
			d.ID, d.MemoryAddr = dm.ID, dm.Mem
			if len(dtText.Params) != len(dm.ParamID) {
				return nil, fmt.Errorf("%s: 参数数量从 %d 变成 %d，本工具不支持增删 DLL 参数（请在易语言 IDE 里做），改名和改类型可以",
					p, len(dm.ParamID), len(dtText.Params))
			}
		}
		rt, terr := resolveType(dtText.Return, structsByName)
		if terr != nil {
			return nil, fmt.Errorf("%s: 返回值: %w", p, terr)
		}
		d.ReturnDataType = rt
		for k, pt := range dtText.Params {
			pdt, terr := resolveType(pt.TypeName, structsByName)
			if terr != nil {
				return nil, fmt.Errorf("%s: 参数 %s: %w", p, pt.Name, terr)
			}
			v := &VariableInfo{
				Name: pt.Name, DataType: pdt, Flags: pt.Flags, UBound: pt.UBound, Comment: pt.Comment, Kind: "dllparam",
			}
			if dm != nil {
				if k < len(dm.ParamID) {
					v.ID = dm.ParamID[k]
				}
				if k < len(dm.ParamT) {
					v.Tail = dm.ParamT[k]
				}
			}
			d.Parameters = append(d.Parameters, v)
		}
		cs.DllDeclares = append(cs.DllDeclares, d)
	}

	// ---- 全局变量 ----
	if b, err := src.get(dxGlobals); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "'") {
				continue
			}
			vt, ok := parseVarLine(t, "全局变量")
			if !ok {
				continue
			}
			dt, terr := resolveType(vt.TypeName, structsByName)
			if terr != nil {
				return nil, fmt.Errorf("%s: 变量 %s: %w", dxGlobals, vt.Name, terr)
			}
			v := &VariableInfo{Name: vt.Name, DataType: dt, Flags: vt.Flags, UBound: vt.UBound, Comment: vt.Comment, Kind: "global"}
			if meta.Code != nil {
				k := len(cs.GlobalVars)
				if k < len(meta.Code.Globals) {
					v.ID, v.Tail = meta.Code.Globals[k].ID, meta.Code.Globals[k].Tail
				}
			}
			cs.GlobalVars = append(cs.GlobalVars, v)
		}
	}
	if meta.Code != nil && len(cs.GlobalVars) != len(meta.Code.Globals) {
		return nil, fmt.Errorf("%s: 全局变量数量从 %d 变成 %d，本工具不支持增删全局变量（请在易语言 IDE 里做）",
			dxGlobals, len(meta.Code.Globals), len(cs.GlobalVars))
	}

	// ---- 程序集 + 子程序头 ----
	classDirs := src.list(dxClassDir)
	dirSet := map[string]bool{}
	var dirs []string
	prefix := dxClassDir + "/"
	for _, p := range classDirs {
		rel := strings.TrimPrefix(normRel(p), prefix)
		d := strings.SplitN(rel, "/", 2)[0]
		if d == "" || d == rel || dirSet[d] {
			continue
		}
		dirSet[d] = true
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	type methodRef struct {
		class *ClassInfo
		head  *methodHead
	}
	var refs []methodRef
	methodByID := map[int32]*MethodInfo{}

	for di, d := range dirs {
		infoRel := dxClassDir + "/" + d + "/_程序集信息.txt"
		infoBytes, err := src.get(infoRel)
		if err != nil {
			return nil, fmt.Errorf("缺少 %s（程序集信息）", infoRel)
		}
		ct, perr := parseClassText(string(infoBytes))
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", infoRel, perr)
		}
		var cls *ClassInfo
		if !strings.HasPrefix(d, "000_") || ct.Name != "" {
			cls = &ClassInfo{Name: ct.Name, Comment: ct.Comment, Form: ct.Form, BaseClass: ct.Base}
			if meta.Code != nil && di < len(meta.Code.Classes) {
				cls.ID, cls.MemoryAddr = meta.Code.Classes[di].ID, meta.Code.Classes[di].Mem
				if len(ct.Vars) != len(meta.Code.Classes[di].VarIDs) {
					return nil, fmt.Errorf("%s: 程序集变量数量从 %d 变成 %d，本工具不支持增删程序集变量（请在易语言 IDE 里做），改名和改类型可以",
						infoRel, len(meta.Code.Classes[di].VarIDs), len(ct.Vars))
				}
			}
			for k, vt := range ct.Vars {
				dt, terr := resolveType(vt.TypeName, structsByName)
				if terr != nil {
					return nil, fmt.Errorf("%s: 程序集变量 %s: %w", infoRel, vt.Name, terr)
				}
				v := &VariableInfo{Name: vt.Name, DataType: dt, Flags: vt.Flags, UBound: vt.UBound, Comment: vt.Comment, Kind: "class"}
				if meta.Code != nil && di < len(meta.Code.Classes) {
					cm := meta.Code.Classes[di]
					if k < len(cm.VarIDs) {
						v.ID = cm.VarIDs[k]
					}
					if k < len(cm.VarTail) {
						v.Tail = cm.VarTail[k]
					}
				}
				cls.Variables = append(cls.Variables, v)
			}
			cs.Classes = append(cs.Classes, cls)
		}
		files := txtFiles(src.list(dxClassDir + "/" + d))
		raws, err := src.getMany(files)
		if err != nil {
			return nil, err
		}
		for i, p := range files {
			if strings.HasSuffix(strings.ToLower(p), "_程序集信息.txt") {
				continue
			}
			mh, perr := parseMethodFile(string(raws[i]))
			if perr != nil {
				return nil, fmt.Errorf("%s: %w", p, perr)
			}
			refs = append(refs, methodRef{class: cls, head: mh})
			_ = i
		}
	}

	// 程序集内子程序保持「文件顺序 = 原定义顺序」
	classOrder := map[int32][]int32{}
	for _, r := range refs {
		if r.class != nil {
			classOrder[r.class.ID] = append(classOrder[r.class.ID], r.head.ID)
		}
	}

	// 按 _结构 里的定义顺序排好子程序
	order := map[int32]int{}
	if meta.Code != nil {
		for i, mm := range meta.Code.Methods {
			order[mm.ID] = i
		}
	}
	sort.SliceStable(refs, func(i, j int) bool {
		oi, iok := order[refs[i].head.ID]
		oj, jok := order[refs[j].head.ID]
		if iok && jok {
			return oi < oj
		}
		if iok != jok {
			return iok
		}
		return false
	})

	for _, r := range refs {
		mh := r.head
		m := &MethodInfo{ID: mh.ID, Name: mh.Name, Comment: mh.Comment}
		if meta.Code != nil {
			if k, ok := order[mh.ID]; ok && k < len(meta.Code.Methods) {
				m.MemoryAddr = meta.Code.Methods[k].Mem
			}
		}
		m.Flags = mh.Flags
		if !mh.HasFlag && mh.Public {
			m.Flags |= 0x8
		}
		rt, terr := resolveType(mh.Ret, structsByName)
		if terr != nil {
			return nil, fmt.Errorf("子程序 %s 的返回类型: %w", mh.Name, terr)
		}
		m.ReturnDataType = rt
		if r.class != nil {
			m.Class = r.class.ID
		}
		var mm *dxMethodMeta
		if meta.Code != nil {
			if k, ok := order[mh.ID]; ok && k < len(meta.Code.Methods) {
				mm = &meta.Code.Methods[k]
			}
		}
		for k, pt := range mh.Params {
			dt, terr := resolveType(pt.TypeName, structsByName)
			if terr != nil {
				return nil, fmt.Errorf("子程序 %s 的参数 %s: %w", mh.Name, pt.Name, terr)
			}
			v := &VariableInfo{Name: pt.Name, DataType: dt, Flags: pt.Flags, UBound: pt.UBound, Comment: pt.Comment, Kind: "param"}
			if mm != nil {
				if k < len(mm.ParamID) {
					v.ID = mm.ParamID[k]
				}
				if k < len(mm.ParamT) {
					v.Tail = mm.ParamT[k]
				}
			}
			m.Parameters = append(m.Parameters, v)
		}
		for k, lt := range mh.Locals {
			dt, terr := resolveType(lt.TypeName, structsByName)
			if terr != nil {
				return nil, fmt.Errorf("子程序 %s 的局部变量 %s: %w", mh.Name, lt.Name, terr)
			}
			v := &VariableInfo{Name: lt.Name, DataType: dt, Flags: lt.Flags, UBound: lt.UBound, Comment: lt.Comment, Kind: "local"}
			if mm != nil {
				if k < len(mm.LocalID) {
					v.ID = mm.LocalID[k]
				}
				if k < len(mm.LocalT) {
					v.Tail = mm.LocalT[k]
				}
			}
			m.Variables = append(m.Variables, v)
		}
		if mm != nil && mm.Code != nil {
			m.Code = MethodCodeData{
				LineOffset: mm.Code.Line, BlockOffset: mm.Code.Blk, MethodRef: mm.Code.MRef,
				VariableRef: mm.Code.VRef, ConstantRef: mm.Code.CRef, ExpressionData: mm.Code.Expr,
			}
		}
		cs.Methods = append(cs.Methods, m)
		methodByID[m.ID] = m
	}
	for _, c := range cs.Classes {
		c.Methods = classOrder[c.ID]
	}
	return cs, nil
}

func txtFiles(list []string) []string {
	var out []string
	for _, p := range list {
		if strings.HasSuffix(strings.ToLower(p), ".txt") {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// loadMethodBodies 解析所有子程序代码段（此时名称环境已完整）。
func loadMethodBodies(src dirSrc, f *EFile, meta *dxMeta) error {
	env := buildTextEnv(f)
	auxByID := map[int32]*methodAux{}
	if b, err := src.get(dxMetaDir + "/" + dirAuxFile); err == nil {
		var ad auxDoc
		if err := json.Unmarshal(b, &ad); err != nil {
			return fmt.Errorf("解析 %s/%s 失败: %w", dxMetaDir, dirAuxFile, err)
		}
		for _, a := range ad.Methods {
			auxByID[a.ID] = a
		}
	}
	files := txtFiles(src.list(dxClassDir))
	var keep []string
	for _, p := range files {
		if !strings.HasSuffix(strings.ToLower(p), "_程序集信息.txt") {
			keep = append(keep, p)
		}
	}
	raws, err := src.getMany(keep)
	if err != nil {
		return err
	}
	byID := map[int32]*MethodInfo{}
	for _, m := range f.Code.Methods {
		byID[m.ID] = m
	}
	metaByID := map[int32]*dxMethodMeta{}
	if meta.Code != nil {
		for i := range meta.Code.Methods {
			metaByID[meta.Code.Methods[i].ID] = &meta.Code.Methods[i]
		}
	}
	unparsed := 0
	for i, p := range keep {
		mh, perr := parseMethodFile(string(raws[i]))
		if perr != nil {
			return fmt.Errorf("%s: %w", p, perr)
		}
		m, ok := byID[mh.ID]
		if !ok {
			continue
		}
		if mm := metaByID[mh.ID]; mm != nil {
			if len(mh.Params) != len(mm.ParamID) || len(mh.Locals) != len(mm.LocalID) {
				return fmt.Errorf("%s: 参数 %d→%d、局部变量 %d→%d；本工具不支持增删参数或局部变量"+
					"（请在易语言 IDE 里做），改名、改类型、改默认值可以",
					p, len(mm.ParamID), len(mh.Params), len(mm.LocalID), len(mh.Locals))
			}
		}
		// 该子程序的原始字节含文本表达不了的细节：txt 没被改过就按原件写回。
		if mm := metaByID[mh.ID]; mm != nil && mm.Code != nil && mm.TextCRC != 0 &&
			exprCRC(raws[i]) == mm.TextCRC {
			unparsed++
			continue
		}
		if strings.Contains(mh.Body, dirUnparsedMarker) {
			unparsed++
			continue
		}
		env.CurMethod, env.CurClass = m.ID, m.Class
		stmts, err := ParseStmtText(mh.Body, env)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		code, aerr := AssembleCode(stmts)
		if aerr != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p), aerr)
		}
		if auxByID[m.ID] != nil {
			auxByID[m.ID].apply(&code)
		}
		m.Code = code
	}
	_ = unparsed
	return nil
}


