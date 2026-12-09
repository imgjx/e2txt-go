package epl

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// 本文件实现「单文件模式」：把整个工程装进一个 .e.txt。
//
// 与旧版不同，这里不再内嵌原始 .e 的 base64（那只是把原文件抄一份，等于假装做了转换），
// 而是把目录模式的同一套权威内容串成一个文本包：
//   - 结构元数据（JSON）：段表/系统信息/支持库/程序集/子程序/变量/类型/DLL/常量/窗口/辅助流
//   - 子程序源码：可读的 .子程序 文本，反写时按语句重新汇编成字节码
//   - 二进制常量资源：图片/声音等，一段资源一段 base64（这类东西本来就只能是二进制）
//
// 因此 txt2e 是「从文本真实重建」：遍历各段 → 解析语句 → 汇编字节码 → 重新编码 .e。
// 未改动工程时结果与原件逐字节一致；改了哪句，产物就跟着变。
//
// 文本格式（每段一行头 + 定长内容 + 结束标记）：
//
//	' @e2txt:file:<相对路径>	<字节数>
//	<原样内容>
//	' @e2txt:end
//
//	' @e2txt:b64:<相对路径>	<base64长度>
//	' <base64 每行 100 字符>
//	' @e2txt:end

const (
	bundleTag      = "' @e2txt:"
	bundleFileTag  = bundleTag + "file:"
	bundleB64Tag   = bundleTag + "b64:"
	bundleEndTag   = bundleTag + "end"
	bundleTitle    = "' ============ e2txt 单文件源码包 v2 ============"
	bundleExplan   = "' 结构数据 + 全部源码 + 二进制资源，一个 txt 装下整个工程；反写由文本真实重建，不是复制原件。"
	bundleEditHint = "' 改代码：找「程序集/」开头的段，里面的 .子程序 部分直接改语句即可（缩进 4 空格）。"
)

// PackText 把工程打包成单文件文本（自包含、可反写）。
func PackText(f *EFile, original []byte) (string, error) {
	sink := newMemSink()
	if _, err := dirExport(f, sink); err != nil {
		return "", err
	}
	keys := make([]string, 0, len(sink.files))
	for k := range sink.files {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, ni := bundleRank(keys[i])
		rj, nj := bundleRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return ni < nj
	})

	var b bytes.Buffer
	b.WriteString(bundleTitle)
	b.WriteByte('\n')
	b.WriteString(bundleExplan)
	b.WriteByte('\n')
	b.WriteString(bundleEditHint)
	b.WriteByte('\n')
	b.WriteString("' 反写：e2txt-go -mode txt2e <本文件> [-dst 输出.e]\n")
	b.WriteByte('\n')

	for _, k := range keys {
		data := sink.files[k]
		if sink.bins[k] {
			enc := base64.StdEncoding.EncodeToString(data)
			fmt.Fprintf(&b, "%s%s\t%d\n", bundleB64Tag, k, len(data))
			for i := 0; i < len(enc); i += 100 {
				end := i + 100
				if end > len(enc) {
					end = len(enc)
				}
				b.WriteString("' ")
				b.WriteString(enc[i:end])
				b.WriteByte('\n')
			}
		} else {
			fmt.Fprintf(&b, "%s%s\t%d\n", bundleFileTag, k, len(data))
			b.Write(data)
			if !bytes.HasSuffix(data, []byte("\n")) {
				b.WriteByte('\n')
			}
		}
		b.WriteString(bundleEndTag)
		b.WriteByte('\n')
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// bundleRank 决定单文件包里各段的先后顺序：说明/结构/资源在前，源码在后。
func bundleRank(rel string) (int, string) {
	switch {
	case rel == dxManifest:
		return 0, rel
	case rel == dxInfoFile:
		return 1, rel
	case rel == dxConstFile || rel == dxGlobals:
		return 2, rel
	case strings.HasPrefix(rel, dxMetaDir+"/"):
		return 3, rel
	case strings.HasPrefix(rel, dxResDir+"/"):
		return 4, rel
	case strings.HasPrefix(rel, dxTypeDir+"/"):
		return 5, rel
	case strings.HasPrefix(rel, dxDllDir+"/"):
		return 6, rel
	case strings.HasPrefix(rel, dxFormDir+"/"):
		return 7, rel
	default:
		return 8, rel
	}
}

// UnpackText 解析单文件包为内存目录；不是新版单文件包时返回 false。
// 段边界以结束标记行为准，段头里的字节数只作校验：这样手改代码后长度变了也能正常反写。
func UnpackText(text string) (*memSrc, bool) {
	files := map[string][]byte{}
	pos := 0
	for {
		lineStart := nextBundleHeader(text, pos)
		if lineStart < 0 {
			break
		}
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			break
		}
		header := text[lineStart+len(bundleTag) : lineStart+lineEnd]
		bodyStart := lineStart + lineEnd + 1

		switch {
		case strings.HasPrefix(header, "file:"):
			rel, n := splitBundleHeader(header[len("file:"):])
			bodyEnd := findBundleEndLine(text, bodyStart)
			if bodyEnd < 0 {
				return nil, false
			}
			raw := text[bodyStart:bodyEnd]
			switch {
			case n > 0 && len(raw) == n:
				files[rel] = []byte(raw)
			case n > 0 && len(raw)+1 == n:
				files[rel] = []byte(raw + "\n")
			default:
				// 手改过：按文本行处理，丢掉段尾补的那个换行
				files[rel] = []byte(strings.TrimSuffix(raw, "\n"))
			}
			pos = skipBundleEnd(text, bodyEnd)
		case strings.HasPrefix(header, "b64:"):
			rel, _ := splitBundleHeader(header[len("b64:"):])
			bodyEnd := findBundleEndLine(text, bodyStart)
			if bodyEnd < 0 {
				return nil, false
			}
			raw, err := base64.StdEncoding.DecodeString(collectBase64(text[bodyStart:bodyEnd]))
			if err != nil {
				return nil, false
			}
			files[rel] = raw
			pos = skipBundleEnd(text, bodyEnd)
		default:
			pos = bodyStart
		}
	}
	if len(files) == 0 {
		return nil, false
	}
	return &memSrc{files: files}, true
}

// nextBundleHeader 找到下一个独占行首的段头位置。
func nextBundleHeader(text string, pos int) int {
	for {
		i := strings.Index(text[pos:], bundleTag)
		if i < 0 {
			return -1
		}
		p := pos + i
		if p == 0 || text[p-1] == '\n' {
			return p
		}
		pos = p + len(bundleTag)
	}
}

// findBundleEndLine 找到内容区之后「独占一行的结束标记」的位置；返回其行首。
func findBundleEndLine(text string, pos int) int {
	for {
		i := strings.Index(text[pos:], bundleEndTag)
		if i < 0 {
			return -1
		}
		p := pos + i
		if p == 0 || text[p-1] == '\n' {
			if p-1 < pos {
				// 段内容为空：结束标记紧跟在段头后面
				return pos
			}
			return p - 1 // 指向结束标记前的换行，内容区不含它
		}
		pos = p + len(bundleEndTag)
	}
}

// splitBundleHeader 拆出「相对路径」与段头里记录的字节数（可能为 0）。
func splitBundleHeader(spec string) (string, int) {
	if tab := strings.LastIndexByte(spec, '\t'); tab > 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(spec[tab+1:])); err == nil && n > 0 {
			return normRel(strings.TrimSpace(spec[:tab])), n
		}
		return normRel(strings.TrimSpace(spec[:tab])), 0
	}
	return normRel(strings.TrimSpace(spec)), 0
}

// collectBase64 把每行前的注释符号去掉，拼成一段 base64。
func collectBase64(body string) string {
	var b strings.Builder
	for _, ln := range strings.Split(body, "\n") {
		ln = strings.TrimSpace(ln)
		ln = strings.TrimPrefix(ln, "'")
		b.WriteString(strings.TrimSpace(ln))
	}
	return b.String()
}

// skipBundleEnd 跳过结束标记行，返回下一段起点。
func skipBundleEnd(text string, pos int) int {
	i := strings.Index(text[pos:], bundleEndTag)
	if i < 0 {
		return len(text)
	}
	j := pos + i + len(bundleEndTag)
	if k := strings.IndexByte(text[j:], '\n'); k >= 0 {
		return j + k + 1
	}
	return len(text)
}

// UnpackTextToBytes 由单文件文本真实重建 .e 字节。
func UnpackTextToBytes(text string) ([]byte, bool) {
	src, ok := UnpackText(text)
	if !ok {
		return nil, false
	}
	_, data, err := loadFromSource(*src)
	if err != nil {
		return nil, false
	}
	return data, true
}

// WriteMemSrc 把单文件包里的内容落盘成目录源码包。
func WriteMemSrc(src *memSrc, dir string) (int, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	n := 0
	for rel, data := range src.files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return n, err
		}
		if err := os.WriteFile(p, data, 0644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
