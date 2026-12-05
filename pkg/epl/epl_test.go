package epl

import (
	"os"
	"strings"
	"testing"
)

// samplePath 样本工程：默认取 E2TXT_SAMPLE，其次仓根 例子.e，最后桌面 小栗子.e。
func samplePathNow() string {
	if p := os.Getenv("E2TXT_SAMPLE"); p != "" {
		return p
	}
	for _, p := range []string{"../../../例子.e", "../../../小栗子.e",
		"C:/Users/Administrator/Desktop/小栗子.e"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "../../../例子.e"
}

func loadSample(t *testing.T) *EFile {
	t.Helper()
	data, err := os.ReadFile(samplePathNow())
	if err != nil {
		t.Skipf("样本文件不可用: %v", err)
	}
	f, err := Load(data)
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	return f
}

func TestLoadMagicAndSections(t *testing.T) {
	f := loadSample(t)
	if f.SystemInfo == nil {
		t.Fatal("系统信息段缺失")
	}
	// 样本不同段数不同（精简样本 10 段、完整工程 14 段），这里只要求核心段齐全。
	if len(f.Sections) < 10 {
		t.Fatalf("段数异常: %d", len(f.Sections))
	}
	var hasSys, hasCode, hasRes bool
	for _, s := range f.Sections {
		switch s.Key {
		case SecSystemInfo:
			hasSys = true
		case SecCode:
			hasCode = true
		case SecResource:
			hasRes = true
		}
	}
	if !hasSys || !hasCode || !hasRes {
		t.Fatalf("核心段缺失: 系统=%v 程序=%v 资源=%v", hasSys, hasCode, hasRes)
	}
	if f.SystemInfo.ESystemVersion.Major < 3 {
		t.Fatalf("易语言版本异常: %d", f.SystemInfo.ESystemVersion.Major)
	}
}

func TestCodeSection(t *testing.T) {
	f := loadSample(t)
	if f.Code == nil {
		t.Fatal("程序段缺失")
	}
	if len(f.Code.Libraries) == 0 {
		t.Fatal("没有任何支持库")
	}
	if len(f.Code.Classes) == 0 {
		t.Fatal("没有任何程序集")
	}
	if len(f.Code.Methods) == 0 {
		t.Fatal("没有任何子程序")
	}
}

func TestNamesDecoded(t *testing.T) {
	f := loadSample(t)
	if f.Code == nil || len(f.Code.Classes) == 0 {
		t.Skip("无程序集")
	}
	// 名称必须是可读 GBK，出现替换符说明解码失败。
	for _, c := range f.Code.Classes {
		if c.Name == "" || strings.ContainsRune(c.Name, 0xFFFD) {
			t.Fatalf("程序集名解码异常: %q", c.Name)
		}
	}
	bad := 0
	for _, m := range f.Code.Methods {
		if m.Name == "" || strings.ContainsRune(m.Name, 0xFFFD) {
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("%d 个子程序名解码异常", bad)
	}
	if f.Resources != nil {
		for _, w := range f.Resources.Forms {
			if w.Name == "" || strings.ContainsRune(w.Name, 0xFFFD) {
				t.Fatalf("窗口名解码异常: %q", w.Name)
			}
		}
	}
}

func TestBytecodeDecompile(t *testing.T) {
	f := loadSample(t)
	if f.Code == nil {
		t.Skip("无程序段")
	}
	decompiled := 0
	for _, m := range f.Code.Methods {
		stmts, err := ParseStatementBlock(m.Code.ExpressionData, decoderForLanguage(f.EncodingLanguage))
		if err != nil {
			t.Fatalf("方法 %s 反编译失败: %v", m.Name, err)
		}
		if len(stmts) > 0 {
			decompiled++
		}
	}
	if decompiled == 0 {
		t.Fatal("没有任何方法成功反编译出语句")
	}
}

func TestGenerateText(t *testing.T) {
	f := loadSample(t)
	text := GenerateText(f)
	if len(text) < 100 {
		t.Fatalf("生成源码过短: %d 字节", len(text))
	}
	if f.Code != nil && len(f.Code.Classes) > 0 {
		if !contains(text, f.Code.Classes[0].Name) {
			t.Fatalf("生成源码缺少程序集名: %s", f.Code.Classes[0].Name)
		}
	}
	if f.SystemInfo != nil && !contains(text, "易语言") {
		t.Fatal("生成源码缺少版本信息")
	}
}

func TestSaveRoundTrip(t *testing.T) {
	f := loadSample(t)
	if err := VerifyRoundTrip(f); err != nil {
		t.Fatalf("无损往返校验失败: %v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	}()
}
