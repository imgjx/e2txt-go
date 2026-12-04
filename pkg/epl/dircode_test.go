package epl

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResourceBase64RoundTrip(t *testing.T) {
	raw := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE, 'A', 'B', 'C'}
	s := encodeResource(raw)
	if !strings.HasPrefix(s, resourceMarker) {
		t.Fatalf("资源标记错误: %s", s)
	}
	got, ok := DecodeResource(s)
	if !ok {
		t.Fatal("DecodeResource 未能识别资源标记")
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("资源还原不一致: % X vs % X", got, raw)
	}
	if _, ok := DecodeResource("普通文本"); ok {
		t.Fatal("普通文本不应被识别为资源")
	}
}

func TestSelfContainedTextRoundTrip(t *testing.T) {
	// 用合成的最小工程 + 含二进制的原始字节，避免依赖外部样本。
	f := &EFile{Code: &CodeSection{}}
	original := []byte{0x43, 0x4E, 0x57, 0x54, 0x45, 0x50, 0x52, 0x47, 0x00, 0xFF, 0xFE}
	text := GenerateTextFull(f, original)
	if !strings.Contains(text, embedBegin) || !strings.Contains(text, embedEnd) {
		t.Fatal("自包含文本缺少原始工程 base64 嵌入块")
	}
	got, ok := ExtractOriginalFromText(text)
	if !ok {
		t.Fatal("提取内嵌原始工程失败")
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("内嵌原始工程字节不一致: %d vs %d", len(got), len(original))
	}
	// 普通文本（无嵌入块）应安全返回 false
	if _, ok := ExtractOriginalFromText(".子程序 测试\n"); ok {
		t.Fatal("无嵌入块的文本不应提取出原始工程")
	}
}

func TestValidCommandName(t *testing.T) {
	for _, bad := range []string{"", "   ", "???", "？？", "? ? ?"} {
		if validCommandName(bad) {
			t.Errorf("占位名不应有效: %q", bad)
		}
	}
	for _, good := range []string{"延时", "LoadBmp", "取文本_?"} {
		if !validCommandName(good) {
			t.Errorf("有效命令名被误判: %q", good)
		}
	}
}

func TestDirUnpackAndBuild(t *testing.T) {
	f := loadSample(t)
	original, err := os.ReadFile(samplePath)
	if err != nil {
		t.Skipf("样本不可用: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "src.e.dir")
	n, err := DirUnpack(f, original, dir)
	if err != nil {
		t.Fatalf("DirUnpack 失败: %v", err)
	}
	if n < 2 {
		t.Fatalf("目录文件过少: %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, dirSourceE)); err != nil {
		t.Fatalf("缺少自包含原始工程: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, dirSourceB64Legacy)); err == nil {
		t.Fatal("目录模式不应再写出 base64 原始工程")
	}
	files, err := ListTextFiles(dir)
	if err != nil || len(files) == 0 {
		t.Fatalf("列出文本文件失败: %v (%d)", err, len(files))
	}

	// 从目录读回并校验字节级无损
	g, data, err := DirLoad(dir)
	if err != nil {
		t.Fatalf("DirLoad 失败: %v", err)
	}
	if !bytes.Equal(data, original) {
		t.Fatal("目录内原始工程字节不一致")
	}
	if g.Code == nil || len(g.Code.Methods) != len(f.Code.Methods) {
		t.Fatal("读回工程子程序数不一致")
	}

	// 目录 → 单文件文本
	text, err := DirToText(dir)
	if err != nil {
		t.Fatalf("DirToText 失败: %v", err)
	}
	if text == "" {
		t.Fatal("目录转单文件文本为空")
	}
}
