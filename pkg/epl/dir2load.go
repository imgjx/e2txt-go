package epl

// 本文件实现目录源码包的反向重建：文本 → 模型 → 段字节 → .e。
// 每个实体的可编辑内容都来自文本，机器数据（ID/地址/原始载荷）来自 _结构/结构.json。

import (
	"fmt"
	"strconv"
	"path/filepath"
	"sort"
	"strings"
)

// dirImport 从目录源码包重建 .e。
func dirImport(src dirSrc) (*EFile, []byte, error) {
	var proj dxProjDoc
	if err := readJSONFrom(src, dxMetaDir+"/"+dxProjJSON, &proj); err != nil {
		return nil, nil, fmt.Errorf("读取 %s/%s 失败（不是有效的 e2txt 目录源码包）: %w", dxMetaDir, dxProjJSON, err)
	}
	meta := &dxMeta{Sections: proj.Sections, System: proj.System}
	if err := readJSONFrom(src, dxMetaDir+"/"+dxCodeJSON, &meta.Code); err != nil {
		meta.Code = nil
	}
	if err := readJSONFrom(src, dxMetaDir+"/"+dxResJSON, &meta.Res); err != nil {
		meta.Res = nil
	}

	// ---- 工程信息 ----
	infoText, err := src.get(dxInfoFile)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", dxInfoFile, err)
	}
	si, libs, err := parseInfo(string(infoText))
	if err != nil {
		return nil, nil, err
	}
	si.Unknown1, si.Unknown2, si.Tail = proj.System.U1, proj.System.U2, proj.System.Tail

	f := &EFile{SystemInfo: si, EncodingLanguage: si.Language}

	// ---- 资源段：常量 + 窗口 ----
	res, err := loadResourceFromDir(src, meta)
	if err != nil {
		return nil, nil, err
	}
	f.Resources = res

	// ---- 程序段 ----
	code, err := loadCodeFromDir(src, meta, libs, f)
	if err != nil {
		return nil, nil, err
	}
	f.Code = code

	// ---- 段表 ----
	for _, d := range meta.Sections {
		s := &Section{Name: d.Name, Key: d.Key, IsOptional: d.Opt, Raw: d.Raw,
			Extra: &RawSection{Name: d.Name, Key: d.Key, RawName: d.RawName, Data: d.Raw, IsOptional: d.Opt}}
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
	if len(f.Sections) == 0 {
		return nil, nil, fmt.Errorf("段表为空，无法重建")
	}

	// ---- 代码：先有名称环境，再解析语句 ----
	if f.Code != nil && len(f.Code.Methods) > 0 {
		if err := loadMethodBodies(src, f, meta); err != nil {
			return nil, nil, err
		}
	}

	out, err := MarshalDocument(f)
	if err != nil {
		return nil, nil, err
	}
	f2, err := Load(out)
	if err != nil {
		return nil, nil, fmt.Errorf("重建结果无法解析（源码包里有语法问题？）: %w", err)
	}
	return f2, out, nil
}

// loadResourceFromDir 从 常量.txt / 常量资源/ / 窗口/ 重建资源段。
func loadResourceFromDir(src dirSrc, meta *dxMeta) (*ResourceSection, error) {
	rs := &ResourceSection{}
	if meta.Res != nil {
		rs.Tail = meta.Res.Tail
	}

	// 常量
	if b, err := src.get(dxConstFile); err == nil {
		list, perr := parseConstants(string(b))
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", dxConstFile, perr)
		}
		if meta.Res != nil && len(list) != len(meta.Res.Consts) {
			return nil, fmt.Errorf("%s: 常量数量从 %d 变成 %d，本工具不支持增删常量（请在易语言 IDE 里做），改名和改值可以",
				dxConstFile, len(meta.Res.Consts), len(list))
		}
		byName := map[string]int{}
		for i := range list {
			byName[list[i].Name] = i
		}
		for i, ct := range list {
			var cm *dxConstMeta
			if meta.Res != nil {
				if i < len(meta.Res.Consts) && meta.Res.Consts[i].ID != 0 {
					cm = &meta.Res.Consts[i]
				} else if j, ok := byName[ct.Name]; ok && j < len(meta.Res.Consts) {
					cm = &meta.Res.Consts[j]
				}
			}
			c := &ConstantInfo{Name: ct.Name, Comment: ct.Comment}
			if cm != nil {
				c.ID, c.Tail = cm.ID, cm.Tail
				c.ValueSize = cm.ValueSize
			}
			if c.ID == 0 {
				c.ID = 0x18000000 // 占位，稍后重排
			}
			if ct.HasFlags {
				c.Flags = ct.Flags
			}
			typeName := ct.TypeName
			if err := applyConstValue(src, c, typeName, ct.Value, cm); err != nil {
				return nil, err
			}
			rs.Constants = append(rs.Constants, c)
		}
	}

	// 窗口
	if meta.Res != nil {
		names := src.list(dxFormDir)
		var txts []string
		for _, n := range names {
			if strings.HasSuffix(strings.ToLower(n), ".txt") {
				txts = append(txts, n)
			}
		}
		sort.Strings(txts)
		if len(txts) != len(meta.Res.Forms) {
			return nil, fmt.Errorf("%s: 窗口数量从 %d 变成 %d，本工具不支持增删窗口（请在易语言 IDE 里做）",
				dxFormDir, len(meta.Res.Forms), len(txts))
		}
		raws, rerr := src.getMany(txts)
		if rerr != nil {
			return nil, rerr
		}
		for fi := range meta.Res.Forms {
			fm := &meta.Res.Forms[fi]
			ft, perr := parseFormText(string(raws[fi]))
			if perr != nil {
				return nil, fmt.Errorf("%s: %w", txts[fi], perr)
			}
			form := &FormInfo{ID: fm.ID, MemoryAddr: fm.Mem, UnknownBeforeCls: fm.Unknown, Class: ft.Class, Name: ft.Name, Comment: ft.Comment}
			if form.Class == 0 {
				form.Class = fm.Class
			}
			start := 0
			if len(fm.Elems) > 0 && isWindowElemBody(fm.Elems[0].Body, ft.Name) {
				// 窗口自身的名字/备注在窗口头里（上面的 form.Name/Comment），
				// 这个表示「窗口」的载荷本身名称是空的，不要往里写。
				body := append([]byte(nil), fm.Elems[0].Body...)
				if ft.HasGeom {
					patchElemGeom(body, ft.L, ft.T, ft.W, ft.H)
				}
				form.Elements = append(form.Elements, &FormElement{ID: fm.Elems[0].ID, RawBody: body, DataType: bodyType(body)})
				start = 1
			}
			// 控件是按顺序与原载荷一一对应的：少一个会整体错位、多一个没有载荷可用。
			// 与其静默生成一个控件名与内容错开的窗口，不如直接报错说清楚。
			if want := len(fm.Elems) - start; want != len(ft.Elems) {
				return nil, fmt.Errorf("%s: 原有 %d 个控件，文本里是 %d 个；本工具不支持增删控件（请在易语言 IDE 里做），"+
					"只支持改名称、备注和位置大小", txts[fi], want, len(ft.Elems))
			}
			for ei, e := range ft.Elems {
				j := ei + start
				body := append([]byte(nil), fm.Elems[j].Body...)
				if t := bodyType(body); e.Type != 0 && e.Type != t {
					return nil, fmt.Errorf("%s: 控件 %q 写成 类型=%d，原类型是 %d；本工具不支持换控件类型（请在易语言 IDE 里做）",
						txts[fi], e.Name, e.Type, t)
				}
				body = patchElemTextIfChanged(body, e.Name, e.Comment)
				if e.HasGeom {
					patchElemGeom(body, e.L, e.T, e.W, e.H)
				}
				form.Elements = append(form.Elements, &FormElement{
					ID: fm.Elems[j].ID, RawBody: body, DataType: bodyType(body),
					Name: e.Name, Comment: e.Comment, IsMenu: bodyType(body) == 65539,
				})
			}
			rs.Forms = append(rs.Forms, form)
		}
	}
	return rs, nil
}

// isWindowElemBody 判断该控件载荷是不是窗口自身（类型 65537 且没有名字）。
func isWindowElemBody(body []byte, formName string) bool {
	if len(body) < 4 {
		return false
	}
	t := bodyType(body)
	if t != 65537 {
		return false
	}
	r := NewReader(body)
	r.ReadInt32()
	if len(body) < 24 {
		return false
	}
	r.ReadBytes(20)
	name := readCStrAt(r)
	return name == "" || name == formName
}

func bodyType(body []byte) int32 {
	if len(body) < 4 {
		return 0
	}
	return int32(uint32(body[0]) | uint32(body[1])<<8 | uint32(body[2])<<16 | uint32(body[3])<<24)
}

func readCStrAt(r *Reader) string {
	start := r.Pos
	for r.Pos < len(r.Data) {
		if r.Data[r.Pos] == 0 {
			s := string(r.Data[start:r.Pos])
			r.Pos++
			return s
		}
		r.Pos++
	}
	return ""
}

// applyConstValue 按文本里的类型词填充常量值。
func applyConstValue(src dirSrc, c *ConstantInfo, typeName, val string, cm *dxConstMeta) error {
	switch typeName {
	case "", "空":
		c.Value, c.ValueKind = nil, "null"
	case "数值":
		c.Value, c.ValueKind = parseFloatLoose(val), "number"
	case "逻辑":
		c.Value, c.ValueKind = val == "真" || val == "true", "bool"
	case "日期":
		c.Value, c.ValueKind = parseFloatLoose(val), "date"
	case "文本":
		s, err := unquoteText(val)
		if err != nil {
			return fmt.Errorf("常量 %s 的文本值不合法: %w", c.Name, err)
		}
		c.Value, c.ValueKind = s, "string"
	case "图片", "声音", "资源":
		p := strings.TrimSpace(val)
		p = strings.TrimPrefix(normRel(p), "./")
		raw, err := src.get(p)
		if err != nil {
			return fmt.Errorf("读取资源常量 %q 失败（%s）: %w", c.Name, p, err)
		}
		c.Value, c.ValueKind = raw, "resource"
		kind := uint32(2)
		if typeName == "声音" {
			kind = 3
		}
		if cm == nil || cm.ID == 0 {
			c.ID = int32(kind<<28) | (c.ID & 0x0FFFFFFF)
		}
	default:
		return fmt.Errorf("常量 %s 的类型 %q 不认识", c.Name, typeName)
	}
	_ = filepath.Separator
	return nil
}

func parseFloatLoose(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}
