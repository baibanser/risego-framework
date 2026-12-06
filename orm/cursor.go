package orm

import "iter"

// Cursor 流式逐行迭代模型记录（对应 TP 的 cursor()）。
//
//	for u, err := range orm.Of[User](conn).Where("status", 1).Cursor() {
//	    if err != nil { return err }
//	    process(u)
//	}
//
// 与 Select 的差异：
//   - 逐行解码，任一时刻只持有一行，大结果集不撑爆内存；
//   - 提前 break 安全关闭底层结果集；
//   - 不做关联预加载（WithSum/With 等需要整组数据批量查询，
//     流式场景下失去意义）——需要关联时用 Select。
//   - 全局范围生效；显式 Scope 照常在链式调用里生效。
func (m *Model[T]) Cursor() iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		prepared, err := m.prepareQuery()
		if err != nil {
			yield(nil, err)
			return
		}
		for row, err := range prepared.q.Cursor() {
			if err != nil {
				yield(nil, err)
				return
			}
			v, err := prepared.decode(row)
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(v, nil) {
				return
			}
		}
	}
}
