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
	if _, err := os.Stat(filepath.Join(dir, dirSourceB64)); err != nil {
		t.Fatalf("缺少自包含原始工程: %v", err)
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
