package epl

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"e2txt-go/pkg/gbk"
)

// TestMethodTextRoundTrip 验证「字节码 → 文本 → 字节码」逐字节一致。
// 需要设置 E2TXT_SAMPLE 指向真实 .e 样本。
func TestMethodTextRoundTrip(t *testing.T) {
	path := os.Getenv("E2TXT_SAMPLE")
	if path == "" {
		t.Skip("未设置 E2TXT_SAMPLE")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("样本不可读: %v", err)
	}
	f, err := Load(data)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if f.Code == nil {
		t.Skip("无程序段")
	}
	nm := NewNameMap(f)
	env := buildTextEnv(f)
	t.Logf("env: %s", env.describeEnv())

	reasons := map[string]int{}
	total, ok, parseFail, deferFail, auxOnly := 0, 0, 0, 0, 0
	shown, shownMis := 0, 0
	for _, m := range f.Code.Methods {
		if len(m.Code.ExpressionData) == 0 {
			continue
		}
		total++
		env.CurMethod, env.CurClass = m.ID, m.Class
		nm.SetScope(m)
		stmts, err := ParseStatementBlock(m.Code.ExpressionData, Decoder(gbk.Decode))
		if err != nil {
			parseFail++
			continue
		}
		txt := FormatStmts(stmts, nm)
		stmts2, err := ParseStmtText(txt, env)
		if err != nil {
			reasons[briefErr(err)]++
			deferFail++
			if shown < 12 {
				shown++
				t.Logf("[解析失败] %s: %v\n%s", m.Name, err, indentLines(txt, "    "))
			}
			continue
		}
		code2, err := AssembleCode(stmts2)
		if err != nil {
			deferFail++
			if shown < 12 {
				shown++
				t.Logf("[汇编失败] %s: %v", m.Name, err)
			}
			continue
		}
		if !bytes.Equal(m.Code.ExpressionData, code2.ExpressionData) {
			deferFail++
			if shownMis < 6 {
				shownMis++
				o, g := m.Code.ExpressionData, code2.ExpressionData
				k := 0
				for k < len(o) && k < len(g) && o[k] == g[k] {
					k++
				}
				lo := k - 24
				if lo < 0 {
					lo = 0
				}
				t.Logf("[表达式不一致] %s (%d bytes vs %d) 首差@%d\n    orig=% x\n    got =% x\n%s", m.Name,
					len(o), len(g), k, o[lo:min(len(o), k+28)], g[lo:min(len(g), k+28)], indentLines(txt, "    "))
			}
			continue
		}
		if diff := firstCodeDiff(m.Code, code2); diff != "" {
			auxOnly++
			continue
		}
		ok++
	}
	for k, v := range reasons {
		t.Logf("  原因 %-40s × %d", k, v)
	}
	t.Logf("方法总数=%d 完全一致=%d 仅辅助流不一致=%d 反编译失败=%d 表达式不一致=%d", total, ok, auxOnly, parseFail, deferFail)
	if deferFail > 0 {
		t.Errorf("%d 个方法表达式无法重建", deferFail)
	}
}

func indentLines(s, pad string) string {
	var b bytes.Buffer
	for _, line := range bytes.Split([]byte(s), []byte("\n")) {
		b.WriteString(pad)
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func firstCodeDiff(a, b MethodCodeData) string {
	names := []string{"LineOffset", "BlockOffset", "MethodRef", "VariableRef", "ConstantRef", "ExpressionData"}
	av := [][]byte{a.LineOffset, a.BlockOffset, a.MethodRef, a.VariableRef, a.ConstantRef, a.ExpressionData}
	bv := [][]byte{b.LineOffset, b.BlockOffset, b.MethodRef, b.VariableRef, b.ConstantRef, b.ExpressionData}
	for i := range av {
		if !bytes.Equal(av[i], bv[i]) {
			return fmt.Sprintf("%s 不一致: orig=% x got=% x", names[i], head(av[i], 24), head(bv[i], 24))
		}
	}
	return ""
}

func head(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// briefErr 归类错误原因。
func briefErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 {
		s = s[i+2:]
	}
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
