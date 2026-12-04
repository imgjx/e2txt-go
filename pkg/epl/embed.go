package epl

import (
	"encoding/base64"
	"strings"
)

// 本文件让单文件 .e.txt 与目录模式一样「自包含」：
// 文本尾部附一段注释形式的原始工程 base64，反写时直接读取它，
// 不再依赖旁边是否存在同名 .e 文件。AI 修改 txt 时可忽略这段注释。

const (
	embedBegin = "' @e2txt:原始工程base64:开始@"
	embedEnd   = "' @e2txt:原始工程base64:结束@"
	embedTitle = "' ============ 原始工程 base64（e2txt 自包含反写数据，编辑时可忽略）============"
)

// GenerateTextFull 生成完整自包含的源码文本：可读源码 + 原始工程 base64。
// original 为空时退化为普通 GenerateText。
func GenerateTextFull(f *EFile, original []byte) string {
	text := GenerateText(f)
	if len(original) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("\n")
	b.WriteString(embedTitle)
	b.WriteByte('\n')
	b.WriteString(embedBegin)
	b.WriteByte('\n')
	enc := base64.StdEncoding.EncodeToString(original)
	for i := 0; i < len(enc); i += 100 {
		end := i + 100
		if end > len(enc) {
			end = len(enc)
		}
		b.WriteString("' ")
		b.WriteString(enc[i:end])
		b.WriteByte('\n')
	}
	b.WriteString(embedEnd)
	b.WriteByte('\n')
	return b.String()
}

// ExtractOriginalFromText 从自包含源码文本中提取原始 .e 字节。
// 没有嵌入块时返回 nil, false。
func ExtractOriginalFromText(text string) ([]byte, bool) {
	i := strings.Index(text, embedBegin)
	j := strings.Index(text, embedEnd)
	if i < 0 || j < 0 || j <= i {
		return nil, false
	}
	body := text[i+len(embedBegin) : j]
	var b strings.Builder
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "'") {
			line = strings.TrimSpace(line[1:])
		}
		b.WriteString(line)
	}
	data, err := base64.StdEncoding.DecodeString(b.String())
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}
