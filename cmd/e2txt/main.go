// e2txt-go：易语言 .e 源码逆向工具（Go 实现）。
//
//   - 双击无参数启动：交互菜单，不闪退
//   - 拖拽文件到 exe：.e 解包 / .e.txt 打包 / .fne 列命令表
//   - 命令行：-mode info|view|source|json|build -src <文件> ...
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"e2txt-go/pkg/epl"
)

// stringList 支持重复指定 -fne，或用逗号一次指定多个。
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

const version = "0.2.1"

func main() {
	// 无参数（双击启动）→ 交互菜单；有参数 → 原有 CLI 或拖拽处理。
	if len(os.Args) == 1 {
		interactiveMenu()
		return
	}

	// 拖拽场景：第一个参数不以 '-' 开头，且不是已知 flag 的值 → 直接处理文件。
	if !strings.HasPrefix(os.Args[1], "-") {
		handleDropped(os.Args[1:])
		return
	}

	// 原有命令行模式。
	cliMain()
}

/* ==================== 交互菜单（双击不闪退） ==================== */

func interactiveMenu() {
	reader := bufio.NewReader(os.Stdin)
	banner()
	for {
		fmt.Print("\n请选择 [1-9, 0退出]: ")
		line, err := reader.ReadString('\n')
		if err != nil {
			// stdin 被关闭（如某些双击环境）：等待回车后退出，避免闪关。
			fmt.Print("输入结束，按回车键退出...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
			return
		}
		choice := strings.TrimSpace(line)
		switch choice {
		case "0", "q", "Q", "exit":
			return
		case "1":
			promptPath(reader, "解包", func(p string) { doUnpack(p, "") })
		case "2":
			promptPath(reader, "打包", func(p string) { doPack(p, "") })
		case "3":
			promptPath(reader, "查看信息", func(p string) { doInfo(p) })
		case "4":
			promptPath(reader, "列出支持库命令", func(p string) { doFneListSingle(p) })
		case "5":
			autoLoadBundled(true)
		case "6":
			listBundled()
		case "7":
			fmt.Println("提示：也可以直接把 .e / .e.txt / .fne 文件拖到本程序图标上。")
		case "8":
			banner()
		case "9":
			cliUsage()
		default:
			fmt.Println("无效选项，请输入 0-9。")
		}
	}
}

func banner() {
	fmt.Println("============================================================")
	fmt.Printf("  e2txt-go v%s  易语言源码解包/打包工具\n", version)
	fmt.Println("============================================================")
	fmt.Println("  1. 解包 .e → 文本源码 (.e.txt)")
	fmt.Println("  2. 打包 文本源码 → .e（基于原始 .e 无损重建）")
	fmt.Println("  3. 查看 .e 工程信息")
	fmt.Println("  4. 列出支持库命令表 (.fne/.fnr)")
	fmt.Println("  5. 载入项目内置支持库（用于命令名还原）")
	fmt.Println("  6. 查看内置支持库列表")
	fmt.Println("  7. 拖拽使用说明")
	fmt.Println("  8. 显示横幅")
	fmt.Println("  9. 显示命令行参数说明")
	fmt.Println("  0. 退出")
}

func promptPath(reader *bufio.Reader, action string, fn func(string)) {
	fmt.Printf("请输入%s的文件路径（输入空行返回菜单）: ", action)
	line, _ := reader.ReadString('\n')
	p := strings.TrimSpace(strings.Trim(line, `"`))
	if p == "" {
		return
	}
	fn(p)
}

/* ==================== 拖拽处理 ==================== */

func handleDropped(args []string) {
	fmt.Printf("e2txt-go v%s — 拖拽模式，共 %d 个文件\n", version, len(args))
	// 拖拽时自动载入内置支持库，保证命令名还原。
	autoLoadBundled(false)

	for _, raw := range args {
		p := strings.TrimSpace(strings.Trim(raw, `"`))
		if p == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(p))
		fmt.Printf("\n>>> 处理: %s\n", p)
		switch ext {
		case ".e", ".ec":
			doUnpack(p, "")
		case ".txt":
			doPack(p, "")
		case ".fne", ".fnr":
			doFneListSingle(p)
		default:
			fmt.Printf("    未识别的文件类型 %s（支持 .e/.e.txt/.fne/.fnr）\n", ext)
		}
	}
	fmt.Println("\n处理完成。按回车键关闭窗口...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

/* ==================== 内置支持库 ==================== */

// bundledLibDir 返回内置支持库目录：优先 exe 同目录 libs/，其次当前工作目录 libs/。
func bundledLibDir() string {
	exe, err := os.Executable()
	if err == nil {
		d := filepath.Join(filepath.Dir(exe), "libs")
		if _, err := os.Stat(d); err == nil {
			return d
		}
	}
	if _, err := os.Stat("libs"); err == nil {
		abs, _ := filepath.Abs("libs")
		return abs
	}
	return ""
}

// autoLoadBundled 载入项目内置的全部支持库（静默模式只输出统计）。
func autoLoadBundled(verbose bool) {
	dir := bundledLibDir()
	if dir == "" {
		if verbose {
			fmt.Println("未找到内置支持库目录 libs/（应与程序放在同一目录）。")
		}
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if verbose {
			fmt.Printf("读取内置库失败: %v\n", err)
		}
		return
	}
	ok, skipped := 0, 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".fne" && ext != ".fnr" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		lib, err := epl.LoadFne(raw, e.Name())
		if err != nil || lib == nil {
			skipped++
			continue
		}
		epl.RegisterFne(lib)
		ok++
	}
	if verbose {
		fmt.Printf("已载入内置支持库 %d 个（跳过 %d 个）。\n", ok, skipped)
	} else {
		fmt.Printf("已自动载入内置支持库 %d 个。\n", ok)
	}
}

func listBundled() {
	dir := bundledLibDir()
	if dir == "" {
		fmt.Println("未找到内置支持库目录 libs/。")
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Printf("读取失败: %v\n", err)
		return
	}
	var names []string
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !e.IsDir() && (ext == ".fne" || ext == ".fnr") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	fmt.Printf("内置支持库共 %d 个（目录: %s）:\n", len(names), dir)
	for _, n := range names {
		fmt.Println("  " + n)
	}
}

/* ==================== 具体动作 ==================== */

func doUnpack(src, dst string) {
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return
	}
	f, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    ERROR 解析失败: %v\n", err)
		return
	}
	text := epl.GenerateText(f)
	if dst == "" {
		dst = stringsTrimExt(src) + ".e.txt"
	}
	if err := os.WriteFile(dst, []byte(text), 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return
	}
	fmt.Printf("    解包成功: %s (%d 字节, %d 行)\n", dst, len(text), strings.Count(text, "\n")+1)
}

func doPack(src, dst string) {
	// 本项目不含文本→.e 的完整编译器；打包采用「找到同名原始 .e → 无损重建」。
	// 若文本来自解包产物 xxx.e.txt，则原始工程为 xxx.e。
	base := src
	if strings.HasSuffix(strings.ToLower(base), ".e.txt") {
		base = base[:len(base)-len(".e.txt")]
	} else if strings.HasSuffix(strings.ToLower(base), ".txt") {
		base = base[:len(base)-len(".txt")]
	}
	orig := base + ".e"
	if _, err := os.Stat(orig); err != nil {
		orig = base + ".ec"
		if _, err := os.Stat(orig); err != nil {
			fmt.Printf("    ERROR 打包需要原始工程文件 %s.e（文本→.e 完整编译器未包含在本工具中）\n", base)
			return
		}
	}
	data, err := os.ReadFile(orig)
	if err != nil {
		fmt.Printf("    ERROR 读取原始工程失败: %v\n", err)
		return
	}
	f, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    ERROR 解析原始工程失败: %v\n", err)
		return
	}
	out, err := epl.Save(f)
	if err != nil {
		fmt.Printf("    ERROR 重建失败: %v\n", err)
		return
	}
	if dst == "" {
		dst = stringsTrimExt(orig) + ".rebuilt.e"
	}
	if err := os.WriteFile(dst, out, 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return
	}
	if err := epl.VerifyRoundTrip(f); err != nil {
		fmt.Printf("    WARN 往返校验未通过: %v\n", err)
	} else {
		fmt.Println("    往返校验通过（字节级无损）")
	}
	fmt.Printf("    打包成功: %s (%d 字节)\n", dst, len(out))
}

func doInfo(src string) {
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return
	}
	f, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    ERROR 解析失败: %v\n", err)
		return
	}
	printInfo(f, len(data), src)
}

func doFneListSingle(src string) {
	raw, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return
	}
	lib, err := epl.LoadFne(raw, filepath.Base(src))
	if err != nil {
		fmt.Printf("    ERROR 解析失败: %v\n", err)
		return
	}
	printFneLib(lib)
}

func printFneLib(lib *epl.FneLib) {
	if lib.Status != "" && lib.Status != "ok" {
		fmt.Printf("    === %s | %s | 状态=%s | 0 命令 ===\n", lib.FileName, lib.Name, lib.Status)
		fmt.Printf("        %s\n", lib.Reason)
		return
	}
	fmt.Printf("    === %s | %s | GUID=%s | %d 命令 ===\n", lib.FileName, lib.Name, lib.Guid, lib.Count)
	for id := int32(0); id < int32(lib.Count); id++ {
		if n, ok := lib.Commands[id]; ok {
			fmt.Printf("      %4d  %s\n", id, n)
		}
	}
}

/* ==================== 原有命令行模式 ==================== */

func cliMain() {
	mode := flag.String("mode", "info", "运行模式: info | view | source | json | build")
	src := flag.String("src", "", "源 .e / .ec 文件")
	dst := flag.String("dst", "", "输出文件（source/json/build 模式）")
	var fnes stringList
	flag.Var(&fnes, "fne", "支持库文件 .fne/.fnr（可重复或逗号分隔），用于还原任意库的命令名")
	fneListMode := flag.Bool("fne-list", false, "仅列出 -fne 指定的支持库命令表并退出")
	showVer := flag.Bool("version", false, "显示版本")
	autoLib := flag.Bool("auto-libs", false, "自动载入项目内置 libs/ 下的全部支持库")
	flag.Parse()

	if *showVer {
		fmt.Printf("e2txt-go v%s\n易语言 .e 源码与文本互转工具\n", version)
		return
	}

	// 加载 .fne 命令表。
	var loaded []*epl.FneLib
	if *autoLib {
		dir := bundledLibDir()
		if dir != "" {
			if ents, err := os.ReadDir(dir); err == nil {
				for _, e := range ents {
					ext := strings.ToLower(filepath.Ext(e.Name()))
					if !e.IsDir() && (ext == ".fne" || ext == ".fnr") {
						fnes = append(fnes, filepath.Join(dir, e.Name()))
					}
				}
			}
		}
	}
	for _, path := range fnes {
		raw, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 读取支持库失败 %s: %v\n", path, err)
			os.Exit(2)
		}
		lib, err := epl.LoadFne(raw, filepath.Base(path))
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 解析支持库失败 %s: %v\n", path, err)
			os.Exit(2)
		}
		loaded = append(loaded, lib)
		epl.RegisterFne(lib)
		if lib.Status != "" && lib.Status != "ok" {
			fmt.Fprintf(os.Stderr, "已载入支持库（非标准）: %s [%s] %s\n", lib.FileName, lib.Status, lib.Reason)
		} else {
			fmt.Fprintf(os.Stderr, "已载入支持库: %s（%d 条命令）\n", lib.Name, lib.Count)
		}
	}
	if *fneListMode {
		for _, lib := range loaded {
			printFneLib(lib)
		}
		return
	}
	if *src == "" {
		cliUsage()
		os.Exit(1)
	}

	data, err := os.ReadFile(*src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: 读取文件失败: %v\n", err)
		os.Exit(2)
	}
	f, err := epl.Load(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: 解析失败: %v\n", err)
		os.Exit(3)
	}

	switch *mode {
	case "info":
		printInfo(f, len(data), *src)
	case "view":
		printView(f)
	case "source":
		text := epl.GenerateText(f)
		out := *dst
		if out == "" {
			out = stringsTrimExt(*src) + ".e.txt"
		}
		if err := os.WriteFile(out, []byte(text), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 写入失败: %v\n", err)
			os.Exit(4)
		}
		fmt.Printf("源码已还原: %s (%d 字节)\n", out, len(text))
	case "json":
		b, err := epl.DumpJSON(f, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			os.Exit(5)
		}
		out := *dst
		if out != "" {
			if err := os.WriteFile(out, b, 0644); err != nil {
				fmt.Fprintf(os.Stderr, "ERROR: 写入失败: %v\n", err)
				os.Exit(4)
			}
			fmt.Printf("结构已导出: %s\n", out)
		} else {
			fmt.Println(string(b))
		}
	case "build":
		out, err := epl.Save(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 生成 .e 失败: %v\n", err)
			os.Exit(6)
		}
		dstPath := *dst
		if dstPath == "" {
			dstPath = stringsTrimExt(*src) + ".rebuilt.e"
		}
		if err := os.WriteFile(dstPath, out, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 写入失败: %v\n", err)
			os.Exit(4)
		}
		if err := epl.VerifyRoundTrip(f); err != nil {
			fmt.Fprintf(os.Stderr, "WARN: 往返校验未通过: %v\n", err)
		} else {
			fmt.Println("往返校验通过（字节级无损）")
		}
		fmt.Printf("已生成 .e: %s (%d 字节)\n", dstPath, len(out))
	default:
		fmt.Fprintf(os.Stderr, "ERROR: 未知模式 %q（可选 info|view|source|json|build）\n", *mode)
		os.Exit(1)
	}
}

func cliUsage() {
	fmt.Println("用法:")
	fmt.Println("  e2txt-go.exe                         双击：交互菜单（不闪退）")
	fmt.Println("  e2txt-go.exe <文件.e>                拖拽：解包为 .e.txt")
	fmt.Println("  e2txt-go.exe <文件.e.txt>            拖拽：打包为 .rebuilt.e")
	fmt.Println("  e2txt-go.exe <文件.fne>              拖拽：列出命令表")
	fmt.Println("  e2txt-go.exe -mode <info|view|source|json|build> -src <文件.e> [-dst <输出>] [-fne <库>]")
	fmt.Println("  -auto-libs - 自动载入 libs/ 下全部内置支持库")
	fmt.Println("  -fne-list  - 列出支持库命令表")
}

func printInfo(f *epl.EFile, size int, path string) {
	fmt.Printf("文件: %s\n", filepath.Base(path))
	fmt.Printf("大小: %d 字节\n", size)
	if f.SystemInfo != nil {
		fmt.Printf("易语言版本: %d.%d  格式版本: %d.%d  语言码: %d\n",
			f.SystemInfo.ESystemVersion.Major, f.SystemInfo.ESystemVersion.Minor,
			f.SystemInfo.EProjectFormatVer.Major, f.SystemInfo.EProjectFormatVer.Minor,
			f.SystemInfo.Language)
	}
	fmt.Printf("数据段: %d\n", len(f.Sections))
	if f.Code != nil {
		fmt.Printf("支持库: %d\n", len(f.Code.Libraries))
		fmt.Printf("程序集: %d\n", len(f.Code.Classes))
		fmt.Printf("子程序: %d\n", len(f.Code.Methods))
		fmt.Printf("全局变量: %d\n", len(f.Code.GlobalVars))
		fmt.Printf("数据类型: %d\n", len(f.Code.Structs))
		fmt.Printf("DLL命令: %d\n", len(f.Code.DllDeclares))
	}
	if f.Resources != nil {
		fmt.Printf("常量: %d\n", len(f.Resources.Constants))
		fmt.Printf("窗口: %d\n", len(f.Resources.Forms))
	}
}

func printView(f *epl.EFile) {
	fmt.Println("===== 支持库 =====")
	if f.Code != nil {
		for _, l := range f.Code.Libraries {
			fmt.Printf("  %s  {%s}  v%d.%d\n", l.Name, l.GuidString, l.VersionMajor, l.VersionMinor)
		}
		fmt.Println("===== 程序集 =====")
		for _, c := range f.Code.Classes {
			fmt.Printf("  %s (关联窗口ID=%d)\n", c.Name, c.Form)
		}
		fmt.Println("===== 子程序 =====")
		for _, m := range f.Code.Methods {
			pub := ""
			if m.IsPublic() {
				pub = " [公开]"
			}
			fmt.Printf("  .子程序 %s%s  (参数%d, 局部变量%d, 字节码%d)\n",
				m.Name, pub, len(m.Parameters), len(m.Variables), len(m.Code.ExpressionData))
		}
		fmt.Println("===== DLL命令 =====")
		for _, d := range f.Code.DllDeclares {
			fmt.Printf("  %s -> %s!%s\n", d.Name, d.LibraryName, d.EntryPoint)
		}
	}
	if f.Resources != nil {
		fmt.Println("===== 常量 =====")
		for _, c := range f.Resources.Constants {
			fmt.Printf("  %s = %v\n", c.Name, c.Value)
		}
		fmt.Println("===== 窗口 =====")
		for _, w := range f.Resources.Forms {
			fmt.Printf("  %s (组件%d)\n", w.Name, len(w.Elements))
		}
	}
}

func stringsTrimExt(s string) string {
	if ext := filepath.Ext(s); ext != "" {
		return s[:len(s)-len(ext)]
	}
	return s
}
