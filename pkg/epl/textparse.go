package epl

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 本文件实现「易语言文本 → AST」的解析器，是 textcode.go + assembler.go 的逆过程。
// 有了它，目录模式下修改过的 .txt 才能真正重新编译回字节码，而不是复制原始文件。

// ---------- 词法分析 ----------

type tokKind int

const (
	tkEOF tokKind = iota
	tkIdent
	tkNumber
	tkString
	tkOp
	tkLParen
	tkRParen
	tkLBrace
	tkRBrace
	tkLBracket
	tkRBracket
	tkComma
	tkAmp
	tkDate
	tkStar
)

type token struct {
	kind  tokKind
	s     string
	num   float64
	isInt bool
	pos   int
}

func (t token) String() string {
	switch t.kind {
	case tkEOF:
		return "<结束>"
	case tkNumber:
		return strconv.FormatFloat(t.num, 'g', -1, 64)
	case tkString:
		return "“" + t.s + "”"
	}
	return t.s
}

func isNameRune(r rune) bool {
	if r == '_' || r == '#' {
		return true
	}
	if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
		return true
	}
	if r >= 0x4E00 && r <= 0x9FFF {
		return true
	}
	if r >= 0x3400 && r <= 0x4DBF {
		return true
	}
	return false
}

// tokenize 把一行源码切成 token 流。
func tokenize(src string) ([]token, error) {
	var out []token
	rs := []rune(src)
	i := 0
	for i < len(rs) {
		c := rs[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '[':
			// 日期时间常量 [2020年01月02日] / [@43831.5]；否则按数组下标处理
			start := i
			j := i + 1
			for j < len(rs) && rs[j] != ']' {
				if rs[j] == '[' || rs[j] == '(' || rs[j] == ')' || rs[j] == '“' {
					j = -1
					break
				}
				j++
			}
			if j > start && j < len(rs) && isDateLiteral(string(rs[start+1:j])) {
				out = append(out, token{kind: tkDate, s: string(rs[start+1 : j]), pos: start})
				i = j + 1
				continue
			}
			out = append(out, token{kind: tkLBracket, s: "[", pos: start})
			i++
		case c == '“' || c == '”' || c == '"':
			// 字符串：从 “ 到下一个 ”（或配对的 "）
			start := i
			open := c
			j := i + 1
			var b strings.Builder
			closed := false
			for j < len(rs) {
				if open == '“' && rs[j] == '”' {
					closed = true
					j++
					break
				}
				if open == '"' && rs[j] == '"' {
					closed = true
					j++
					break
				}
				b.WriteRune(rs[j])
				j++
			}
			if !closed {
				return nil, fmt.Errorf("字符串未闭合（位置 %d）", start)
			}
			out = append(out, token{kind: tkString, s: b.String(), pos: start})
			i = j
		case c >= '0' && c <= '9':
			start := i
			j := i
			for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
				j++
			}
			isInt := true
			if j < len(rs) && rs[j] == '.' && j+1 < len(rs) && rs[j+1] >= '0' && rs[j+1] <= '9' {
				isInt = false
				j++
				for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
					j++
				}
			}
			if j < len(rs) && (rs[j] == 'e' || rs[j] == 'E') {
				k := j + 1
				if k < len(rs) && (rs[k] == '+' || rs[k] == '-') {
					k++
				}
				if k < len(rs) && rs[k] >= '0' && rs[k] <= '9' {
					isInt = false
					j = k
					for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
						j++
					}
				}
			}
			text := string(rs[start:j])
			v, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, fmt.Errorf("数字无法解析: %s", text)
			}
			out = append(out, token{kind: tkNumber, s: text, num: v, isInt: isInt, pos: start})
			i = j
		case isNameRune(c):
			start := i
			j := i
			for j < len(rs) && isNameRune(rs[j]) {
				j++
			}
			out = append(out, token{kind: tkIdent, s: string(rs[start:j]), pos: start})
			i = j
		default:
			// 运算符 / 分隔符
			two := ""
			if i+1 < len(rs) {
				two = string(rs[i : i+2])
			}
			switch two {
			case "==", "!=", "<=", ">=", "?=", "&&", "||":
				out = append(out, token{kind: tkOp, s: two, pos: i})
				i += 2
				continue
			}
			switch c {
			case '(':
				out = append(out, token{kind: tkLParen, s: "(", pos: i})
			case ')':
				out = append(out, token{kind: tkRParen, s: ")", pos: i})
			case '{':
				out = append(out, token{kind: tkLBrace, s: "{", pos: i})
			case '}':
				out = append(out, token{kind: tkRBrace, s: "}", pos: i})
			case '[':
				out = append(out, token{kind: tkLBracket, s: "[", pos: i})
			case ']':
				out = append(out, token{kind: tkRBracket, s: "]", pos: i})
			case ',':
				out = append(out, token{kind: tkComma, s: ",", pos: i})
			case '&':
				out = append(out, token{kind: tkAmp, s: "&", pos: i})
			case '+', '-', '*', '/', '\\', '%', '<', '>', '=', '.':
				out = append(out, token{kind: tkOp, s: string(c), pos: i})
			default:
				return nil, fmt.Errorf("无法识别的字符 %q（位置 %d）", string(c), i)
			}
			i++
		}
	}
	out = append(out, token{kind: tkEOF, pos: len(rs)})
	return out, nil
}

// ---------- 语法分析 ----------

// TextEnv 提供文本里名字到内部 ID 的解析能力。
type TextEnv struct {
	Methods  map[string]int32            // 子程序名 → ID
	Dlls     map[string]int32            // DLL 命令名 → ID
	Consts   map[string]int32            // 常量名 → ID
	Globals  map[string]int32            // 全局/程序集变量名 → ID
	Structs  map[string]int32            // 数据类型名 → ID
	Members  map[string]int32            // 自定义数据类型成员名 → ID
	LibIndex map[string]int32            // 支持库文件名/名称 → 序号
	LibCmds  map[string][2]int32         // "库名.命令名" → (库序号, 命令号)
	BareCmds map[string][2]int32         // 不带库前缀的命令名 → (库序号, 命令号)，全库唯一时才有
	Locals   map[int32]map[string]int32  // 子程序 ID → (局部变量/参数名 → ID)
	MethodByClass map[int32]map[string]int32 // 程序集 ID → (子程序名 → ID)
	Objects  map[string]int32            // 窗口/控件名 → ID
	MemberRefs map[string][2]int32       // 成员名 → (结构ID, 成员ID)
	AllVars  map[string]int32            // 所有变量名 → ID（跨作用域兜底）
	ClassVars map[int32]map[string]int32  // 程序集 ID → (程序集变量名 → ID)
	CurClass  int32
	CurMethod int32
}

func NewTextEnv() *TextEnv {
	return &TextEnv{
		Methods: map[string]int32{}, Dlls: map[string]int32{}, Consts: map[string]int32{},
		Globals: map[string]int32{}, Structs: map[string]int32{}, Members: map[string]int32{},
		LibIndex: map[string]int32{}, LibCmds: map[string][2]int32{}, BareCmds: map[string][2]int32{}, Objects: map[string]int32{}, MemberRefs: map[string][2]int32{}, AllVars: map[string]int32{},
		ClassVars: map[int32]map[string]int32{},
		Locals: map[int32]map[string]int32{},
	}
}

// normalizeExprText 把易语言源码里的全角运算符换成内部使用的半角写法。
// 字符串（“ ”）里的内容原样保留。
func normalizeExprText(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inStr := false
	for _, r := range src {
		if r == '“' || r == '”' {
			inStr = !inStr
			b.WriteRune(r)
			continue
		}
		if inStr {
			b.WriteRune(r)
			continue
		}
		switch r {
		case '＝':
			b.WriteString("==")
		case '≠':
			b.WriteString("!=")
		case '≤':
			b.WriteString("<=")
		case '≥':
			b.WriteString(">=")
		case '＜':
			b.WriteString("<")
		case '＞':
			b.WriteString(">")
		case '＋':
			b.WriteString("+")
		case '－':
			b.WriteString("-")
		case '×':
			b.WriteString("*")
		case '÷':
			b.WriteString("/")
		case '＼':
			b.WriteString("\\")
		case '％':
			b.WriteString("%")
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = strings.ReplaceAll(out, " 且 ", " && ")
	out = strings.ReplaceAll(out, " 或 ", " || ")
	return out
}

type parser struct {
	toks []token
	pos  int
	env  *TextEnv
}

func newParser(src string, env *TextEnv) (*parser, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	return &parser{toks: toks, env: env}, nil
}

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) next() token { t := p.toks[p.pos]; if p.pos < len(p.toks)-1 { p.pos++ }; return t }
func (p *parser) accept(k tokKind, s string) bool {
	t := p.peek()
	if t.kind == k && (s == "" || t.s == s) {
		p.next()
		return true
	}
	return false
}
func (p *parser) expect(k tokKind, s string) (token, error) {
	t := p.peek()
	if t.kind != k || (s != "" && t.s != s) {
		return t, fmt.Errorf("期望 %q，得到 %q", s, t.String())
	}
	return p.next(), nil
}

// 运算符优先级：数值越小结合越紧。
type opInfo struct {
	sym  string
	prec int
	kind int // 1 一元 / 2 二元
	mid  int32
}

var textOps = []opInfo{
	{"*", 2, 2, 15}, {"/", 2, 2, 16}, {"\\", 3, 2, 17}, {"%", 4, 2, 18},
	{"+", 5, 2, 19}, {"-", 5, 2, 20},
	{"==", 6, 3, 38}, {"!=", 6, 3, 39}, {"<", 6, 3, 40}, {">", 6, 3, 41},
	{"<=", 6, 3, 42}, {">=", 6, 3, 43}, {"?=", 6, 3, 44},
	{"&&", 7, 2, 45}, {"||", 8, 2, 46},
	{"=", 9, 3, 52},
}

func findOp(sym string) *opInfo {
	for i := range textOps {
		if textOps[i].sym == sym {
			return &textOps[i]
		}
	}
	return nil
}

// ParseExprText 解析一段表达式文本。
func ParseExprText(src string, env *TextEnv) (Expr, error) {
	p, err := newParser(normalizeExprText(src), env)
	if err != nil {
		return nil, err
	}
	e, err := p.parseBinary(9)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tkEOF {
		return nil, fmt.Errorf("表达式尾部多余内容 %q", p.peek().String())
	}
	return unwrapParens(e), nil
}

// flatOp 标识在字节码中以多元调用形式存在的运算符。
var flatOp = map[int32]bool{15: true, 16: true, 17: true, 18: true, 19: true, 20: true, 45: true, 46: true}

// parseBinary 解析二元表达式，maxPrec 为允许的最大优先级数值（越大越松）。
func (p *parser) parseBinary(maxPrec int) (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tkOp {
			break
		}
		op := findOp(t.s)
		if op == nil || op.prec > maxPrec {
			break
		}
		p.next()
		nextMax := op.prec - 1
		if op.mid == 52 { // 赋值右结合
			nextMax = op.prec
		}
		right, err := p.parseBinary(nextMax)
		if err != nil {
			return nil, err
		}
		right = unwrapParens(right)
		// 可折叠运算符（+ * && 等）在原字节码中是多元调用，这里把左结合链合并成同一调用。
		// 显式括号写出来的子树不能被并入，否则 (a-b)-c 会变成 a-b-c。
		if flatOp[op.mid] {
			if _, paren := left.(*ParenExpr); !paren {
				if prev, ok := left.(*Call); ok && prev.LibraryID == 0 && prev.MethodID == op.mid && prev.Target == nil {
					prev.Params = append(prev.Params, right)
					continue
				}
			}
		}
		left = &Call{LibraryID: 0, MethodID: op.mid, Params: []Expr{unwrapParens(left), right}}
	}
	return left, nil
}

// unwrapParens 去掉 AST 里的显式括号标记（括号只用于影响折叠，不进入字节码）。
func unwrapParens(e Expr) Expr {
	switch x := e.(type) {
	case nil:
		return nil
	case *ParenExpr:
		return unwrapParens(x.Inner)
	case *AccessMember:
		x.Target = unwrapParens(x.Target)
	case *AccessArray:
		x.Target = unwrapParens(x.Target)
		x.Index = unwrapParens(x.Index)
	case *Call:
		x.Target = unwrapParens(x.Target)
		for i := range x.Params {
			x.Params[i] = unwrapParens(x.Params[i])
		}
	case *ArrayLit:
		for i := range x.Items {
			x.Items[i] = unwrapParens(x.Items[i])
		}
	}
	return e
}

// unwrapStmtParens 递归清理整棵语句树里的括号标记。
func unwrapStmtParens(stmts []Stmt) {
	for _, s := range stmts {
		switch st := s.(type) {
		case *ExprStmt:
			st.Expr = unwrapParens(st.Expr)
		case *IfStmt:
			st.Condition = unwrapParens(st.Condition)
			unwrapStmtParens(st.Block)
		case *IfElseStmt:
			st.Condition = unwrapParens(st.Condition)
			unwrapStmtParens(st.BlockTrue)
			unwrapStmtParens(st.BlockFalse)
		case *LoopStmt:
			st.Condition = unwrapParens(st.Condition)
			st.Count = unwrapParens(st.Count)
			st.Start = unwrapParens(st.Start)
			st.End = unwrapParens(st.End)
			st.Step = unwrapParens(st.Step)
			st.Var = unwrapParens(st.Var)
			unwrapStmtParens(st.Block)
		case *SwitchStmt:
			for _, c := range st.Cases {
				c.Condition = unwrapParens(c.Condition)
				unwrapStmtParens(c.Block)
			}
			unwrapStmtParens(st.DefaultBlock)
		}
	}
}

func (p *parser) parseUnary() (Expr, error) {
	if t := p.peek(); t.kind == tkOp && t.s == "-" {
		p.next()
		inner, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		// 负数字面量直接折叠（与编译器一致）
		switch x := inner.(type) {
		case *NumberLit:
			if x.IsInt {
				return &NumberLit{Value: -x.Value, IsInt: true, IntVal: -x.IntVal}, nil
			}
			return &NumberLit{Value: -x.Value}, nil
		case *DateTimeLit:
			return &DateTimeLit{OADate: -x.OADate}, nil
		}
		return &Call{LibraryID: 0, MethodID: 21, Params: []Expr{unwrapParens(inner)}}, nil
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() (Expr, error) {
	e, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == tkOp && t.s == "." {
			p.next()
			name, err := p.expect(tkIdent, "")
			if err != nil {
				return nil, err
			}
			e, err = p.buildMember(e, name.s)
			if err != nil {
				return nil, err
			}
			continue
		}
		if t.kind == tkLBracket {
			p.next()
			idx, err := p.parseBinary(9)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(tkRBracket, ""); err != nil {
				return nil, err
			}
			e = &AccessArray{Target: e, Index: idx}
			continue
		}
		break
	}
	return e, nil
}

func (p *parser) buildMember(target Expr, name string) (Expr, error) {
	// 支持库成员显式标记：__成员(lib,typ,mid)
	if name == "__字段" && p.peek().kind == tkLParen {
		p.next()
		sid, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkComma, ""); err != nil { return nil, err }
		mid, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &AccessMember{Target: target, StructID: int32(sid), MemberID: int32(mid)}, nil
	}
	if name == "__成员" && p.peek().kind == tkLParen {
		p.next()
		lib, err := p.expectNumber()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tkComma, ""); err != nil {
			return nil, err
		}
		typ, err := p.expectNumber()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tkComma, ""); err != nil {
			return nil, err
		}
		mid, err := p.expectNumber()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tkRParen, ""); err != nil {
			return nil, err
		}
		return &AccessMember{Target: target, LibraryID: int32(lib), StructID: int32(typ), MemberID: int32(mid), IsLib: true}, nil
	}
	if ref, ok := p.env.MemberRefs[name]; ok {
		return &AccessMember{Target: target, StructID: ref[0], MemberID: ref[1]}, nil
	}
	if id, ok := p.env.Objects[name]; ok {
		return &AccessMember{Target: target, MemberID: id}, nil
	}
	if id, ok := parseAutoID(name); ok {
		return &AccessMember{Target: target, MemberID: id}, nil
	}
	return nil, fmt.Errorf("未知数据类型成员 %q", name)
}

func (p *parser) expectNumber() (int64, error) {
	neg := false
	if p.peek().kind == tkOp && p.peek().s == "-" {
		p.next()
		neg = true
	}
	t, err := p.expect(tkNumber, "")
	if err != nil {
		return 0, err
	}
	v := int64(t.num)
	if neg {
		v = -v
	}
	return v, nil
}

// parseAutoID 解析 __标识_XXXXXXXX 形式的自动命名。
func parseAutoID(name string) (int32, bool) {
	const pfx = "__标识_"
	if !strings.HasPrefix(name, pfx) {
		return 0, false
	}
	v, err := strconv.ParseUint(name[len(pfx):], 16, 32)
	if err != nil {
		return 0, false
	}
	return int32(uint32(v)), true
}

func (p *parser) parsePrimary() (Expr, error) {
	t := p.peek()
	switch t.kind {
	case tkNumber:
		p.next()
		if t.isInt {
			return &NumberLit{Value: t.num, IsInt: true, IntVal: int32(int64(t.num))}, nil
		}
		return &NumberLit{Value: t.num}, nil
	case tkString:
		p.next()
		return &StringLit{Value: t.s}, nil
	case tkLParen:
		p.next()
		e, err := p.parseBinary(9)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tkRParen, ""); err != nil {
			return nil, err
		}
		return &ParenExpr{Inner: e}, nil
	case tkLBrace:
		p.next()
		arr := &ArrayLit{}
		for {
			if p.accept(tkRBrace, "") {
				break
			}
			it, err := p.parseBinary(9)
			if err != nil {
				return nil, err
			}
			arr.Items = append(arr.Items, it)
			if p.accept(tkComma, "") {
				continue
			}
			if _, err := p.expect(tkRBrace, ""); err != nil {
				return nil, err
			}
			break
		}
		return arr, nil
	case tkLBracket:
		// 日期时间常量 [2020年01月02日 03时04分05秒]
		p.next()
		var b strings.Builder
		for p.peek().kind != tkRBracket && p.peek().kind != tkEOF {
			b.WriteString(p.next().String())
		}
		if _, err := p.expect(tkRBracket, ""); err != nil {
			return nil, err
		}
		oa, err := parseDateText(b.String())
		if err != nil {
			return nil, err
		}
		return &DateTimeLit{OADate: oa}, nil
	case tkDate:
		p.next()
		oa, err := parseDateText(t.s)
		if err != nil {
			return nil, err
		}
		return &DateTimeLit{OADate: oa}, nil
	case tkAmp:
		p.next()
		name, err := p.expect(tkIdent, "")
		if err != nil {
			return nil, err
		}
		if id, ok := p.env.Methods[name.s]; ok {
			return &MethodPtr{MethodID: id}, nil
		}
		if id, ok := parseAutoID(name.s); ok {
			return &MethodPtr{MethodID: id}, nil
		}
		return nil, fmt.Errorf("未知子程序 %q", name.s)
	case tkIdent:
		p.next()
		return p.buildIdent(t.s)
	}
	return nil, fmt.Errorf("无法解析的表达式起始 %q", t.String())
}

func (p *parser) buildIdent(name string) (Expr, error) {
	if name == "__调用目标" && p.peek().kind == tkLParen {
		p.next()
		lib, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkComma, ""); err != nil { return nil, err }
		mid, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkComma, ""); err != nil { return nil, err }
		target, err := p.parseBinary(9)
		if err != nil { return nil, err }
		var params []Expr
		for p.accept(tkComma, "") {
			if p.peek().kind == tkRParen {
				params = append(params, &DefaultValue{})
				break
			}
			if p.peek().kind == tkComma {
				params = append(params, &DefaultValue{})
				continue
			}
			e, err := p.parseBinary(9)
			if err != nil { return nil, err }
			params = append(params, e)
		}
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &Call{LibraryID: int32(lib), MethodID: int32(mid), Target: target, Params: params}, nil
	}
	if name == "__变量" && p.peek().kind == tkLParen {
		p.next()
		id, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &Variable{ID: int32(id)}, nil
	}
	if name == "__方法指针" && p.peek().kind == tkLParen {
		p.next()
		id, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &MethodPtr{MethodID: int32(id)}, nil
	}
	if name == "__本对象" && p.peek().kind == tkLParen {
		p.next()
		inner, err := p.parseBinary(9)
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &NaVRef{Inner: unwrapParens(inner)}, nil
	}
	if name == "__标记" && p.peek().kind == tkLParen {
		p.next()
		fl, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkComma, ""); err != nil { return nil, err }
		inner, err := p.parseBinary(9)
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		c, ok := unwrapParens(inner).(*Call)
		if !ok {
			return nil, fmt.Errorf("__标记 只能用于调用表达式")
		}
		c.ExtraFlags |= int16(fl)
		return c, nil
	}
	if name == "__子程序" && p.peek().kind == tkLParen {
		p.next()
		id, err := p.expectNumber()
		if err != nil { return nil, err }
		var params []Expr
		for p.accept(tkComma, "") {
			if p.peek().kind == tkRParen {
				params = append(params, &DefaultValue{})
				break
			}
			if p.peek().kind == tkComma {
				params = append(params, &DefaultValue{})
				continue
			}
			e, err := p.parseBinary(9)
			if err != nil { return nil, err }
			params = append(params, e)
		}
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &Call{LibraryID: -2, MethodID: int32(id), Params: params}, nil
	}
	if name == "__DLL" && p.peek().kind == tkLParen {
		p.next()
		id, err := p.expectNumber()
		if err != nil { return nil, err }
		var params []Expr
		for p.accept(tkComma, "") {
			if p.peek().kind == tkRParen {
				params = append(params, &DefaultValue{})
				break
			}
			if p.peek().kind == tkComma {
				params = append(params, &DefaultValue{})
				continue
			}
			e, err := p.parseBinary(9)
			if err != nil { return nil, err }
			params = append(params, e)
		}
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &Call{LibraryID: -3, MethodID: int32(id), Params: params}, nil
	}
	if (name == "__常量" || name == "__库常量") && p.peek().kind == tkLParen {
		p.next()
		first, err := p.expectNumber()
		if err != nil { return nil, err }
		if name == "__常量" {
			if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
			return &ConstantRef{LibraryID: -2, ConstantID: int32(first)}, nil
		}
		if _, err := p.expect(tkComma, ""); err != nil { return nil, err }
		second, err := p.expectNumber()
		if err != nil { return nil, err }
		if _, err := p.expect(tkRParen, ""); err != nil { return nil, err }
		return &ConstantRef{LibraryID: int32(first), ConstantID: int32(second)}, nil
	}
	switch name {
	case "真":
		return &BoolLit{Value: true}, nil
	case "假":
		return &BoolLit{Value: false}, nil
	case "__空命令":
		return nil, nil
	case "__默认值":
		return &DefaultValue{}, nil
	}
	// 枚举_结构_库_成员
	if strings.HasPrefix(name, "枚举_") {
		parts := strings.Split(name[len("枚举_"):], "_")
		if len(parts) == 3 {
			a, e1 := strconv.Atoi(parts[0])
			b, e2 := strconv.Atoi(parts[1])
			c, e3 := strconv.Atoi(parts[2])
			if e1 == nil && e2 == nil && e3 == nil {
				return &EnumConstant{StructID: int32(a), LibraryID: int32(b), MemberID: int32(c)}, nil
			}
		}
	}
	// 支持库限定调用：库名.命令名 (...)
	if _, isLib := p.env.LibIndex[name]; isLib && p.peek().kind == tkOp && p.peek().s == "." {
		p.next()
		cmd, err := p.expect(tkIdent, "")
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tkLParen {
			return nil, fmt.Errorf("库名限定后缺少调用: %s.%s", name, cmd.s)
		}
		return p.parseCall(name+"."+cmd.s, nil)
	}
	// 调用：名称后紧跟括号
	if p.peek().kind == tkLParen {
		return p.parseCall(name, nil)
	}
	// 值：变量 / 常量 / 窗口控件 / 自定义数据类型
	if id, ok := p.env.Locals[p.env.CurMethod][name]; ok {
		return &Variable{ID: id}, nil
	}
	if cv, ok := p.env.ClassVars[p.env.CurClass]; ok {
		if id, ok := cv[name]; ok {
			return &Variable{ID: id}, nil
		}
	}
	if id, ok := p.env.Globals[name]; ok {
		return &Variable{ID: id}, nil
	}
	if id, ok := p.env.Objects[name]; ok {
		return &Variable{ID: id}, nil
	}
	if id, ok := p.env.Consts[name]; ok {
		return &ConstantRef{LibraryID: -2, ConstantID: id}, nil
	}
	if id, ok := parseAutoID(name); ok {
		return &Variable{ID: id}, nil
	}
	if id, ok := p.env.AllVars[name]; ok {
		return &Variable{ID: id}, nil
	}
	if id, ok := p.env.Structs[name]; ok {
		return &Variable{ID: id}, nil
	}
	return nil, fmt.Errorf("未知标识符 %q", name)
}

// parseCall 解析 `名称 (参数...)`。
func (p *parser) parseCall(name string, target Expr) (Expr, error) {
	if _, err := p.expect(tkLParen, ""); err != nil {
		return nil, err
	}
	params, err := p.parseParamTail()
	if err != nil {
		return nil, err
	}
	return p.resolveCall(name, target, params)
}

// parseParamTail 解析参数列表剩余部分（已消费左括号）。
func (p *parser) parseParamTail() ([]Expr, error) {
	var params []Expr
	if p.accept(tkRParen, "") {
		return params, nil
	}
	for {
		if p.peek().kind == tkComma {
			p.next()
			params = append(params, &DefaultValue{})
			if p.accept(tkRParen, "") {
				// `f(, )` 这种「首参数缺省」写法，逗号两侧各一个缺省值
				params = append(params, &DefaultValue{})
				return params, nil
			}
			continue
		}
		e, err := p.parseBinary(9)
		if err != nil {
			return nil, err
		}
		params = append(params, e)
		if p.accept(tkComma, "") {
			if p.peek().kind == tkRParen {
				params = append(params, &DefaultValue{})
				p.next()
				return params, nil
			}
			continue
		}
		if _, err := p.expect(tkRParen, ""); err != nil {
			return nil, err
		}
		return params, nil
	}
}

// resolveCall 把调用名解析成 (库号, 方法号)。
func (p *parser) resolveCall(name string, target Expr, params []Expr) (Expr, error) {
	// 库名.命令N / 库名.命令名
	if i := strings.IndexByte(name, '.'); i > 0 {
		libName, cmd := name[:i], name[i+1:]
		if key, ok := p.env.LibIndex[libName]; ok {
			if strings.HasPrefix(cmd, "命令#") {
				n, err := strconv.Atoi(cmd[len("命令#"):])
				if err == nil {
					return &Call{LibraryID: key, MethodID: int32(n), Target: target, Params: params}, nil
				}
			}
			if v, ok := p.env.LibCmds[libName+"."+cmd]; ok {
				return &Call{LibraryID: v[0], MethodID: v[1], Target: target, Params: params}, nil
			}
		}
	}
	if id, ok := p.env.resolveMethod(name); ok {
		return &Call{LibraryID: -2, MethodID: id, Target: target, Params: params}, nil
	}
	if id, ok := p.env.Dlls[name]; ok {
		return &Call{LibraryID: -3, MethodID: id, Target: target, Params: params}, nil
	}
	// 不带库前缀的支持库命令（如 信息框 / 到文本），全库唯一时才能这样写
	if v, ok := p.env.BareCmds[name]; ok {
		return &Call{LibraryID: v[0], MethodID: v[1], Target: target, Params: params}, nil
	}
	if id, ok := parseAutoID(name); ok {
		return &Call{LibraryID: -2, MethodID: id, Target: target, Params: params}, nil
	}
	return nil, fmt.Errorf("未知命令 %q", name)
}

// parseDateText 解析日期时间常量文本。
// 支持 [2020年01月02日]、[2020年01月02日 03时04分05秒] 与 [@43831.500011574]（原始 OADate）。
func parseDateText(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "@") {
		return strconv.ParseFloat(strings.TrimSpace(s[1:]), 64)
	}
	s = strings.ReplaceAll(s, " ", "")
	var y, mo, d, hh, mm, ss, ms int
	// 中文格式
	rest := s
	readNum := func(stop string) int {
		i := strings.Index(rest, stop)
		if i < 0 {
			return -1
		}
		v, err := strconv.Atoi(rest[:i])
		if err != nil {
			return -1
		}
		rest = rest[i+len(stop):]
		return v
	}
	if v := readNum("年"); v < 0 {
		return 0, fmt.Errorf("日期格式错误: %s", s)
	} else {
		y = v
	}
	if v := readNum("月"); v < 0 {
		return 0, fmt.Errorf("日期格式错误: %s", s)
	} else {
		mo = v
	}
	if v := readNum("日"); v < 0 {
		return 0, fmt.Errorf("日期格式错误: %s", s)
	} else {
		d = v
	}
	if rest != "" {
		if v := readNum("时"); v >= 0 {
			hh = v
			if v := readNum("分"); v >= 0 {
				mm = v
			}
			// 秒可能带小数
			if i := strings.Index(rest, "秒"); i >= 0 {
				sec := rest[:i]
				rest = rest[i+len("秒"):]
				if j := strings.Index(sec, "."); j >= 0 {
					ss, _ = strconv.Atoi(sec[:j])
					frac := sec[j+1:]
					for len(frac) < 3 {
						frac += "0"
					}
					ms, _ = strconv.Atoi(frac[:3])
				} else {
					ss, _ = strconv.Atoi(sec)
				}
			}
		}
	}
	return dateToOADate(y, mo, d, hh, mm, ss, ms), nil
}

func timeDate(y, mo, d int) time.Time { return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC) }

// dateToOADate 把日期时间转成 OADate（基准 1899-12-30）。
func dateToOADate(y, mo, d, hh, mm, ss, ms int) float64 {
	t := timeDate(y, mo, d)
	base := timeDate(1899, 12, 30)
	days := float64(t.Sub(base).Hours() / 24)
	frac := (float64(hh)*3600 + float64(mm)*60 + float64(ss) + float64(ms)/1000) / 86400
	return days + frac
}

// isDateLiteral 判断方括号内容是否为日期常量（而非数组下标）。
func isDateLiteral(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "@") {
		return true
	}
	hasDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			hasDigit = true
			break
		}
	}
	if !hasDigit {
		return false
	}
	return strings.Contains(s, "年") || strings.Contains(s, "时") || strings.Contains(s, "分")
}
