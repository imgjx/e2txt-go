package epl

// 内存自检：把 .e 导出成目录内容（全部在内存里），再按同一套规则重建回 .e，
// 用来确认「导出 → 重建」是否逐字节一致，不需要在磁盘上生成几千个文件。

// SelfCheck 返回重建后的 .e 字节；调用方拿它和原始字节比较即可。
func SelfCheck(data []byte) ([]byte, error) {
	f, err := Load(data)
	if err != nil {
		return nil, err
	}
	sink := newMemSink()
	if _, err := dirExport(f, sink); err != nil {
		return nil, err
	}
	_, out, err := dirImport(memSrc{files: sink.files})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SelfCheckDir 对目录源码包做同样的事：读出内容、重建、返回字节。
func SelfCheckDir(dir string) ([]byte, error) {
	_, out, err := dirImport(osSrc{root: dir})
	if err != nil {
		return nil, err
	}
	return out, nil
}
