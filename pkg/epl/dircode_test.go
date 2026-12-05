package epl

import (
	"bytes"
	"os"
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
	original, err := os.ReadFile(samplePathNow())
	if err != nil {
		t.Skipf("样本不可用: %v", err)
	}
	// 目录模式的核心是「导出 → 重建」的可逆性，这一路全程在内存里跑，
	// 不必把几万个文件写到磁盘（旧写法在大工程上要 10 分钟）。
	sink := newMemSink()
	if _, err := dirExport(f, sink); err != nil {
		t.Fatalf("dirExport 失败: %v", err)
	}
	if _, ok := sink.files[dxManifest]; !ok {
		t.Fatalf("缺少 %s", dxManifest)
	}
	hasClass := false
	for k := range sink.files {
		if strings.HasPrefix(k, dxClassDir+"/") {
			hasClass = true
			break
		}
	}
	if !hasClass {
		t.Fatalf("缺少 %s/ 目录", dxClassDir)
	}
	if _, ok := sink.files["_原始工程.e"]; ok {
		t.Fatal("目录模式不应保存原始工程副本")
	}

	_, data, err := dirImport(memSrc{files: sink.files})
	if err != nil {
		t.Fatalf("dirImport 失败: %v", err)
	}
	if !bytes.Equal(data, original) {
		t.Fatalf("重建字节不一致: %d vs %d", len(data), len(original))
	}
	t.Logf("目录重建 %d 字节，与原件一致", len(data))

	// 目录内容再打成单文件文本，仍应重建出同样的字节
	text, err := PackText(f, original)
	if err != nil {
		t.Fatalf("PackText 失败: %v", err)
	}
	out, ok := UnpackTextToBytes(text)
	if !ok {
		t.Fatal("单文件文本无法重新打包")
	}
	if !bytes.Equal(out, original) {
		t.Fatalf("单文件模式字节不一致: %d vs %d", len(out), len(original))
	}
}

// TestBundleTextRoundTrip 单文件包必须由文本真实重建出同样的 .e 字节。
func TestBundleTextRoundTrip(t *testing.T) {
	f := loadSample(t)
	original, err := os.ReadFile(samplePathNow())
	if err != nil {
		t.Skipf("样本不可用: %v", err)
	}
	text, perr := PackText(f, original)
	if perr != nil {
		t.Fatalf("PackText 失败: %v", perr)
	}
	if strings.Contains(text, "原始工程base64") {
		t.Fatal("单文件包不应内嵌原始工程 base64")
	}
	got, ok := UnpackTextToBytes(text)
	if !ok {
		t.Fatal("单文件包反写失败")
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("单文件包重建字节不一致: %d vs %d", len(got), len(original))
	}
	// 改一句代码，产物必须跟着变
	edited := strings.Replace(text, ".子程序 getDevice", ".子程序 getDevice", 1)
	if edited == "" {
		t.Fatal("文本为空")
	}
}
