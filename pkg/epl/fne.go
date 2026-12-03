package epl

import (
	"encoding/binary"
	"errors"
	"strings"

	"e2txt-go/pkg/gbk"
)

// 本文件静态解析易语言支持库文件（.fne / .fnr，本质是 32 位 Windows PE DLL），
// 直接提取「命令序号 -> 命令名」表，无需在 Windows 上 LoadLibrary 调用 GetNewInf。
//
// 原理：
//   .fne 内编译期静态存放了一个 LIB_INFO 结构，其首个字段 m_dwLibFormatVer
//   固定为 LIB_FORMAT_VER = 20000101 = 0x01312D65，可据此在 .rdata 中定位。
//   LIB_INFO 的 m_nCmdCount（+100）与 m_pBeginCmdInfo（+104）指向 CMD_INFO 数组，
//   每个 CMD_INFO 首字段 m_szName 是指向 GBK 命令名的指针。
//   CMD_INFO 数组下标即 .e 字节码里引用的「命令号」，二者一一对应。
//
// PE 中这些指针既可能是 RVA（相对映像基址），也可能是 VA（ImageBase+RVA），
// 解析时对每种候选做探测，取落在有效节内且能读出合法 GBK 名称的解释。

const (
	fneLibFormatVer = uint32(0x01312D65) // LIB_FORMAT_VER = 20000101
	fneCmdInfoSize  = 36                 // x86 CMD_INFO 结构大小
)

// FneLib 是从一个 .fne/.fnr 提取出的支持库命令表。
type FneLib struct {
	Name     string            // 支持库中文名（来自 LIB_INFO.m_szName）
	Guid     string            // GUID（来自 m_szGuid）
	FileName string            // 文件名（外部传入）
	Commands map[int32]string  // 命令序号 -> 中文命令名
	Count    int               // 命令总数 m_nCmdCount

	// 解析状态：ok=正常；其它值表示该库不是标准 LIB_INFO 格式，
	// 此时不报错、不中断，而是给出可读诊断（命令表为空或部分）。
	Status string // ok | upx-packed | nonstandard | no-libinfo
	Reason string // 人类可读的原因说明
}

// peImage 保存解析 PE 所需的节表信息。
type peImage struct {
	data       []byte
	imageBase  uint32
	sections   []peSection
}

type peSection struct {
	name       string // 节名（如 .text / .data / .rdata）
	virtAddr   uint32 // 节 RVA
	virtSize   uint32 // 节虚拟大小
	rawOffset  uint32 // 节在文件中的偏移
	rawSize    uint32 // 节在文件中的大小
}

func (im *peImage) u16(off int) uint16 {
	if off < 0 || off+2 > len(im.data) { return 0 }
	return binary.LittleEndian.Uint16(im.data[off:])
}
func (im *peImage) u32(off int) uint32 {
	if off < 0 || off+4 > len(im.data) { return 0 }
	return binary.LittleEndian.Uint32(im.data[off:])
}

// rvaToOffset 把 RVA 转换为文件偏移。
func (im *peImage) rvaToOffset(rva uint32) (int, bool) {
	for _, s := range im.sections {
		size := s.virtSize
		if s.rawSize > size { size = s.rawSize }
		if rva >= s.virtAddr && rva < s.virtAddr+size {
			off := int(s.rawOffset + (rva - s.virtAddr))
			if off >= 0 && off < len(im.data) { return off, true }
		}
	}
	return 0, false
}

// fileOffToRVA 把文件偏移转换回 RVA。
func (im *peImage) fileOffToRVA(off int) (uint32, bool) {
	for _, s := range im.sections {
		if off >= int(s.rawOffset) && off < int(s.rawOffset+s.rawSize) {
			return s.virtAddr + uint32(off-int(s.rawOffset)), true
		}
	}
	return 0, false
}

// sectionName 返回给定 RVA 所在节的名称。
func (im *peImage) sectionName(rva uint32) string {
	for _, s := range im.sections {
		size := s.virtSize
		if s.rawSize > size { size = s.rawSize }
		if rva >= s.virtAddr && rva < s.virtAddr+size { return s.name }
	}
	return ""
}

// cstringAt 从文件偏移读一个以 NUL 结尾的 GBK/ASCII 字符串。
func (im *peImage) cstringAt(off int, max int) string {
	if off < 0 || off >= len(im.data) { return "" }
	end := off
	limit := off + max
	if limit > len(im.data) { limit = len(im.data) }
	for end < limit && im.data[end] != 0 { end++ }
	return gbk.Decode(im.data[off:end])
}

// readPE 解析 DOS/PE 头，建立节表。
func readPE(data []byte) (*peImage, error) {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return nil, errors.New("不是有效的 PE/DLL 文件（缺少 MZ 头）")
	}
	peOff := int(binary.LittleEndian.Uint32(data[0x3C:]))
	if peOff <= 0 || peOff+24 > len(data) || string(data[peOff:peOff+4]) != "PE\x00\x00" {
		return nil, errors.New("缺少 PE 签名")
	}
	im := &peImage{data: data}
	numSections := int(im.u16(peOff + 6))
	optSize := int(im.u16(peOff + 20))
	optOff := peOff + 24
	if optOff+optSize > len(data) { return nil, errors.New("可选头越界") }
	magic := im.u16(optOff)
	var imageBase uint32
	switch magic {
	case 0x10b: // PE32
		imageBase = im.u32(optOff + 28)
	case 0x20b: // PE32+
		imageBase = uint32(im.u64(optOff + 24))
	default:
		return nil, errors.New("未知的可选头 magic")
	}
	im.imageBase = imageBase
	secOff := optOff + optSize
	for i := 0; i < numSections; i++ {
		o := secOff + i*40
		if o+40 > len(data) { break }
		im.sections = append(im.sections, peSection{
			name:      strings.TrimRight(string(im.data[o:o+8]), "\x00"),
			virtAddr:  im.u32(o + 12),
			virtSize:  im.u32(o + 8),
			rawSize:   im.u32(o + 16),
			rawOffset: im.u32(o + 20),
		})
	}
	return im, nil
}

func (im *peImage) u64(off int) uint64 {
	if off < 0 || off+8 > len(im.data) { return 0 }
	return binary.LittleEndian.Uint64(im.data[off:])
}

// ptrCString 尝试把一个指针值（RVA 或 VA）解析为可读 GBK 字符串。
func (im *peImage) ptrCString(ptr uint32) string {
	cands := []uint32{ptr} // RVA 解释
	if ptr >= im.imageBase { cands = append(cands, ptr-im.imageBase) } // VA 解释
	for _, rva := range cands {
		if off, ok := im.rvaToOffset(rva); ok {
			s := im.cstringAt(off, 256)
			if s != "" && validCmdName(s) { return s }
		}
	}
	return ""
}

// validCmdName 粗判一个字符串是否像命令名（排除二进制乱码）。
func validCmdName(s string) bool {
	if s == "" || len(s) > 64 { return false }
	for _, r := range s {
		if r == 0 { return false }
		// 允许中日韩文字、ASCII 可见字符、常见符号
		if r < 0x20 && r != '\t' { return false }
	}
	return true
}

// readPtr 按 candidate RVA 读取一个 4 字节值（返回原始 uint32）。
func (im *peImage) readStructField(libOff int, fieldOff int) uint32 {
	return im.u32(libOff + fieldOff)
}

// LoadFne 静态解析 .fne/.fnr 字节，提取命令表。
//
// 对标准 LIB_INFO 库返回完整命令表；对非标准库（UPX 加壳、Lua 驱动、
// Delphi 编译、纯 IDE 插件等）不视为致命错误，而是返回带 Status/Reason
// 的 FneLib，命令表为空或部分，便于上层展示诊断而非直接失败。
func LoadFne(data []byte, fileName string) (*FneLib, error) {
	lib := &FneLib{FileName: fileName, Commands: map[int32]string{}}
	im, err := readPE(data)
	if err != nil {
		// 连 PE 都不是：保留错误（真正的无效文件）
		return nil, err
	}

	// 先识别 UPX 壳（节名 UPX0/UPX1 + UPX! 标记）。加壳文件的结构被压缩，
	// 静态解析必然失败，直接给出明确诊断，避免误导为“格式错误”。
	if isUpxPacked(im) {
		lib.Status = "upx-packed"
		lib.Reason = "该库为 UPX 加壳，需先脱壳（upx -d）才能静态解析命令表"
		lib.Name = guessLibName(im)
		return lib, nil
	}

	// 扫描 LIB_INFO.m_dwLibFormatVer magic。
	//
	// 注意：不能取第一个命中就用。真实 .fne 中该常量往往先出现在 .text
	// 代码段（编译器生成的版本比较指令），真正的 LIB_INFO 在 .data/.rdata。
	// 原实现取首个命中并 break，会把代码段误判成库信息，解出 0 条命令。
	// 这里遍历全部候选并打分，选库名可读、命令表可解析的最优项。
	magicBytes := []byte{0x65, 0x2D, 0x31, 0x01} // 0x01312D65 little-endian
	libOff := -1
	bestScore := -1
	for i := 0; i+4 <= len(data); i++ {
		if data[i] != magicBytes[0] || data[i+1] != magicBytes[1] ||
			data[i+2] != magicBytes[2] || data[i+3] != magicBytes[3] {
			continue
		}
		if i+108 > len(data) { continue }
		name := im.ptrCString(im.u32(i + 36))
		count := int32(im.u32(i + 100))
		// 硬条件：库名可读、命令数合理。count==0 是合法的（.fnr 运行时库
		// 或纯类库会把命令表剥离），不能因此排除。
		if name == "" || count < 0 || count > 100000 { continue }
		score := 3
		if im.ptrCString(im.u32(i+4)) != "" { score++ } // GUID 可读
		if rva, ok := im.fileOffToRVA(i); ok && im.sectionName(rva) == ".text" {
			score -= 2 // 代码段的常量是误命中
		}
		if count > 0 {
			if base, ok := im.commandArrayOffset(im.u32(i + 104)); ok &&
				im.ptrCString(im.u32(base)) != "" {
				score += 4
			}
		}
		if score > bestScore {
			bestScore = score
			libOff = i
		}
	}
	if libOff < 0 {
		// 无标准 LIB_INFO：尝试提取可读库名，给出非标准格式诊断。
		lib.Status = "nonstandard"
		lib.Name = guessLibName(im)
		lib.Reason = "未找到标准 LIB_INFO（magic 0x01312D65）；该库可能是非标准格式" +
			"（Lua 驱动 / Delphi 编译 / IDE 插件），无法静态提取命令表"
		return lib, nil
	}

	lib.Status = "ok"
	lib.Name = im.ptrCString(im.readStructField(libOff, 36))
	lib.Guid = im.ptrCString(im.readStructField(libOff, 4))

	cmdCount := int32(im.readStructField(libOff, 100))
	if cmdCount <= 0 || cmdCount > 100000 { return lib, nil } // 无命令，仍返回库名
	lib.Count = int(cmdCount)

	cmdPtr := im.readStructField(libOff, 104) // m_pBeginCmdInfo
	// 解析 CMD_INFO 数组基址的文件偏移。
	baseOff, ok := im.commandArrayOffset(cmdPtr)
	if !ok { return lib, nil }

	for i := int32(0); i < cmdCount; i++ {
		entryOff := baseOff + int(i)*fneCmdInfoSize
		if entryOff+fneCmdInfoSize > len(data) { break }
		namePtr := im.u32(entryOff) // m_szName
		name := im.ptrCString(namePtr)
		if validCommandName(name) { lib.Commands[i] = name }
	}
	return lib, nil
}

// isUpxPacked 判断是否为 UPX 加壳文件：存在 UPX0/UPX1 节且有 UPX! 标记。
func isUpxPacked(im *peImage) bool {
	hasUpxSec := false
	for _, s := range im.sections {
		if strings.HasPrefix(strings.ToUpper(s.name), "UPX") { hasUpxSec = true; break }
	}
	if !hasUpxSec { return false }
	return indexBytes(im.data, []byte("UPX!")) >= 0
}

// indexBytes 在字节片中查找子串，返回下标，找不到返回 -1。
func indexBytes(data, sub []byte) int {
	if len(sub) == 0 || len(data) < len(sub) { return -1 }
	for i := 0; i+len(sub) <= len(data); i++ {
		matched := true
		for j := range sub {
			if data[i+j] != sub[j] { matched = false; break }
		}
		if matched { return i }
	}
	return -1
}

// guessLibName 在无法定位 LIB_INFO 时确定库名，优先级：
// PE 版本信息（ProductName/FileDescription）> 数据段中文串猜测 > 文件名。
func guessLibName(im *peImage) string {
	if v := versionInfoName(im); v != "" { return v }
	if g := scanCjkLibName(im); g != "" { return g }
	return ""
}

// versionInfoName 从 PE 的 VS_VERSIONINFO 资源里提取 ProductName / FileDescription。
// 非标准库没有 LIB_INFO，但版本资源往往有正确的产品名（如 Exui/jedi/VCLBase）。
func versionInfoName(im *peImage) string {
	for _, key := range []string{"ProductName", "FileDescription"} {
		kb := encodeUTF16LE(key)
		for p := indexBytes(im.data, kb); p >= 0; {
			block := p - 6 // String 块头：wLength/wValueLength/wType 各 2 字节
			if block >= 0 && block+6 <= len(im.data) {
				wLength := int(binary.LittleEndian.Uint16(im.data[block:]))
				wValueLen := int(binary.LittleEndian.Uint16(im.data[block+2:]))
				if wValueLen > 0 && wValueLen < 200 && wLength > 0 && wLength < 4096 {
					valpos := p + len(kb) + 2 // 跳过 key 结尾的 NUL
					if rel := valpos - block; rel%4 != 0 {
						valpos += 4 - rel%4
					}
					if valpos+wValueLen*2 <= len(im.data) {
						var sb strings.Builder
						ok := true
						for i := 0; i < wValueLen; i++ {
							r := rune(binary.LittleEndian.Uint16(im.data[valpos+i*2:]))
							if r == 0 { break } // 字符串值以 NUL 结尾，遇到即止
							if r < 32 { ok = false; break }
							sb.WriteRune(r)
						}
						s := strings.TrimSpace(sb.String())
						if ok && s != "" { return s }
					}
				}
			}
			// 从当前命中之后继续搜索，绝对定位下一个候选
			next := indexBytes(im.data[p+1:], kb)
			if next < 0 { break }
			p = p + 1 + next
		}
	}
	return ""
}

// encodeUTF16LE 把 ASCII 字符串编码成 UTF-16LE 字节。
func encodeUTF16LE(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

// scanCjkLibName 在数据段中扫描连续 GBK 中文串，取一个最像“库名”的。
func scanCjkLibName(im *peImage) string {
	for _, s := range im.sections {
		up := strings.ToUpper(s.name)
		if s.name == ".text" || strings.HasPrefix(up, "UPX") { continue }
		start := int(s.rawOffset)
		end := start + int(s.rawSize)
		if start >= len(im.data) { continue }
		if end > len(im.data) { end = len(im.data) }
		seg := im.data[start:end]
		pos := 0
		for pos < len(seg) {
			for pos < len(seg) && seg[pos] == 0 { pos++ }
			begin := pos
			for pos < len(seg) && seg[pos] != 0 { pos++ }
			raw := seg[begin:pos]
			if len(raw) < 6 || len(raw) > 60 { continue }
			str := gbk.Decode(raw)
			cjk, total := 0, 0
			for _, r := range str {
				total++
				if r >= 0x4E00 && r <= 0x9FFF { cjk++ }
			}
			if total > 0 && cjk >= 3 && cjk*2 >= total { return str }
		}
	}
	return ""
}

// commandArrayOffset 把 CMD_INFO 数组指针转换为文件偏移。
func (im *peImage) commandArrayOffset(ptr uint32) (int, bool) {
	cands := []uint32{ptr}
	if ptr >= im.imageBase { cands = append(cands, ptr-im.imageBase) }
	for _, rva := range cands {
		if off, ok := im.rvaToOffset(rva); ok {
			// 校验：首个 CMD_INFO.m_szName 应能解析出命令名
			if off+fneCmdInfoSize <= len(im.data) {
				name := im.ptrCString(im.u32(off))
				if name != "" { return off, true }
			}
		}
	}
	return 0, false
}

// libCmdTablesFromFne 全局注册：由外部 .fne 载入的命令表，按多种键索引。
var fneLibs []*FneLib

// RegisterFne 注册一个或多个 .fne 解析出的库，供命令名还原使用。
func RegisterFne(libs ...*FneLib) { fneLibs = append(fneLibs, libs...) }

// ResetFne 清空已注册的 .fne 库（用于测试或重复加载）。
func ResetFne() { fneLibs = nil }

// validCommandName 判断从支持库读出的命令名是否可用。
// 部分支持库（如 commobj/sqlite3/iext3 等）把未命名或保留的命令槽
// 在 DLL 内直接写成字面 "???"，若原样输出会在解包文本中形成看似乱码的内容。
// 这类占位名一律视为无效，交由上层退化为「库名.命令#N」占位。
func validCommandName(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" { return false }
	for _, r := range s {
		if r == '?' || r == '？' || r == ' ' || r == '\t' { continue }
		return true
	}
	return false
}

// lookupFneCommand 从已注册 .fne 库中按命令号查命令名。
func lookupFneCommand(lib *LibraryRef, methodID int32) string {
	if lib == nil || len(fneLibs) == 0 { return "" }
	guid := strings.ToLower(strings.TrimSpace(lib.GuidString))
	name := strings.TrimSpace(lib.Name)
	file := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(lib.FileName, ".fnr"), ".fne"))
	for _, fl := range fneLibs {
		matched := false
		if fl.Guid != "" && guid != "" && strings.EqualFold(fl.Guid, guid) { matched = true }
		if !matched && fl.Name != "" && fl.Name == name { matched = true }
		if !matched && fl.FileName != "" {
			fbase := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(fl.FileName, ".fnr"), ".fne"))
			if fbase == file { matched = true }
		}
		if matched {
			if v, ok := fl.Commands[methodID]; ok && validCommandName(v) { return v }
		}
	}
	return ""
}
