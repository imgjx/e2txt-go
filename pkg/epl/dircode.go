package epl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// 本文件提供「目录模式」的公共底座：写出/读取目标抽象（真实目录与内存包）、
// 文件安全命名、以及 dir2*.go 所需要的通用工具。
// 目录布局与全部文本格式见 dir2.go（导出）、dir2code.go / dir2load.go（重建）。

// normRel 把相对路径统一成 / 分隔，保证目录模式与单文件包跨平台一致。
func normRel(rel string) string {
	return strings.ReplaceAll(strings.ReplaceAll(rel, "\\", "/"), "//", "/")
}

// dirSink 目录模式的写出目标：真实目录（osSink）或内存包（memSink，供单文件 txt 打包）。
type dirSink interface {
	put(rel string, content []byte) error
	putBin(rel string, raw []byte) error
	putMany(items []dirFile) error
}

// osSink 写到真实目录。
type osSink struct{ root string }

func (s osSink) put(rel string, content []byte) error {
	return dirWriteFile(filepath.Join(s.root, normRel(rel)), string(content))
}
func (s osSink) putBin(rel string, raw []byte) error {
	p := filepath.Join(s.root, normRel(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	return os.WriteFile(p, raw, 0644)
}
func (s osSink) putMany(items []dirFile) error {
	for i := range items {
		items[i].rel = normRel(items[i].rel)
	}
	return dirWriteMany(s.root, items)
}

// memSink 把目录模式的内容收进内存（单文件模式打包用）。
type memSink struct {
	files map[string][]byte
	bins  map[string]bool
}

func newMemSink() *memSink {
	return &memSink{files: map[string][]byte{}, bins: map[string]bool{}}
}
func (m *memSink) put(rel string, content []byte) error {
	m.files[normRel(rel)] = append([]byte(nil), content...)
	return nil
}
func (m *memSink) putBin(rel string, raw []byte) error {
	rel = normRel(rel)
	m.files[rel] = append([]byte(nil), raw...)
	m.bins[rel] = true
	return nil
}
func (m *memSink) putMany(items []dirFile) error {
	for _, it := range items {
		if err := m.put(it.rel, []byte(it.content)); err != nil {
			return err
		}
	}
	return nil
}

// dirSrc 目录模式的读取来源：真实目录（osSrc）或单文件包解析出的内存包（memSrc）。
type dirSrc interface {
	get(rel string) ([]byte, error)
	list(prefix string) []string  // 返回 prefix 下的相对路径（/ 分隔，已排序）
	getMany(rels []string) ([][]byte, error)
}

// osSrc 从真实目录读取。
type osSrc struct{ root string }

func (s osSrc) get(rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.root, normRel(rel)))
}
func (s osSrc) list(prefix string) []string {
	var out []string
	root := filepath.Join(s.root, normRel(prefix))
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(s.root, p)
		if e == nil {
			out = append(out, normRel(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}
func (s osSrc) getMany(rels []string) ([][]byte, error) {
	files := make([]string, len(rels))
	for i, r := range rels {
		files[i] = filepath.Join(s.root, normRel(r))
	}
	return dirReadMany(files)
}

// memSrc 从内存包读取（单文件模式反写）。
type memSrc struct{ files map[string][]byte }

func (m memSrc) get(rel string) ([]byte, error) {
	b, ok := m.files[normRel(rel)]
	if !ok {
		return nil, fmt.Errorf("包内缺少 %s", rel)
	}
	return b, nil
}
func (m memSrc) list(prefix string) []string {
	prefix = normRel(prefix)
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	var out []string
	for k := range m.files {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
func (m memSrc) getMany(rels []string) ([][]byte, error) {
	out := make([][]byte, len(rels))
	for i, r := range rels {
		b, err := m.get(r)
		if err != nil {
			return out, err
		}
		out[i] = b
	}
	return out, nil
}

// writeJSONTo 以缩进 JSON 写入 sink。
func writeJSONTo(sink dirSink, rel string, v interface{}) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return sink.put(rel, b)
}

// dirWriteFile 写文本文件（UTF-8），自动创建父目录。
func dirWriteFile(path string, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0644)
}

// dirFile 待写出的一个文本文件（相对目录 + 内容）。
type dirFile struct {
	rel     string
	content string
}

// dirWriteMany 并发写出成批小文件（目录模式下子程序/视图文件数以千计，
// 串行写会被文件系统的单次开销拖慢）。
func dirWriteMany(root string, items []dirFile) error {
	if len(items) == 0 {
		return nil
	}
	workers := 12
	if len(items) < workers {
		workers = len(items)
	}
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs error
		ch   = make(chan dirFile)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range ch {
				if err := dirWriteFile(filepath.Join(root, it.rel), it.content); err != nil {
					mu.Lock()
					if errs == nil {
						errs = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, it := range items {
		ch <- it
	}
	close(ch)
	wg.Wait()
	return errs
}

// dirReadMany 并发读取成批小文件，返回与 files 顺序一致的字节。
func dirReadMany(files []string) ([][]byte, error) {
	out := make([][]byte, len(files))
	if len(files) == 0 {
		return out, nil
	}
	workers := 12
	if len(files) < workers {
		workers = len(files)
	}
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs error
		idx  = make(chan int)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				b, err := os.ReadFile(files[i])
				if err != nil {
					mu.Lock()
					if errs == nil {
						errs = err
					}
					mu.Unlock()
					continue
				}
				out[i] = b
			}
		}()
	}
	for i := range files {
		idx <- i
	}
	close(idx)
	wg.Wait()
	return out, errs
}

// safeName 把任意名称转成可作文件名/目录名的形式（兼容 Windows）。
func safeName(s string) string {
	r := strings.NewReplacer("\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\r", "", "\n", "")
	s = r.Replace(strings.TrimSpace(s))
	if s == "" {
		s = "_"
	}
	// 避免 Windows 保留设备名与结尾的点/空格
	upper := strings.ToUpper(s)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5",
		"COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4",
		"LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		s = "_" + s
	}
	return strings.TrimRight(s, ". ")
}

// ---------- 解包 ----------

// DirUnpack 把工程解包为按类别分目录的源码包。返回写出的文件数。
func DirUnpack(f *EFile, original []byte, dir string) (int, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	return dirExport(f, osSink{root: dir})
}

// dirUnparsedMarker 出现在子程序文本里表示：该子程序的字节码无法用文本完整表达，
// 代码原样保留在 结构元数据/程序.json 中，反写时跳过该文件的汇编。
const dirUnparsedMarker = "' [本子程序无法用文本完整表达，代码保留在 _结构/程序.json]"

// ---------- 重建 ----------

// DirLoad 从目录源码包真实重建 .e 字节并解析为工程。
func DirLoad(dir string) (*EFile, []byte, error) {
	return loadFromSource(osSrc{root: dir})
}

// loadFromSource 从目录/内存包真实重建 .e 字节并解析为工程。
func loadFromSource(src dirSrc) (*EFile, []byte, error) {
	return dirImport(src)
}

func readJSONFrom(src dirSrc, rel string, v interface{}) error {
	b, err := src.get(rel)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// DirToText 把目录源码包导出为单文件文本（与目录同一套内容，反写走同一条重建路径）。
func DirToText(dir string) (string, error) {
	f, data, err := DirLoad(dir)
	if err != nil {
		return "", err
	}
	return PackText(f, data)
}

// TextToDir 把单文件包展开成目录源码包。
func TextToDir(text, dir string) (int, error) {
	src, ok := UnpackText(text)
	if !ok {
		return 0, fmt.Errorf("不是 e2txt 单文件源码包（缺少 %s 段标记）", bundleFileTag)
	}
	return WriteMemSrc(src, dir)
}

// EToDir 把一个 .e 直接转成目录源码包。
func EToDir(original []byte, dir string) (int, error) {
	f, err := Load(original)
	if err != nil {
		return 0, err
	}
	return DirUnpack(f, original, dir)
}

// ListTextFiles 列出目录内所有 .txt 文件（相对路径，排序），供查看。
func ListTextFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(strings.ToLower(info.Name()), ".txt") {
			rel, e := filepath.Rel(dir, p)
			if e == nil {
				out = append(out, rel)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}
