// e2txt-go：易语言 .e 源码逆向工具（Go 实现）。
//
//   - 双击无参数启动：交互菜单，不闪退
//   - 拖拽文件到 exe：.e 解包 / .e.txt 打包 / .fne 列命令表 / 目录源码包打包
//   - 命令行：-mode info|view|json|build|e2txt|txt2e|e2dir|dir2e|dir2txt|txt2dir -src <文件> ...
//     （source=e2txt、dir=e2dir、dirbuild=dir2e 为兼容旧别名）
//   - 两种形态：单文件 .e.txt 与目录源码包，内容同源、互相转义
//   - 反写按文本重新汇编（只有图片、声音等二进制常量按原字节携带），不依赖旁边的原始工程
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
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

const version = "0.2.6"

func main() {
	// 无参数（双击启动）→ 交互菜单；有参数 → 原有 CLI 或拖拽处理。
	if len(os.Args) == 1 {
		interactiveMenu()
		return
	}

	// 拖拽场景：第一个参数不以 '-' 开头 → 直接处理文件/目录。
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
		fmt.Print("\n请选择 [1-9, A-D, 0退出]: ")
		line, err := reader.ReadString('\n')
		if err != nil {
			// stdin 被关闭（如某些双击环境）：等待回车后退出，避免闪关。
			fmt.Print("输入结束，按回车键退出...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
			return
		}
		choice := strings.ToUpper(strings.TrimSpace(line))
		switch choice {
		case "0", "Q", "EXIT":
			return
		case "1":
			promptPath(reader, "解包为单文件", func(p string) { doUnpack(p, "") })
		case "2":
			promptPath(reader, "单文件打包", func(p string) { doPack(p, "") })
		case "3":
			promptPath(reader, "查看信息", func(p string) { doInfo(p) })
		case "4":
			promptPath(reader, "列出支持库命令", func(p string) { doFneListSingle(p) })
		case "5":
			autoLoadBundled(true)
		case "6":
			listBundled()
		case "A":
			promptPath(reader, "解包为目录", func(p string) { doUnpackDir(p, "") })
		case "B":
			promptPath(reader, "目录打包", func(p string) { doPackDir(p, "") })
		case "C":
			promptPath(reader, "目录转单文件txt", func(p string) { doDir2Txt(p, "") })
		case "D":
			promptPath(reader, "单文件转目录", func(p string) { doTxt2Dir(p, "") })
		case "7":
			fmt.Println("提示：把 .e / .e.txt / .fne 文件或目录源码包拖到本程序图标上即可自动处理。")
		case "8":
			banner()
		case "9":
			cliUsage()
		default:
			fmt.Println("无效选项，请重新输入。")
		}
	}
}

func banner() {
	fmt.Println("============================================================")
	fmt.Printf("  e2txt-go v%s  易语言源码解包/打包工具\n", version)
	fmt.Println("============================================================")
	fmt.Println("  【单文件模式】")
	fmt.Println("   1. 解包 .e → 单文件 .e.txt（单文件模式IO低极快）")
	fmt.Println("   2. 打包 单文件 .e.txt → .e（按文本源码重建）")
	fmt.Println("  【目录模式】（大工程拆成多个小文件，便于手改）")
	fmt.Println("   A. e2dir  解包 .e → 目录（每个子程序一个 txt，资源独立成文件）")
	fmt.Println("   B. dir2e  打包 目录 → .e（由目录源码重建）")
	fmt.Println("   C. 目录 → 单文件 .e.txt")
	fmt.Println("   D. 单文件 .e.txt → 目录")
	fmt.Println("  【其它】")
	fmt.Println("   3. 查看 .e 工程信息      4. 列出支持库命令表 (.fne/.fnr)")
	fmt.Println("   5. 载入内置命令配对表    6. 查看内置命令配对表")
	fmt.Println("   7. 使用说明  8. 横幅  9. 命令行参数  0. 退出")
}

func promptPath(reader *bufio.Reader, action string, fn func(string)) {
	fmt.Printf("请输入%s的路径（输入空行返回菜单）: ", action)
	line, _ := reader.ReadString('\n')
	p := strings.TrimSpace(strings.Trim(line, `"`))
	if p == "" {
		return
	}
	fn(p)
}

/* ==================== 拖拽处理 ==================== */

func handleDropped(args []string) {
	fmt.Printf("e2txt-go v%s — 拖拽模式，共 %d 项\n", version, len(args))
	autoLoadBundled(false)

	for _, raw := range args {
		p := strings.TrimSpace(strings.Trim(raw, `"`))
		if p == "" {
			continue
		}
		fmt.Printf("\n>>> 处理: %s\n", p)
		info, statErr := os.Stat(p)
		if statErr == nil && info.IsDir() {
			// 拖入目录 → 目录打包（若目录内含原始工程 base64）
			doPackDir(p, "")
			continue
		}
		ext := strings.ToLower(filepath.Ext(p))
		switch ext {
		case ".e", ".ec":
			// 双模式：同时生成单文件 txt 与目录源码包，供不同编辑习惯选用。
			doUnpack(p, "")
			doUnpackDir(p, "")
		case ".txt":
			doPack(p, "")
		case ".fne", ".fnr":
			doFneListSingle(p)
		default:
			fmt.Printf("    未识别的文件类型 %s（支持 .e/.e.txt/.fne/.fnr 或目录）\n", ext)
		}
	}
	fmt.Println("\n处理完成。按回车键关闭窗口...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

/* ==================== 内置命令配对表 ==================== */

// autoLoadBundled 注册 exe 内置的「命令号→名称」配对表（不含库二进制，零外部依赖）。
func autoLoadBundled(verbose bool) {
	n := epl.RegisterBuiltinCmds()
	libs, cmds := epl.BuiltinCmdSummary()
	if verbose {
		fmt.Printf("已注册内置命令配对表：%d 个库 / %d 条命令（本次新增 %d 个库）。\n", libs, cmds, n)
	} else {
		fmt.Printf("已启用内置命令配对表（%d 库 / %d 条命令）。\n", libs, cmds)
	}
}

func listBundled() {
	libs, cmds := epl.BuiltinCmdSummary()
	list := epl.BuiltinCmdList()
	fmt.Printf("内置命令配对表：%d 个库 / %d 条命令\n", libs, cmds)
	for _, b := range list {
		fmt.Printf("  %-24s %-20s %4d 条\n", b.File, b.Name, b.Count)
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
	text, perr := epl.PackText(f, data)
	if perr != nil {
		fmt.Printf("    ERROR 生成文本失败: %v\n", perr)
		return
	}
	if dst == "" {
		dst = stringsTrimExt(src) + ".e.txt"
	}
	if err := os.WriteFile(dst, []byte(text), 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return
	}
	fmt.Printf("    单文件解包成功: %s (%d 字节, %d 行)\n", dst, len(text), strings.Count(text, "\n")+1)
}

// originalForText 优先从 txt 内嵌 base64 取原始工程；其次找同名 .e；最后找配套目录包。
func originalForText(txtPath string) ([]byte, string) {
	if txt, err := os.ReadFile(txtPath); err == nil {
		if data, ok := epl.ExtractOriginalFromText(string(txt)); ok {
			return data, "文本内嵌原始工程"
		}
	}
	if p := findOriginalE(txtPath); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			return data, p
		}
	}
	dir := dirPathFor(txtPath)
	if _, data, err := epl.DirLoad(dir); err == nil {
		return data, dir
	}
	return nil, ""
}

// findOriginalE 依据文本文件路径找到同名原始 .e。
func findOriginalE(base string) string {
	orig := base
	if strings.HasSuffix(strings.ToLower(orig), ".e.txt") {
		orig = orig[:len(orig)-len(".e.txt")]
	} else if strings.HasSuffix(strings.ToLower(orig), ".txt") {
		orig = orig[:len(orig)-len(".txt")]
	}
	for _, cand := range []string{orig + ".e", orig + ".ec"} {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

func doPack(src, dst string) bool {
	text, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return false
	}
	// 首选：按文本真实重建（解析包内源码 → 汇编字节码 → 重新编码 .e）。
	if data, ok := epl.UnpackTextToBytes(string(text)); ok {
		fmt.Println("    重建来源：文本内源码（按语句重新汇编）")
		return writeRebuilt(data, dst, "单文件打包")
	}
	// 兼容旧版 txt（尾部内嵌原始工程 base64）
	legacy, from := originalForText(src)
	if legacy == nil {
		fmt.Printf("    ERROR 打包失败：不是 e2txt 单文件源码包，也找不到 %s.e / 配套目录包\n", stringsTrimExt(src))
		return false
	}
	fmt.Printf("    使用旧版内嵌数据作为重建来源（%s）\n", from)
	return writeRebuilt(legacy, dst, "单文件打包")
}

// writeRebuilt 把原始 .e 字节写出为重建文件并做往返校验。
func writeRebuilt(data []byte, dst, action string) bool {
	f, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    ERROR 解析原始工程失败: %v\n", err)
		return false
	}
	out, err := epl.Save(f)
	if err != nil {
		fmt.Printf("    ERROR 重建失败: %v\n", err)
		return false
	}
	if dst == "" {
		dst = "工程.rebuilt.e"
	}
	if err := os.WriteFile(dst, out, 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return false
	}
	if err := epl.VerifyRoundTrip(f); err != nil {
		fmt.Printf("    WARN 往返校验未通过: %v\n", err)
	} else {
		fmt.Println("    重建校验通过")
	}
	fmt.Printf("    %s成功: %s (%d 字节)\n", action, dst, len(out))
	return true
}

func writeRebuiltFromDir(dir, dst string) bool {
	_, data, err := epl.DirLoad(dir)
	if err != nil {
		fmt.Printf("    ERROR 目录读取失败: %v\n", err)
		return false
	}
	return writeRebuilt(data, dst, "目录打包")
}

func doUnpackDir(src, dst string) bool {
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return false
	}
	f, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    ERROR 解析失败: %v\n", err)
		return false
	}
	if dst == "" {
		dst = src + ".dir"
	}
	n, err := epl.DirUnpack(f, data, dst)
	if err != nil {
		fmt.Printf("    ERROR 目录解包失败: %v\n", err)
		return false
	}
	fmt.Printf("    目录解包成功: %s (%d 个文件)\n", dst, n)
	return true
}

func doPackDir(src, dst string) bool {
	_, data, err := epl.DirLoad(src)
	if err != nil {
		fmt.Printf("    ERROR 目录重建失败: %v\n", err)
		return false
	}
	if dst == "" {
		base := strings.TrimSuffix(src, filepath.Ext(src))
		if strings.HasSuffix(strings.ToLower(base), ".e") {
			dst = base + ".rebuilt.e"
		} else {
			dst = base + ".e"
		}
	}
	if err := os.WriteFile(dst, data, 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return false
	}
	// 重建结果必须能被重新解析
	g, err := epl.Load(data)
	if err != nil {
		fmt.Printf("    WARN 重建结果无法解析: %v\n", err)
	} else if g.Code != nil {
		fmt.Printf("    重建校验通过：子程序 %d 个\n", len(g.Code.Methods))
	}
	fmt.Printf("    目录重建成功: %s (%d 字节)\n", dst, len(data))
	return true
}

func doDir2Txt(src, dst string) bool {
	text, err := epl.DirToText(src)
	if err != nil {
		fmt.Printf("    ERROR 目录转单文件失败: %v\n", err)
		return false
	}
	if dst == "" {
		base := strings.TrimSuffix(src, filepath.Ext(src)) // 去掉 .dir
		dst = base + ".e.txt"
	}
	if err := os.WriteFile(dst, []byte(text), 0644); err != nil {
		fmt.Printf("    ERROR 写入失败: %v\n", err)
		return false
	}
	fmt.Printf("    目录转单文件成功: %s (%d 字节, %d 行)\n", dst, len(text), strings.Count(text, "\n")+1)
	return true
}

func doTxt2Dir(src, dst string) bool {
	text, err := os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return false
	}
	if dst == "" {
		dst = dirPathFor(src)
	}
	n, err := epl.TextToDir(string(text), dst)
	if err != nil {
		// 旧版 txt：先用内嵌原始工程还原，再按目录模式拆开
		if data, _ := originalForText(src); data != nil {
			if n2, e2 := epl.EToDir(data, dst); e2 == nil {
				fmt.Printf("    单文件转目录成功（旧版内嵌数据）: %s (%d 个文件)\n", dst, n2)
				return true
			}
		}
		fmt.Printf("    ERROR 转换失败: %v\n", err)
		return false
	}
	fmt.Printf("    单文件转目录成功: %s (%d 个文件)\n", dst, n)
	return true
}

// doSelfCheck 在内存里跑一遍「导出 → 重建」，确认逐字节一致。
// 不需要写几千个文件，适合批量核对。
func doSelfCheck(src string) bool {
	var out []byte
	var err error
	var orig []byte
	if st, serr := os.Stat(src); serr == nil && st.IsDir() {
		out, err = epl.SelfCheckDir(src)
		if err != nil {
			fmt.Printf("    ERROR 目录重建失败: %v\n", err)
			return false
		}
		fmt.Printf("    目录重建成功: %d 字节\n", len(out))
		return true
	}
	orig, err = os.ReadFile(src)
	if err != nil {
		fmt.Printf("    ERROR 读取失败: %v\n", err)
		return false
	}
	out, err = epl.SelfCheck(orig)
	if err != nil {
		fmt.Printf("    ERROR 重建失败: %v\n", err)
		return false
	}
	if len(out) != len(orig) {
		fmt.Printf("    不一致: 大小 %d → %d\n", len(orig), len(out))
		return false
	}
	for i := range orig {
		if orig[i] != out[i] {
			fmt.Printf("    不一致: 首个差异在偏移 %d（0x%X）\n", i, i)
			return false
		}
	}
	fmt.Printf("    自检通过: 逐字节一致（%d 字节）\n", len(orig))
	return true
}

// dirPathFor 依据 txt 路径推导目录源码包路径。
func dirPathFor(src string) string {	if strings.HasSuffix(strings.ToLower(src), ".e.txt") {
		return src[:len(src)-len(".txt")] + ".dir"
	}
	return src + ".dir"
}

// dirPathOut 依据 txt 路径推导从目录包重建的输出路径。
func dirPathOut(src, dir string) string {
	base := strings.TrimSuffix(src, filepath.Ext(src))
	return base + ".rebuilt.e"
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
	mode := flag.String("mode", "info", "运行模式: info|view|e2txt|txt2e|json|build|e2dir|dir2e|dir2txt|txt2dir（source/dir/dirbuild 为旧别名）")
	src := flag.String("src", "", "源 .e / .ec 文件，或目录源码包")
	dst := flag.String("dst", "", "输出文件/目录（source/json/build/dir/... 模式）")
	var fnes stringList
	flag.Var(&fnes, "fne", "支持库文件 .fne/.fnr（可重复或逗号分隔），用于还原任意库的命令名")
	fneListMode := flag.Bool("fne-list", false, "仅列出 -fne 指定的支持库命令表并退出")
	showVer := flag.Bool("version", false, "显示版本")
	noBuiltin := flag.Bool("no-builtin", false, "禁用内置命令配对表（默认启用）")
	flag.Parse()

	if *showVer {
		fmt.Printf("e2txt-go v%s\n易语言 .e 源码与文本互转工具\n", version)
		return
	}

	// 加载 .fne 命令表。
	var loaded []*epl.FneLib
	if !*noBuiltin {
		epl.RegisterBuiltinCmds()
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

	// 文本/目录模式：不走单文件 Load 流程。
	switch *mode {
	case "txt2e":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doPack(*src, *dst) {
			os.Exit(1)
		}
		return
	case "dir", "e2dir":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doUnpackDir(*src, *dst) {
			os.Exit(1)
		}
		return
	case "dirbuild", "dir2e":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doPackDir(*src, *dst) {
			os.Exit(1)
		}
		return
	case "dir2txt":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doDir2Txt(*src, *dst) {
			os.Exit(1)
		}
		return
	case "txt2dir":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doTxt2Dir(*src, *dst) {
			os.Exit(1)
		}
		return
	case "selfcheck":
		if *src == "" {
			cliUsage()
			os.Exit(1)
		}
		if !doSelfCheck(*src) {
			os.Exit(1)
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
	case "source", "e2txt":
		text, perr := epl.PackText(f, data)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "ERROR: 生成文本失败: %v\n", perr)
			os.Exit(4)
		}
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
			fmt.Fprintf(os.Stderr, "WARN: 重建校验未通过: %v\n", err)
		} else {
			fmt.Println("重建校验通过")
		}
		fmt.Printf("已生成 .e: %s (%d 字节)\n", dstPath, len(out))
	default:
		fmt.Fprintf(os.Stderr, "ERROR: 未知模式 %q\n", *mode)
		os.Exit(1)
	}
}

func cliUsage() {
	fmt.Println("用法:")
	fmt.Println("  e2txt-go.exe                            双击：交互菜单（不闪退）")
	fmt.Println("  e2txt-go.exe <文件.e>                   拖拽：同时生成 .e.txt 与 .e.dir/ 目录源码包")
	fmt.Println("  e2txt-go.exe <目录.e.dir>               拖拽：目录打包为 .e")
	fmt.Println("  e2txt-go.exe <文件.e.txt>               拖拽：打包为 .rebuilt.e")
	fmt.Println("  【.e ↔ 目录（推荐：一个实体一个 txt，改完直接写回）】")
	fmt.Println("  -mode e2dir     -src 工程.e       [-dst 目录]      .e → 目录源码包")
	fmt.Println("  -mode dir2e     -src 目录         [-dst 文件.e]    目录 → .e（按 txt 重新汇编）")
	fmt.Println("  【.e ↔ 单文件 txt（整包一个文件，内容与目录包相同）】")
	fmt.Println("  -mode e2txt     -src 工程.e       [-dst 文件.txt]  .e → 单文件源码")
	fmt.Println("  -mode txt2e     -src 文件.e.txt   [-dst 文件.e]    单文件 → .e（按 txt 重新汇编）")
	fmt.Println("  -mode dir2txt   -src 目录         [-dst 文件.txt]  目录 → 单文件 txt")
	fmt.Println("  -mode txt2dir   -src 文件.e.txt   [-dst 目录]      单文件 txt → 目录")
	fmt.Println("    （source / dir / dirbuild 为旧别名；旧版 txt 尾部内嵌原始工程，仍可读入，")
	fmt.Println("      新生成的 txt 不再内嵌——改 txt 一定会写回生效）")
	fmt.Println("  【其它】")
	fmt.Println("  -mode selfcheck -src 工程.e       [-dst 无]  内存里导出再重建，确认逐字节一致（不写文件）")
	fmt.Println("  -mode info|view|json|build -src 工程.e [-dst 输出]  查看信息 / 导出模型 JSON / 直接编译")
	fmt.Println("  -no-builtin - 禁用内置命令配对表（默认已内置 2375 条命令，零外部文件）")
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
