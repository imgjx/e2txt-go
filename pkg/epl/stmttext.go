package epl

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// 本文件把 .txt 里的语句文本解析回 Stmt 树。
// 与 textcode.go 的 writeStmts 严格互逆。

// stmtParser 按行解析语句块。
type stmtParser struct {
	lines []string
	idx   int
	env   *TextEnv
}

// ParseStmtText 把一段方法体文本解析为语句树。
func ParseStmtText(src string, env *TextEnv) ([]Stmt, error) {
	lines := strings.Split(src, "\n")
	p := &stmtParser{lines: lines, env: env}
	block, term, err := p.parseBlock(map[string]bool{})
	if err != nil {
		return nil, err
	}
	if term != "" {
		return nil, fmt.Errorf("多余的结束标记 %q", term)
	}
	unwrapStmtParens(block)
	return block, nil
}

// splitComment 拆出行尾注释（形如 `  ' 注释`），跳过字符串内部。
func splitComment(line string) (string, string) {
	rs := []rune(line)
	inStr := false
	cut := -1
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '“':
			inStr = true
		case '”':
			inStr = false
		case '\'':
			if !inStr && i >= 2 && rs[i-1] == ' ' && rs[i-2] == ' ' {
				cut = i - 2
			}
		}
		if cut >= 0 {
			break
		}
	}
	if cut < 0 {
		return line, ""
	}
	code := string(rs[:cut])
	cm := strings.TrimSpace(string(rs[cut+1:]))
	cm = strings.TrimPrefix(cm, "'")
	return code, strings.TrimSpace(cm)
}

// splitKeyword 取出语句首关键字与其余部分。
// 兼容易语言写法（.如果真 / .判断开始 …）与早期不带点的写法。
func splitKeyword(code string) (string, string) {
	code = strings.TrimSpace(code)
	if strings.HasPrefix(code, ".") {
		code = strings.TrimSpace(code[1:])
	}
	for _, kw := range []string{
		"如果真结束", "如果真", "如果结束", "否则如果", "否则", "如果",
		"判断开始", "判断循环首", "判断循环尾", "循环判断尾", "循环判断首",
		"计次循环首", "计次循环尾", "变量循环首", "变量循环尾", "循环尾", "循环首",
		"判断某 Case", "判断某分支", "判断结束", "判断", "默认",
	} {
		if code == kw {
			return kw, ""
		}
		if strings.HasPrefix(code, kw) {
			rest := code[len(kw):]
			if rest == "" || rest[0] == ' ' || rest[0] == '(' {
				return kw, strings.TrimSpace(rest)
			}
		}
	}
	return "", code
}

func (p *stmtParser) cur() (string, string) {
	if p.idx >= len(p.lines) {
		return "", ""
	}
	line := strings.TrimSpace(p.lines[p.idx])
	code, comment := splitComment(line)
	return strings.TrimSpace(code), comment
}

func (p *stmtParser) parseBlock(stops map[string]bool) ([]Stmt, string, error) {
	var out []Stmt
	for {
		if p.idx >= len(p.lines) {
			return out, "", nil
		}
		raw := strings.TrimSpace(p.lines[p.idx])
		if raw == "" || strings.HasPrefix(raw, "//") {
			p.idx++
			continue
		}
		// 屏蔽语句（易语言里被停用的代码）
		if strings.HasPrefix(raw, "'@屏蔽 ") {
			e, err := ParseExprText(strings.TrimSpace(raw[len("'@屏蔽 "):]), p.env)
			if err != nil {
				return nil, "", fmt.Errorf("第 %d 行: %v", p.idx+1, err)
			}
			p.idx++
			out = append(out, &ExprStmt{Expr: e, Mask: true})
			continue
		}
		// 纯注释行就是一条空语句（注释本身也是代码里的内容，不能丢）
		if strings.HasPrefix(raw, "'") {
			cm := strings.TrimSpace(strings.TrimPrefix(raw, "'"))
			p.idx++
			out = append(out, &ExprStmt{Expr: nil, Comment: cm, EmptyLib: -1})
			continue
		}
		code, comment := p.cur()
		kw, rest := splitKeyword(code)
		if kw != "" && stops[kw] {
			return out, kw, nil
		}
		st, err := p.parseStmt(kw, rest, comment)
		if err != nil {
			return nil, "", fmt.Errorf("第 %d 行: %v", p.idx+1, err)
		}
		if st != nil {
			out = append(out, st)
		}
	}
}

// parenArgs 取 `(a, b, c)` 里的参数文本。
func parenArgs(rest string) ([]string, error) {
	rest = strings.TrimSpace(rest)
	if !strings.HasPrefix(rest, "(") || !strings.HasSuffix(rest, ")") {
		return nil, fmt.Errorf("期望括号参数: %q", rest)
	}
	inner := rest[1 : len(rest)-1]
	if strings.TrimSpace(inner) == "" {
		return nil, nil
	}
	var parts []string
	depth := 0
	inStr := false
	cur := strings.Builder{}
	for _, r := range inner {
		switch r {
		case '“':
			inStr = true
		case '”':
			inStr = false
		case '(', '{', '[':
			if !inStr {
				depth++
			}
		case ')', '}', ']':
			if !inStr {
				depth--
			}
		case ',':
			if !inStr && depth == 0 {
				parts = append(parts, strings.TrimSpace(cur.String()))
				cur.Reset()
				continue
			}
		}
		cur.WriteRune(r)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts, nil
}

func (p *stmtParser) parseExprList(rest string) ([]Expr, error) {
	parts, err := parenArgs(rest)
	if err != nil {
		return nil, err
	}
	out := make([]Expr, len(parts))
	for i, s := range parts {
		if s == "" {
			out[i] = &DefaultValue{}
			continue
		}
		e, err := ParseExprText(s, p.env)
		if err != nil {
			return nil, err
		}
		out[i] = e
	}
	return out, nil
}

func (p *stmtParser) parseStmt(kw, rest, comment string) (Stmt, error) {
	if kw == "" {
		code := strings.TrimSpace(rest)
		// 普通表达式语句
		if code == "__空命令" || strings.HasPrefix(code, "__空命令(") {
			st := &ExprStmt{Expr: nil, Comment: comment, EmptyLib: -1}
			if strings.HasPrefix(code, "__空命令(") {
				args, err := parenArgs(code[len("__空命令"):])
				if err != nil {
					return nil, err
				}
				if len(args) >= 3 {
					lib, e1 := resolveIntText(args[0])
					mid, e2 := resolveIntText(args[1])
					fl, e3 := resolveIntText(args[2])
					if e1 == nil && e2 == nil && e3 == nil {
						st.EmptyLib, st.EmptyMid, st.EmptyFlags = lib, mid, int16(fl)
					}
				}
			}
			p.idx++
			return st, nil
		}
		if strings.HasPrefix(code, "__未审查") {
			p.idx++
			return p.parseUnexamined(code[len("__未审查"):])
		}
		if strings.HasPrefix(strings.TrimSpace(rest), "@屏蔽 ") {
			// 屏蔽语句：'@屏蔽 代码
			code := strings.TrimPrefix(strings.TrimSpace(rest), "@屏蔽 ")
			e, err := ParseExprText(code, p.env)
			if err != nil {
				return nil, err
			}
			p.idx++
			return &ExprStmt{Expr: e, Comment: comment, Mask: true}, nil
		}
		// 语句级赋值：顶层「＝」左边是目标、右边是值。
		// 表达式里的「＝」是比较，两者字形相同，只能靠位置区分。
		if l, r, ok := splitAssign(code); ok {
			le, err := ParseExprText(l, p.env)
			if err != nil {
				return nil, err
			}
			re, err := ParseExprText(r, p.env)
			if err != nil {
				return nil, err
			}
			p.idx++
			return &ExprStmt{Expr: &Call{LibraryID: 0, MethodID: 52, Params: []Expr{le, re}}, Comment: comment}, nil
		}
		e, err := ParseExprText(rest, p.env)
		if err != nil {
			return nil, err
		}
		p.idx++
		return &ExprStmt{Expr: e, Comment: comment}, nil
	}
	switch kw {
	case "如果真":
		args, err := p.parseExprList(rest)
		if err != nil {
			return nil, err
		}
		p.idx++
		inner, term, err := p.parseBlock(map[string]bool{"如果真结束": true})
		if err != nil {
			return nil, err
		}
		if term != "如果真结束" {
			return nil, fmt.Errorf("如果真 缺少结束标记")
		}
		p.idx++
		return &IfStmt{Condition: firstOf(args), Block: inner, Comment: comment}, nil
	case "如果":
		args, err := p.parseExprList(rest)
		if err != nil {
			return nil, err
		}
		p.idx++
		trueBlock, term, err := p.parseBlock(map[string]bool{"否则": true, "如果结束": true})
		if err != nil {
			return nil, err
		}
		var falseBlock []Stmt
		if term == "否则" {
			p.idx++
			falseBlock, term, err = p.parseBlock(map[string]bool{"如果结束": true})
			if err != nil {
				return nil, err
			}
		}
		if term != "如果结束" {
			return nil, fmt.Errorf("如果 缺少结束标记")
		}
		p.idx++
		return &IfElseStmt{Condition: firstOf(args), BlockTrue: trueBlock, BlockFalse: falseBlock, Comment: comment}, nil
	case "判断循环首", "计次循环首", "变量循环首", "循环判断首":
		var args []Expr
		if strings.TrimSpace(rest) != "" {
			var err error
			args, err = p.parseExprList(rest)
			if err != nil {
				return nil, err
			}
		}
		p.idx++
		ls := &LoopStmt{Comment: comment}
		var stopMap map[string]bool
		switch kw {
		case "循环判断首":
			ls.Kind = "dowhile"
			stopMap = map[string]bool{"循环判断尾": true}
		case "判断循环首":
			ls.Kind, ls.Condition = "while", firstOf(args)
			stopMap = map[string]bool{"判断循环尾": true, "循环尾": true}
		case "计次循环首":
			ls.Kind = "counter"
			if len(args) > 0 {
				ls.Count = args[0]
			}
			if len(args) > 1 {
				ls.Var = args[1]
			}
			stopMap = map[string]bool{"计次循环尾": true, "循环尾": true}
		case "变量循环首":
			ls.Kind = "for"
			if len(args) > 0 {
				ls.Start = args[0]
			}
			if len(args) > 1 {
				ls.End = args[1]
			}
			if len(args) > 2 {
				ls.Step = args[2]
			}
			if len(args) > 3 {
				ls.Var = args[3]
			}
			stopMap = map[string]bool{"变量循环尾": true, "循环尾": true}
		}
		inner, term, err := p.parseBlock(stopMap)
		if err != nil {
			return nil, err
		}
		ls.Block = inner
		if term == "循环判断尾" {
			code, cm := p.cur()
			_, rest2 := splitKeyword(code)
			endArgs, err := p.parseExprList(rest2)
			if err != nil {
				return nil, err
			}
			ls.Condition = firstOf(endArgs)
			ls.CommentOnEnd = cm
		}
		if term == "" {
			return nil, fmt.Errorf("%s 缺少结束标记", kw)
		}
		p.idx++
		return ls, nil
	case "判断", "判断开始":
		p.idx++
		sw := &SwitchStmt{}
		for {
			code, _ := p.cur()
			k2, r2 := splitKeyword(code)
			if k2 == "判断某 Case" || k2 == "判断某分支" || k2 == "判断" {
				_, caseComment := p.cur()
				args, err := p.parseExprList(r2)
				if err != nil {
					return nil, err
				}
				p.idx++
				blk, term, err := p.parseBlock(map[string]bool{"判断某 Case": true, "判断某分支": true, "判断": true, "默认": true, "判断结束": true})
				if err != nil {
					return nil, err
				}
				ci := &CaseInfo{Condition: firstOf(args), Block: blk, Comment: caseComment}
				// __标记(n, cond) 里的标志位属于「分支调用」，提升到 CaseInfo 上
				if c, ok := ci.Condition.(*Call); ok && c.ExtraFlags != 0 {
					ci.Flags = c.ExtraFlags
					c.ExtraFlags = 0
				}
				sw.Cases = append(sw.Cases, ci)
				if term == "判断结束" || term == "" {
					p.idx++
					if term == "" {
						return nil, fmt.Errorf("判断 缺少结束标记")
					}
					return sw, nil
				}
				continue
			}
			if k2 == "默认" {
				p.idx++
				blk, term, err := p.parseBlock(map[string]bool{"判断结束": true})
				if err != nil {
					return nil, err
				}
				sw.DefaultBlock = blk
				if term != "判断结束" {
					return nil, fmt.Errorf("判断 缺少结束标记")
				}
				p.idx++
				return sw, nil
			}
			if k2 == "判断结束" {
				p.idx++
				return sw, nil
			}
			if k2 == "" && strings.TrimSpace(code) == "" {
				p.idx++
				return sw, nil
			}
			return nil, fmt.Errorf("判断 内部出现意外语句: %q", code)
		}
	}
	return nil, fmt.Errorf("意外的结束标记 %q", kw)
}

// splitAssign 在顶层（不在字符串/括号里）找第一个赋值号，拆成左右两段。
// 「＝」一定表示赋值；半角「=」要排除 ==、!=、<=、>=、?= 这些比较运算符。
func splitAssign(code string) (string, string, bool) {
	rs := []rune(code)
	depth := 0
	inStr := false
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '“', '”':
			inStr = !inStr
			continue
		case '(', '[', '{':
			if !inStr {
				depth++
			}
			continue
		case ')', ']', '}':
			if !inStr {
				depth--
			}
			continue
		}
		if inStr || depth != 0 {
			continue
		}
		if r == '＝' {
			return string(rs[:i]), string(rs[i+1:]), true
		}
		if r == '=' {
			prevEq := i > 0 && (rs[i-1] == '=' || rs[i-1] == '!' || rs[i-1] == '<' || rs[i-1] == '>' || rs[i-1] == '?')
			nextEq := i+1 < len(rs) && rs[i+1] == '='
			if prevEq || nextEq {
				continue
			}
			return string(rs[:i]), string(rs[i+1:]), true
		}
	}
	return "", "", false
}

func firstOf(es []Expr) Expr {
	if len(es) > 0 {
		return es[0]
	}
	return nil
}

// FormatStmts 把语句树渲染为文本（供目录模式逐文件写出）。
func FormatStmts(stmts []Stmt, nm *NameMap) string {
	var b strings.Builder
	writeStmts(&b, stmts, 1, nm)
	return b.String()
}

// resolveIntText 辅助：把数字文本解析为 int32。
func resolveIntText(s string) (int32, error) {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 32)
	if err != nil {
		return 0, err
	}
	return int32(v), nil
}

// parseUnexamined 解析 `(lib, mid, flags, “代码”)` 或 `(“代码”)` 形式的未审查语句。
func (p *stmtParser) parseUnexamined(rest string) (Stmt, error) {
	b64 := strings.HasPrefix(rest, "B64")
	if b64 {
		rest = strings.TrimPrefix(rest, "B64")
	}
	args, err := parenArgs(rest)
	if err != nil {
		return nil, err
	}
	st := &UnexaminedStmt{LibraryID: -1}
	if len(args) == 0 {
		return st, nil
	}
	if len(args) >= 4 {
		lib, e1 := resolveIntText(args[0])
		mid, e2 := resolveIntText(args[1])
		fl, e3 := resolveIntText(args[2])
		if e1 == nil && e2 == nil && e3 == nil {
			st.LibraryID, st.MethodID, st.Flags = lib, mid, int16(fl)
		}
		args = args[3:]
	}
	code := args[0]
	if strings.HasPrefix(code, "“") && strings.HasSuffix(code, "”") {
		code = code[len("“") : len(code)-len("”")]
	}
	if b64 {
		raw, err := base64.StdEncoding.DecodeString(code)
		if err != nil {
			return nil, fmt.Errorf("未审查代码 base64 解码失败: %v", err)
		}
		st.Code = string(raw)
		return st, nil
	}
	st.Code = code
	return st, nil
}
