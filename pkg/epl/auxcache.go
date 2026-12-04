package epl

import (
	"hash/crc32"
)

// 本文件处理「辅助引用表」的兼容问题。
//
// MethodCodeData 里除表达式字节流（ExpressionData）外，还有 5 张辅助表：
// LineOffset / BlockOffset / MethodRef / VariableRef / ConstantRef。
// 这些表记录语句、块、变量/方法/常量引用在字节流中的位置，其中 LineOffset 还带着
// 源码排版信息（同一条语句跨多行时，编译器会为每行记一个位置），引用表的排列顺序
// 也取决于编译器内部遍历顺序。它们无法从语法树推导出来，却会被 IDE 和运行时使用。
//
// 处理方式：解包时把「重新生成的辅助表与原件不同」的方法记进 结构元数据/辅助流.json；
// 反写时只要表达式字节流未改动（长度 + CRC32 一致），就原样沿用原辅助表，
// 从而保证未改动工程的目录重建结果与原件逐字节一致。代码一旦改动，辅助表按语句重新生成。

const dirAuxFile = "辅助流.json"

// methodAux 一个子程序的辅助表原文 + 表达式字节流的校验信息。
type methodAux struct {
	ID       int32
	ExprLen  int
	ExprCRC  uint32
	Line     []byte
	Block    []byte
	Method   []byte
	Variable []byte
	Constant []byte
}

// auxDoc 辅助流元数据文件内容。
type auxDoc struct {
	Note    string
	Methods []*methodAux
}

// exprCRC 计算表达式字节流的校验值。
func exprCRC(b []byte) uint32 { return crc32.ChecksumIEEE(b) }

// auxTables 取出 5 张辅助表。
func auxTables(c MethodCodeData) [5][]byte {
	return [5][]byte{c.LineOffset, c.BlockOffset, c.MethodRef, c.VariableRef, c.ConstantRef}
}

// auxEqual 判断两组辅助表是否完全一致。
func auxEqual(a, b MethodCodeData) bool {
	at, bt := auxTables(a), auxTables(b)
	for i := range at {
		if string(at[i]) != string(bt[i]) {
			return false
		}
	}
	return true
}

// newMethodAux 用原件的辅助表构造一条缓存记录。
func newMethodAux(m *MethodInfo, assembled MethodCodeData) *methodAux {
	return &methodAux{
		ID:       m.ID,
		ExprLen:  len(assembled.ExpressionData),
		ExprCRC:  exprCRC(assembled.ExpressionData),
		Line:     m.Code.LineOffset,
		Block:    m.Code.BlockOffset,
		Method:   m.Code.MethodRef,
		Variable: m.Code.VariableRef,
		Constant: m.Code.ConstantRef,
	}
}

// apply 若缓存记录匹配当前表达式字节流，则把辅助表替换为原件。
func (a *methodAux) apply(code *MethodCodeData) bool {
	if a == nil {
		return false
	}
	if a.ExprLen != len(code.ExpressionData) || a.ExprCRC != exprCRC(code.ExpressionData) {
		return false
	}
	code.LineOffset = a.Line
	code.BlockOffset = a.Block
	code.MethodRef = a.Method
	code.VariableRef = a.Variable
	code.ConstantRef = a.Constant
	return true
}
