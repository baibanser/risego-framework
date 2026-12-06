package db

import "iter"

// Cursor 流式逐行迭代（对应 TP 的 cursor()）。
//
// 大结果集（导出、批处理、后台任务）用 Select() 会把全部行整载
// 内存；Cursor 返回迭代器，底层连接逐行读取，任一时刻只持有一行：
//
//	for row, err := range q.Where("status", 1).Cursor() {
//	    if err != nil { return err }
//	    process(row)
//	}
//
// 与 Select 的另一个差异：提前 break（或 return）会关闭结果集，
// 不会泄漏连接；继续迭代到末尾同样安全。
//
// 注意迭代期间持有连接，不要在循环体内再发起同一连接的其他查询
// ——需要并发处理时先用 channel 把行搬运出去，或改用 Select 分批。
func (q *Query) Cursor() iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		rows, err := q.Rows()
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()

		cols := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				yield(nil, err)
				return
			}
			m := make(map[string]any, len(cols))
			for i, c := range cols {
				m[c] = vals[i]
			}
			if !yield(m, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}
