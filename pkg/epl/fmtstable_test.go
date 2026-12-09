package epl

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// 格式自测：.e → 单文件 txt → .e → 单文件 txt，两版文本必须完全一致。
// 只要渲染与解析互为逆运算，用户改哪一行都能原样写回去。
func TestFmtStable(t *testing.T) {
	root := os.Getenv("E2TXT_SAMPLES")
	if root == "" {
		root = `C:\Users\Administrator\易语言\samples`
	}
	var files []string
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Ext(p) == ".e" {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	if n := os.Getenv("E2TXT_LIMIT"); n != "" {
		var lim int
		fmt.Sscanf(n, "%d", &lim)
		if lim > 0 && len(files) > lim {
			files = files[:lim]
		}
	}
	bad, ok := 0, 0
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		f, err := Load(data)
		if err != nil {
			continue
		}
		txt1, err := PackText(f, data)
		if err != nil {
			fmt.Printf("PACKFAIL %s: %v\n", filepath.Base(p), err)
			bad++
			continue
		}
		out, ok2 := UnpackTextToBytes(txt1)
		if !ok2 {
			fmt.Printf("UNPACKFAIL %s\n", filepath.Base(p))
			bad++
			continue
		}
		g, err := Load(out)
		if err != nil {
			fmt.Printf("RELOADFAIL %s: %v\n", filepath.Base(p), err)
			bad++
			continue
		}
		txt2, err := PackText(g, out)
		if err != nil {
			fmt.Printf("PACK2FAIL %s: %v\n", filepath.Base(p), err)
			bad++
			continue
		}
		if txt1 != txt2 {
			fmt.Printf("TEXTDIFF %s (%d vs %d)\n", filepath.Base(p), len(txt1), len(txt2))
			showFirstDiff(txt1, txt2)
			bad++
			if bad > 6 {
				t.Fatalf("失败过多，停止")
			}
			continue
		}
		ok++
	}
	fmt.Printf("== 样本 %d，稳定 %d，失败 %d ==\n", len(files), ok, bad)
	if bad > 0 {
		t.Fatalf("有 %d 个样本格式不稳定", bad)
	}
}

func showFirstDiff(a, b string) {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	pos := -1
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			pos = i
			break
		}
	}
	if pos < 0 {
		pos = n
	}
	lo := pos - 200
	if lo < 0 {
		lo = 0
	}
	hi := pos + 200
	if hi > n {
		hi = n
	}
	fmt.Printf("--- 第一处差异 @%d ---\nA: %s\nB: %s\n", pos, a[lo:hi], b[lo:hi])
}
