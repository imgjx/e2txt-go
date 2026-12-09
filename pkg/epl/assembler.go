package epl

import (
	"fmt"
)

// 本文件实现字节码的重新编码（assembler），是反编译器 expr.go/stmt.go 的逆过程。
// 有了它，结构化模型（经文本/JSON 编辑后）即可重新生成方法体的 6 段 CodeData。

const idNaVInt = int32(0x0500FFFE)

// codeAssembler 汇总一次方法体编码产生的 6 段字节流。
type codeAssembler struct {
	lineOffset   *Writer
	blockOffset  *Writer
	methodRef    *Writer
	variableRef  *Writer
	constantRef  *Writer
	expr         *Writer
}

func newCodeAssembler() *codeAssembler {
	return &codeAssembler{
		lineOffset: NewWriter(), blockOffset: NewWriter(),
		methodRef: NewWriter(), variableRef: NewWriter(),
		constantRef: NewWriter(), expr: NewWriter(),
	}
}

func (a *codeAssembler) offset() int32 { return int32(len(a.expr.Bytes())) }

// writeBStr 对应 WriteBStr(dec, value)：null → int32(0)，否则 int32(len+1)+bytes+0。
func writeBStr(w *Writer, s string) {
	b, _ := gbkEncode(s)
	w.WriteInt32(int32(len(b) + 1))
	w.WriteBytes(b)
	w.WriteByte(0)
}

// blockScope 对应 NewBlock(type)：在 BlockOffset 写 [type, startOffset, endOffset]，
// 结束时回填 endOffset（当前 ExpressionData 偏移）。
type blockScope struct {
	a       *codeAssembler
	typ     byte
	endPos  int
}

func (a *codeAssembler) newBlock(typ byte) *blockScope {
	a.blockOffset.WriteByte(typ)
	a.blockOffset.WriteInt32(a.offset())
	pos := len(a.blockOffset.Bytes())
	a.blockOffset.WriteInt32(0)
	return &blockScope{a: a, endPos: pos}
}

func (b *blockScope) close() {
	end := b.a.offset()
	buf := b.a.blockOffset.buf
	buf[b.endPos] = byte(end)
	buf[b.endPos+1] = byte(end >> 8)
	buf[b.endPos+2] = byte(end >> 16)
	buf[b.endPos+3] = byte(end >> 24)
}

// ---------- 表达式编码 ----------

func (a *codeAssembler) writeExpr(e Expr) error {
	switch x := e.(type) {
	case *NumberLit:
		// 整数写成紧凑整数（0x3B），小数写成 double（0x17）。
		// 这样用户写 123456 重建回来还是 123456，不会变成 123456.0。
		if x.IsInt {
			a.expr.WriteByte(0x3B)
			a.expr.WriteInt32(x.IntVal)
		} else {
			a.expr.WriteByte(0x17)
			a.expr.WriteUInt64(float64bits(x.Value))
		}
	case *BoolLit:
		a.expr.WriteByte(0x18)
		if x.Value { a.expr.WriteInt16(-1) } else { a.expr.WriteInt16(0) }
	case *DateTimeLit:
		a.expr.WriteByte(0x19)
		a.expr.WriteUInt64(float64bits(x.OADate))
	case *StringLit:
		a.expr.WriteByte(0x1A)
		writeBStr(a.expr, x.Value)
	case *DefaultValue:
		a.expr.WriteByte(0x16)
	case *ConstantRef:
		if x.LibraryID == -2 {
			a.constantRef.WriteInt32(a.offset())
			a.expr.WriteByte(0x1B)
			a.expr.WriteInt32(x.ConstantID)
		} else {
			a.expr.WriteByte(0x1C)
			a.expr.WriteInt16(int16(x.LibraryID + 1))
			a.expr.WriteInt16(int16(x.ConstantID + 1))
		}
	case *EnumConstant:
		a.expr.WriteByte(0x23)
		a.expr.WriteInt16(int16(x.StructID + 1))
		a.expr.WriteInt16(int16(x.LibraryID + 1))
		a.expr.WriteInt32(x.MemberID + 1)
	case *MethodPtr:
		a.methodRef.WriteInt32(a.offset())
		a.expr.WriteByte(0x1E)
		a.expr.WriteInt32(x.MethodID)
	case *ArrayLit:
		a.expr.WriteByte(0x1F)
		for _, it := range x.Items {
			if err := a.writeExpr(it); err != nil { return err }
		}
		a.expr.WriteByte(0x20)
	case *Variable, *AccessMember, *AccessArray, *NaVRef:
		return a.writeVarChain(e)
	case *Call:
		// 表达式上下文的调用：type 0x21，无注释、无屏蔽
		return a.writeCall(x, 0x21, false, "")
	case *ParenExpr:
		return a.writeExpr(x.Inner)
	case nil:
		// 空参数：写参数列表结束符
		a.expr.WriteByte(0x01)
	default:
		return fmt.Errorf("无法编码表达式类型 %T", e)
	}
	return nil
}

// writeVarRefMarker 写 0x1D 0x38 并登记变量引用偏移。
func (a *codeAssembler) writeVarRefMarker() {
	a.variableRef.WriteInt32(a.offset())
	a.expr.WriteByte(0x1D)
	a.expr.WriteByte(0x38)
}

// writeIn38Prefix 判断某表达式是否属于 In0x38Expression（写 0x1D/0x38 前缀的类型）。
func isIn38(e Expr) bool {
	switch e.(type) {
	case *Variable, *AccessMember, *AccessArray, *Call:
		return true
	}
	return false
}

// writeVarChain 写出「变量/成员/数组」链：
//   0x1D 0x38 <根ID> (<39> <成员ID> <结构ID> | <3A> <下标>)* 0x37
// 整条链只在末尾写一个 0x37（不是每段一个）。调用作为链根时不写 0x1D 前缀。
func (a *codeAssembler) writeVarChain(e Expr) error {
	root, _ := flattenChain(e)
	if nav, ok := root.(*NaVRef); ok {
		// `1D 38 <idNaV> 3A <内部表达式>`：终止符由内部表达式自带（链式表达式以 0x37 结尾，调用自带 0x01）
		a.variableRef.WriteInt32(a.offset())
		a.expr.WriteByte(0x1D)
		a.expr.WriteByte(0x38)
		a.expr.WriteInt32(idNaVInt)
		a.expr.WriteByte(0x3A)
		if err := a.writeExpr(nav.Inner); err != nil {
			return err
		}
		if !isChainLike(nav.Inner) {
			a.expr.WriteByte(0x37)
		}
		return nil
	}
	if _, ok := root.(*Call); ok {
		if err := a.writeChainSegments(e); err != nil {
			return err
		}
		a.expr.WriteByte(0x37)
		return nil
	}
	a.variableRef.WriteInt32(a.offset())
	a.expr.WriteByte(0x1D)
	if err := a.writeChainSegments(e); err != nil {
		return err
	}
	a.expr.WriteByte(0x37)
	return nil
}

// isChainLike 判断表达式编码后是否已自带 0x37 链终止符。
func isChainLike(e Expr) bool {
	switch e.(type) {
	case *Variable, *AccessMember, *AccessArray:
		return true
	}
	return false
}

// writeChainRoot 写链的根节点（变量写 0x38+ID，调用写 0x21 调用，其他用 idNaV 占位）。
func (a *codeAssembler) writeChainRoot(e Expr) error {
	switch x := e.(type) {
	case *Variable:
		a.expr.WriteByte(0x38)
		a.expr.WriteInt32(x.ID)
		return nil
	case *AccessMember, *AccessArray:
		// 链是扁平存储的：由 writeChainSegments 统一处理
		return a.writeChainSegments(e)
	case *Call:
		return a.writeCall(x, 0x21, false, "")
	case *NaVRef:
		a.expr.WriteByte(0x38)
		a.expr.WriteInt32(idNaVInt)
		a.expr.WriteByte(0x3A)
		return a.writeExpr(x.Inner)
	}
	a.expr.WriteByte(0x38)
	a.expr.WriteInt32(idNaVInt)
	a.expr.WriteByte(0x3A)
	if err := a.writeExpr(e); err != nil {
		return err
	}
	return nil
}

// flattenChain 把成员/数组访问链拆成 (根表达式, 段列表)。
func flattenChain(e Expr) (Expr, []Expr) {
	var segs []Expr
	cur := e
	for {
		switch x := cur.(type) {
		case *AccessMember:
			segs = append([]Expr{x}, segs...)
			cur = x.Target
		case *AccessArray:
			segs = append([]Expr{x}, segs...)
			cur = x.Target
		default:
			return cur, segs
		}
	}
}

// writeChainSegments 写整条链（根 + 各段），段之间不加分隔符，由调用方在链尾补一个 0x37。
func (a *codeAssembler) writeChainSegments(e Expr) error {
	root, segs := flattenChain(e)
	if err := a.writeChainRoot(root); err != nil {
		return err
	}
	for _, seg := range segs {
		switch x := seg.(type) {
		case *AccessMember:
			a.expr.WriteByte(0x39)
			if x.IsLib {
				a.expr.WriteInt32(x.MemberID + 1)
				packed := int32((uint32(x.StructID+1) & 0xFFFF) | (uint32(x.LibraryID+1) << 16))
				a.expr.WriteInt32(packed)
			} else {
				a.expr.WriteInt32(x.MemberID)
				a.expr.WriteInt32(x.StructID)
			}
		case *AccessArray:
			a.expr.WriteByte(0x3A)
			if err := a.writeIndex(x.Index); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeIndex 写下标表达式。
// 只有以 0x38 开头的「变量链」形态才需要 0x37 收尾；紧凑整数 0x3B 与调用 0x21 自身已完整。
func (a *codeAssembler) writeIndex(idx Expr) error {
	switch ix := idx.(type) {
	case *NumberLit:
		if ix.IsInt {
			a.expr.WriteByte(0x3B)
			a.expr.WriteInt32(ix.IntVal)
			return nil
		}
	case *Variable:
		a.expr.WriteByte(0x38)
		a.expr.WriteInt32(ix.ID)
		a.expr.WriteByte(0x37)
		return nil
	case *AccessMember, *AccessArray:
		if err := a.writeChainSegments(ix); err != nil {
			return err
		}
		a.expr.WriteByte(0x37)
		return nil
	}
	return a.writeExpr(idx)
}

// writeCall 对应 CallExpression.WriteTo(a, type, mask, comment)。
func (a *codeAssembler) writeCall(c *Call, typ byte, mask bool, comment string) error {
	if c.Target != nil {
		a.variableRef.WriteInt32(a.offset())
	}
	if c.LibraryID == -2 || c.LibraryID == -3 {
		a.methodRef.WriteInt32(a.offset())
	}
	a.expr.WriteByte(typ)
	a.expr.WriteInt32(c.MethodID)
	a.expr.WriteInt16(int16(c.LibraryID))
	flags := c.ExtraFlags
	if mask { flags |= 0x20 }
	if c.InvokeSpecial { flags |= 0x10 }
	a.expr.WriteInt16(flags)
	// unexamined 恒为 null
	a.expr.WriteInt32(0)
	if comment == "" {
		a.expr.WriteInt32(0)
	} else {
		writeBStr(a.expr, comment)
	}
	if c.Target == nil {
		a.expr.WriteByte(0x36)
	} else {
		if err := a.writeChainRoot(c.Target); err != nil { return err }
		a.expr.WriteByte(0x37)
	}
	// 参数列表
	for _, p := range c.Params {
		if err := a.writeExpr(p); err != nil { return err }
	}
	a.expr.WriteByte(0x01)
	return nil
}

// ---------- 语句编码 ----------

func (a *codeAssembler) writeStmtBlock(stmts []Stmt) error {
	for _, s := range stmts {
		if err := a.writeStmt(s); err != nil { return err }
	}
	return nil
}

func (a *codeAssembler) writeStmt(s Stmt) error {
	switch st := s.(type) {
	case *ExprStmt:
		a.lineOffset.WriteInt32(a.offset())
		if st.Expr == nil {
			return a.writeCall(&Call{LibraryID: st.EmptyLib, MethodID: st.EmptyMid, ExtraFlags: st.EmptyFlags}, 0x6A, st.Mask, st.Comment)
		}
		if c, ok := st.Expr.(*Call); ok {
			return a.writeCall(c, 0x6A, st.Mask, st.Comment)
		}
		// 非调用的裸表达式：包装成 ParameterList 调用
		return a.writeCall(&Call{LibraryID: 0, MethodID: 0, Params: []Expr{st.Expr}}, 0x6A, st.Mask, st.Comment)
	case *UnexaminedStmt:
		a.lineOffset.WriteInt32(a.offset())
		a.expr.WriteByte(0x6A)
		a.expr.WriteInt32(st.MethodID)
		a.expr.WriteInt16(int16(st.LibraryID))
		flags := st.Flags
		if st.Mask { flags &^= 0x40 } else { flags |= 0x40 }
		a.expr.WriteInt16(flags)
		writeBStr(a.expr, st.Code)
		a.expr.WriteInt32(0)
		a.expr.WriteByte(0x36)
		a.expr.WriteByte(0x01)
	case *IfStmt:
		a.lineOffset.WriteInt32(a.offset())
		b := a.newBlock(2)
		cond := &Call{LibraryID: 0, MethodID: 1, Params: []Expr{st.Condition}}
		if err := a.writeCall(cond, 0x6C, false, st.Comment); err != nil { return err }
		if err := a.writeStmtBlock(st.Block); err != nil { return err }
		a.expr.WriteByte(0x52)
		b.close()
		a.expr.WriteByte(0x73)
	case *IfElseStmt:
		a.lineOffset.WriteInt32(a.offset())
		b := a.newBlock(1)
		cond := &Call{LibraryID: 0, MethodID: 0, Params: []Expr{st.Condition}}
		if err := a.writeCall(cond, 0x6B, false, st.Comment); err != nil { return err }
		if err := a.writeStmtBlock(st.BlockTrue); err != nil { return err }
		a.expr.WriteByte(0x50)
		if err := a.writeStmtBlock(st.BlockFalse); err != nil { return err }
		a.expr.WriteByte(0x51)
		b.close()
		a.expr.WriteByte(0x72)
	case *LoopStmt:
		a.lineOffset.WriteInt32(a.offset())
		b := a.newBlock(3)
		mid, endMethod := a.loopHeaderIDs(st)
		head := &Call{LibraryID: 0, MethodID: mid, Params: a.loopParams(st)}
		if err := a.writeCall(head, 0x70, false, st.Comment); err != nil { return err }
		if err := a.writeStmtBlock(st.Block); err != nil { return err }
		a.expr.WriteByte(0x55)
		b.close()
		a.lineOffset.WriteInt32(a.offset())
		end := &Call{LibraryID: 0, MethodID: endMethod, Params: a.loopEndParams(st)}
		if err := a.writeCall(end, 0x71, false, st.CommentOnEnd); err != nil { return err }
	case *SwitchStmt:
		b := a.newBlock(4)
		a.expr.WriteByte(0x6D)
		for _, c := range st.Cases {
			a.lineOffset.WriteInt32(a.offset())
			caseCall := &Call{LibraryID: 0, MethodID: 2, Params: []Expr{c.Condition}, ExtraFlags: c.Flags &^ 0x20}
			if err := a.writeCall(caseCall, 0x6E, c.Flags&0x20 != 0, c.Comment); err != nil { return err }
			if err := a.writeStmtBlock(c.Block); err != nil { return err }
			a.expr.WriteByte(0x53)
		}
		a.expr.WriteByte(0x6F)
		if err := a.writeStmtBlock(st.DefaultBlock); err != nil { return err }
		a.expr.WriteByte(0x54)
		b.close()
		a.expr.WriteByte(0x74)
	default:
		return fmt.Errorf("无法编码语句类型 %T", s)
	}
	return nil
}

func (a *codeAssembler) loopHeaderIDs(l *LoopStmt) (int32, int32) {
	switch l.Kind {
	case "while": return 3, 4
	case "dowhile": return 5, 6
	case "counter": return 7, 8
	case "for": return 9, 10
	}
	return 3, 4
}

func (a *codeAssembler) loopParams(l *LoopStmt) []Expr {
	switch l.Kind {
	case "while": return []Expr{l.Condition}
	case "dowhile": return []Expr{}
	case "counter": return []Expr{l.Count, l.Var}
	case "for": return []Expr{l.Start, l.End, l.Step, l.Var}
	}
	return []Expr{}
}

func (a *codeAssembler) loopEndParams(l *LoopStmt) []Expr {
	if l.Kind == "dowhile" { return []Expr{l.Condition} }
	return []Expr{}
}

// AssembleCode 把语句块重新编码为完整的 6 段 MethodCodeData。
func AssembleCode(stmts []Stmt) (MethodCodeData, error) {
	a := newCodeAssembler()
	if err := a.writeStmtBlock(stmts); err != nil {
		return MethodCodeData{}, err
	}
	return MethodCodeData{
		LineOffset: a.lineOffset.Bytes(), BlockOffset: a.blockOffset.Bytes(),
		MethodRef: a.methodRef.Bytes(), VariableRef: a.variableRef.Bytes(),
		ConstantRef: a.constantRef.Bytes(), ExpressionData: a.expr.Bytes(),
	}, nil
}
